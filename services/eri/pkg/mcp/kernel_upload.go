package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/oops"
)

const (
	// MaxKernelUploadTotalBytes caps total raw bytes encoded across all files in a single
	// browser_file_upload call (2.5 MiB), keeping base64 and JSON framing below
	// patchright-core StreamableHTTPServerTransport's 4 MB MAXIMUM_MESSAGE_SIZE limit.
	MaxKernelUploadTotalBytes = 2621440

	mcpServerKernel          = "kernel"
	mcpToolBrowserFileUpload = "browser_file_upload"
	jsonRPCInvalidParamsCode = -32602
)

type kernelUploadFilePayload struct {
	Name          string `json:"name"`
	MIMEType      string `json:"mimeType"`
	ContentBase64 string `json:"contentBase64"`
}

type kernelUploadRequest struct {
	root   map[string]json.RawMessage
	params map[string]json.RawMessage
	args   map[string]json.RawMessage
	reqID  any
	paths  []json.RawMessage
}

// RewriteKernelFileUploadRequest intercepts kernel browser_file_upload tools/call requests
// containing a non-empty params.arguments.paths array, reads each local regular file from the
// current pod filesystem within MaxKernelUploadTotalBytes, and rewrites params.arguments to
// carry in-band base64 file payloads under "files" (removing "paths").
//
// Non-matching requests are returned unchanged with errResp == nil. Validation, I/O, or size
// errors return (nil, errResp) containing a JSON-RPC -32602 error response.
func RewriteKernelFileUploadRequest(server string, body []byte) (rewritten []byte, errResp []byte) {
	req, ok := parseKernelUploadRequest(server, body)
	if !ok {
		return body, nil
	}

	files, err := encodeKernelUploadFiles(req.paths)
	if err != nil {
		return nil, BuildJSONRPCErrorResponse(req.reqID, jsonRPCInvalidParamsCode, err.Error())
	}

	out, err := marshalKernelUploadRequest(req, files)
	if err != nil {
		return nil, BuildJSONRPCErrorResponse(req.reqID, jsonRPCInvalidParamsCode, err.Error())
	}
	return out, nil
}

func parseKernelUploadRequest(server string, body []byte) (*kernelUploadRequest, bool) {
	if !strings.EqualFold(strings.TrimSpace(server), mcpServerKernel) {
		return nil, false
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, false
	}
	var method string
	if err := json.Unmarshal(root["method"], &method); err != nil || strings.TrimSpace(method) != mcpMethodToolsCall {
		return nil, false
	}

	var params map[string]json.RawMessage
	if err := json.Unmarshal(root["params"], &params); err != nil || params == nil {
		return nil, false
	}
	var toolName string
	if err := json.Unmarshal(params["name"], &toolName); err != nil || !strings.EqualFold(strings.TrimSpace(toolName), mcpToolBrowserFileUpload) {
		return nil, false
	}

	rawArgs, hasArgs := params["arguments"]
	if !hasArgs || isJSONNull(rawArgs) {
		return nil, false
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(rawArgs, &args); err != nil || args == nil {
		return nil, false
	}

	rawPaths, hasPaths := args["paths"]
	if !hasPaths || isJSONNull(rawPaths) {
		return nil, false
	}
	var paths []json.RawMessage
	if err := json.Unmarshal(rawPaths, &paths); err != nil || len(paths) == 0 {
		return nil, false
	}

	var reqID any
	if rawID := bytes.TrimSpace(root["id"]); len(rawID) > 0 {
		reqID = json.RawMessage(rawID)
	}
	return &kernelUploadRequest{
		root:   root,
		params: params,
		args:   args,
		reqID:  reqID,
		paths:  paths,
	}, true
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func encodeKernelUploadFiles(rawPaths []json.RawMessage) ([]kernelUploadFilePayload, error) {
	files := make([]kernelUploadFilePayload, 0, len(rawPaths))
	var totalBytes int64
	for i, item := range rawPaths {
		var path string
		if err := json.Unmarshal(item, &path); err != nil {
			return nil, oops.In(errDomain).Errorf("browser_file_upload paths[%d] must be a string", i)
		}
		if strings.TrimSpace(path) == "" {
			return nil, oops.In(errDomain).Errorf("browser_file_upload paths[%d] must not be empty", i)
		}
		remaining := MaxKernelUploadTotalBytes - totalBytes
		payload, size, err := loadKernelUploadFile(path, remaining)
		if err != nil {
			return nil, err
		}
		totalBytes += size
		files = append(files, payload)
	}
	return files, nil
}

func loadKernelUploadFile(path string, remaining int64) (kernelUploadFilePayload, int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return kernelUploadFilePayload{}, 0, oops.In(errDomain).Wrapf(err, "browser_file_upload cannot access %q", path)
	}
	if info.IsDir() {
		return kernelUploadFilePayload{}, 0, oops.In(errDomain).Errorf("browser_file_upload path %q is a directory, not a regular file", path)
	}
	if !info.Mode().IsRegular() {
		return kernelUploadFilePayload{}, 0, oops.In(errDomain).Errorf("browser_file_upload path %q is not a regular file", path)
	}
	if info.Size() > remaining {
		return kernelUploadFilePayload{}, 0, oops.In(errDomain).Errorf("browser_file_upload total payload exceeds maximum of %d bytes (2.5 MiB)", MaxKernelUploadTotalBytes)
	}

	data, err := readFileBounded(path, remaining)
	if err != nil {
		return kernelUploadFilePayload{}, 0, err
	}
	return kernelUploadFilePayload{
		Name:          filepath.Base(path),
		MIMEType:      detectKernelUploadMIME(path, data),
		ContentBase64: base64.StdEncoding.EncodeToString(data),
	}, int64(len(data)), nil
}

func readFileBounded(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "browser_file_upload cannot open %q", path)
	}
	data, readErr := io.ReadAll(io.LimitReader(f, maxBytes+1))
	closeErr := f.Close()
	if readErr != nil {
		return nil, oops.In(errDomain).Wrapf(readErr, "browser_file_upload cannot read %q", path)
	}
	if closeErr != nil {
		return nil, oops.In(errDomain).Wrapf(closeErr, "browser_file_upload cannot close %q", path)
	}
	if int64(len(data)) > maxBytes {
		return nil, oops.In(errDomain).Errorf("browser_file_upload total payload exceeds maximum of %d bytes (2.5 MiB)", MaxKernelUploadTotalBytes)
	}
	return data, nil
}

func detectKernelUploadMIME(path string, data []byte) string {
	if mimeType := mime.TypeByExtension(filepath.Ext(path)); mimeType != "" {
		return mimeType
	}
	if mimeType := http.DetectContentType(data); mimeType != "" {
		return mimeType
	}
	return "application/octet-stream"
}

func marshalKernelUploadRequest(req *kernelUploadRequest, files []kernelUploadFilePayload) ([]byte, error) {
	filesJSON, err := json.Marshal(files)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "browser_file_upload failed to marshal files payload")
	}
	req.args["files"] = filesJSON
	delete(req.args, "paths")

	argsJSON, err := json.Marshal(req.args)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "browser_file_upload failed to marshal arguments")
	}
	req.params["arguments"] = argsJSON

	paramsJSON, err := json.Marshal(req.params)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "browser_file_upload failed to marshal params")
	}
	req.root["params"] = paramsJSON

	out, err := json.Marshal(req.root)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "browser_file_upload failed to marshal request")
	}
	return out, nil
}
