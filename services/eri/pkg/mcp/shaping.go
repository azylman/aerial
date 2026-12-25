package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/itchyny/gojq"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/env"
)

const (
	mcpMethodToolsList     = "tools/list"
	mcpMethodInitialize    = "initialize"
	mcpServerGoogle        = "google"
	mcpToolGetEvents       = "get_events"
	approvalRequiredNotice = "[Requires user approval: stage via approvals/stage_approval.]"
)

var isoDateTimePattern = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}(?:T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})?)?\b`)

// ToolBlockReason describes why a tools/call request was blocked by ServerPolicy.
type ToolBlockReason int

const (
	// ToolBlockNone indicates the tool call is permitted to proceed to upstream.
	ToolBlockNone ToolBlockReason = iota
	// ToolBlockDisabled indicates the tool is disabled or not in EnabledTools.
	ToolBlockDisabled
	// ToolBlockApprovalRequired indicates the tool requires explicit user approval via approvals/stage_approval.
	ToolBlockApprovalRequired
)

// PolicyResolver resolves the ServerPolicy for a target's MCP server.
type PolicyResolver interface {
	Policy(target, server string) (env.ServerPolicy, bool)
}

func hasActivePolicy(policy env.ServerPolicy) bool {
	return len(policy.EnabledTools) > 0 || len(policy.DisabledTools) > 0 || len(policy.ApprovalRequiredTools) > 0 || policy.Instructions != "" || len(policy.ResponseFilters) > 0 || policy.FenceExternalContent
}

func isGoogleCalendarGetEvents(server, rpcMethod, tool string) bool {
	return rpcMethod == mcpMethodToolsCall &&
		strings.EqualFold(strings.TrimSpace(server), mcpServerGoogle) &&
		strings.EqualFold(strings.TrimSpace(tool), mcpToolGetEvents)
}

func needsResponseShaping(httpMethod, server, rpcMethod, tool string, policy env.ServerPolicy) bool {
	if httpMethod != "POST" {
		return false
	}
	switch rpcMethod {
	case mcpMethodToolsList:
		return len(policy.EnabledTools) > 0 || len(policy.DisabledTools) > 0 || len(policy.ApprovalRequiredTools) > 0
	case mcpMethodInitialize:
		return policy.Instructions != ""
	case mcpMethodToolsCall:
		return policy.FenceExternalContent || policy.ResponseFilters[strings.ToLower(strings.TrimSpace(tool))] != nil || isGoogleCalendarGetEvents(server, rpcMethod, tool)
	default:
		return false
	}
}

// ToolCallParams represents params of a tools/call request.
type ToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func evalBlockedCall(method string, paramsRaw json.RawMessage, reqID any, policy env.ServerPolicy) (ToolBlockReason, any, string) {
	if strings.TrimSpace(method) != mcpMethodToolsCall {
		return ToolBlockNone, nil, ""
	}
	if len(bytes.TrimSpace(paramsRaw)) == 0 {
		return ToolBlockNone, nil, ""
	}
	var params ToolCallParams
	if err := json.Unmarshal(paramsRaw, &params); err != nil {
		return ToolBlockNone, nil, ""
	}
	clean := strings.ToLower(strings.TrimSpace(params.Name))
	if clean == "" {
		return ToolBlockNone, nil, ""
	}
	if policy.DisabledTools[clean] || (len(policy.EnabledTools) > 0 && !policy.EnabledTools[clean]) {
		return ToolBlockDisabled, reqID, params.Name
	}
	if policy.RequiresApproval(params.Name) {
		return ToolBlockApprovalRequired, reqID, params.Name
	}
	return ToolBlockNone, nil, ""
}

func blockedBatchToolCallReason(trimmed []byte, policy env.ServerPolicy) (ToolBlockReason, any, string) {
	var batch []json.RawMessage
	if err := json.Unmarshal(trimmed, &batch); err != nil {
		return ToolBlockNone, nil, ""
	}
	var (
		approvalBlocked bool
		approvalReqID   any
		approvalTool    string
	)
	for _, rawItem := range batch {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(rawItem, &req); err != nil {
			continue
		}
		r, id, name := evalBlockedCall(req.Method, req.Params, req.ID, policy)
		if r == ToolBlockDisabled {
			return ToolBlockDisabled, id, name
		}
		if r == ToolBlockApprovalRequired && !approvalBlocked {
			approvalBlocked = true
			approvalReqID = id
			approvalTool = name
		}
	}
	if approvalBlocked {
		return ToolBlockApprovalRequired, approvalReqID, approvalTool
	}
	return ToolBlockNone, nil, ""
}

// BlockedToolCallReason returns why a JSON-RPC request is blocked by policy.
// Disabled/whitelist denials always take precedence over approval-required denials,
// including across items in a JSON-RPC batch request.
func BlockedToolCallReason(rawReq []byte, policy env.ServerPolicy) (reason ToolBlockReason, reqID any, toolName string) {
	if len(policy.DisabledTools) == 0 && len(policy.EnabledTools) == 0 && len(policy.ApprovalRequiredTools) == 0 {
		return ToolBlockNone, nil, ""
	}
	trimmed := bytes.TrimSpace(rawReq)
	if len(trimmed) == 0 {
		return ToolBlockNone, nil, ""
	}
	if trimmed[0] == '[' {
		return blockedBatchToolCallReason(trimmed, policy)
	}
	if trimmed[0] == '{' {
		var req struct {
			ID     any             `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return ToolBlockNone, nil, ""
		}
		return evalBlockedCall(req.Method, req.Params, req.ID, policy)
	}
	return ToolBlockNone, nil, ""
}

// IsBlockedToolCall returns whether a JSON-RPC request tries to call a blocked tool.
// It returns true ONLY when the request is positively identified as tools/call to a disallowed
// or approval-required tool. Non-tools/call methods, notifications, and unparseable bodies return
// false so upstream handles them.
func IsBlockedToolCall(rawReq []byte, policy env.ServerPolicy) (blocked bool, reqID any, toolName string) {
	reason, id, name := BlockedToolCallReason(rawReq, policy)
	return reason != ToolBlockNone, id, name
}

// BuildJSONRPCErrorResponse constructs a JSON-RPC 2.0 error response payload.
func BuildJSONRPCErrorResponse(reqID any, code int, message string) []byte {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return []byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":null,"error":{"code":%d,"message":%q}}`, code, message))
	}
	return b
}

func modifyJSONRPCResult(rawResp []byte, mutate func(result map[string]any)) ([]byte, error) {
	trimmed := bytes.TrimSpace(rawResp)
	if len(trimmed) == 0 {
		return rawResp, nil
	}
	if trimmed[0] == '[' {
		var batch []map[string]any
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return rawResp, err
		}
		for _, item := range batch {
			if res, ok := item["result"].(map[string]any); ok {
				mutate(res)
			}
		}
		return json.Marshal(batch)
	}
	var root map[string]any
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return rawResp, err
	}
	if res, ok := root["result"].(map[string]any); ok {
		mutate(res)
	}
	return json.Marshal(root)
}

func annotateApprovalRequired(toolMap map[string]any) {
	desc, ok := toolMap["description"].(string)
	if !ok {
		toolMap["description"] = approvalRequiredNotice
		return
	}
	trimmedDesc := strings.TrimSpace(desc)
	if strings.Contains(trimmedDesc, approvalRequiredNotice) {
		return
	}
	if trimmedDesc == "" {
		toolMap["description"] = approvalRequiredNotice
		return
	}
	toolMap["description"] = trimmedDesc + " " + approvalRequiredNotice
}

// FilterToolsResponse filters tools from a tools/list JSON-RPC response based on policy
// and annotates tools that require user approval.
func FilterToolsResponse(rawResp []byte, policy env.ServerPolicy) ([]byte, error) {
	if len(policy.EnabledTools) == 0 && len(policy.DisabledTools) == 0 && len(policy.ApprovalRequiredTools) == 0 {
		return rawResp, nil
	}
	return modifyJSONRPCResult(rawResp, func(result map[string]any) {
		toolsList, ok := result["tools"].([]any)
		if !ok {
			return
		}
		filtered := make([]any, 0, len(toolsList))
		for _, t := range toolsList {
			toolMap, ok := t.(map[string]any)
			if !ok {
				continue
			}
			name, ok := toolMap["name"].(string)
			if !ok {
				continue
			}
			clean := strings.ToLower(strings.TrimSpace(name))
			if policy.DisabledTools[clean] {
				continue
			}
			if len(policy.EnabledTools) > 0 && !policy.EnabledTools[clean] {
				continue
			}
			if policy.RequiresApproval(name) {
				annotateApprovalRequired(toolMap)
			}
			filtered = append(filtered, toolMap)
		}
		result["tools"] = filtered
	})
}

// InjectInstructions injects instructions into an initialize JSON-RPC response.
func InjectInstructions(rawResp []byte, instructions string) ([]byte, error) {
	trimmedInst := strings.TrimSpace(instructions)
	if trimmedInst == "" {
		return rawResp, nil
	}
	return modifyJSONRPCResult(rawResp, func(result map[string]any) {
		existing, ok := result["instructions"].(string)
		if ok && strings.TrimSpace(existing) != "" {
			result["instructions"] = existing + "\n\n" + trimmedInst
		} else {
			result["instructions"] = trimmedInst
		}
	})
}

// ApplyResponseFilter runs a compiled gojq filter against each text content in a tools/call response.
func ApplyResponseFilter(ctx context.Context, rawResp, rawReq []byte, code *gojq.Code) ([]byte, error) {
	if code == nil {
		return rawResp, nil
	}
	trimmed := bytes.TrimSpace(rawResp)
	if len(trimmed) == 0 {
		return rawResp, nil
	}
	if trimmed[0] == '[' {
		var batch []map[string]any
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return rawResp, err
		}
		for _, item := range batch {
			if err := applyFilterToResultMap(ctx, item, rawReq, code); err != nil {
				return rawResp, err
			}
		}
		out, err := json.Marshal(batch)
		if err != nil {
			return rawResp, err
		}
		return out, nil
	}
	var respRoot map[string]any
	if err := json.Unmarshal(trimmed, &respRoot); err != nil {
		return rawResp, err
	}
	if err := applyFilterToResultMap(ctx, respRoot, rawReq, code); err != nil {
		return rawResp, err
	}
	out, err := json.Marshal(respRoot)
	if err != nil {
		return rawResp, err
	}
	return out, nil
}

func applyFilterToResultMap(ctx context.Context, respRoot map[string]any, rawReq []byte, code *gojq.Code) error {
	result, ok := respRoot["result"].(map[string]any)
	if !ok {
		return nil
	}
	if isErr, hasErr := result["isError"].(bool); hasErr && isErr {
		return nil
	}
	argsMap := extractReqArguments(rawReq)
	contentList, ok := result["content"].([]any)
	if !ok {
		return nil
	}
	for i, item := range contentList {
		itemMap, isMap := item.(map[string]any)
		if !isMap {
			continue
		}
		if t, typeOK := itemMap["type"].(string); !typeOK || t != "text" {
			continue
		}
		textVal, textOK := itemMap["text"].(string)
		if !textOK {
			continue
		}
		var parsedText any
		if err := json.Unmarshal([]byte(textVal), &parsedText); err != nil {
			continue
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		iter := code.RunWithContext(runCtx, parsedText, argsMap)
		v, ok := iter.Next()
		cancel()
		if !ok {
			return oops.In(errDomain).Errorf("filter returned no output")
		}
		if err, isErr := v.(error); isErr {
			return err
		}
		compact, err := json.Marshal(v)
		if err != nil {
			return err
		}
		itemMap["text"] = string(compact)
		contentList[i] = itemMap
	}
	result["content"] = contentList
	return nil
}

func extractReqArguments(rawReq []byte) map[string]any {
	argsMap := make(map[string]any)
	trimmed := bytes.TrimSpace(rawReq)
	if len(trimmed) == 0 {
		return argsMap
	}
	var reqRoot map[string]any
	if trimmed[0] == '[' {
		var batch []map[string]any
		if err := json.Unmarshal(trimmed, &batch); err == nil && len(batch) > 0 {
			reqRoot = batch[0]
		}
	} else {
		if err := json.Unmarshal(trimmed, &reqRoot); err != nil {
			return argsMap
		}
	}
	if reqRoot == nil {
		return argsMap
	}
	params, ok := reqRoot["params"].(map[string]any)
	if !ok {
		return argsMap
	}
	rawArgs, exists := params["arguments"]
	if !exists || rawArgs == nil {
		return argsMap
	}
	switch a := rawArgs.(type) {
	case map[string]any:
		return a
	case string:
		var parsed map[string]any
		if err := json.Unmarshal([]byte(a), &parsed); err == nil && parsed != nil {
			return parsed
		}
	}
	return argsMap
}

// ShapeResponseBody transforms response bytes according to policy and RPC method.
func ShapeResponseBody(ctx context.Context, respBytes []byte, contentType, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy) ([]byte, error) {
	return ShapeResponseBodyForServer(ctx, respBytes, contentType, "", rpcMethod, tool, reqBody, policy, time.Local)
}

// ShapeResponseBodyForServer transforms response bytes according to policy, server, and RPC method.
func ShapeResponseBodyForServer(ctx context.Context, respBytes []byte, contentType, server, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy, localTZ *time.Location) ([]byte, error) {
	if strings.HasPrefix(contentType, "text/event-stream") {
		return shapeSSEBody(ctx, respBytes, server, rpcMethod, tool, reqBody, policy, localTZ)
	}
	return shapeSingleJSONRPC(ctx, respBytes, server, rpcMethod, tool, reqBody, policy, localTZ)
}

func shapeSingleJSONRPC(ctx context.Context, respBytes []byte, server, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy, localTZ *time.Location) ([]byte, error) {
	switch rpcMethod {
	case mcpMethodToolsList:
		return FilterToolsResponse(respBytes, policy)
	case mcpMethodInitialize:
		return InjectInstructions(respBytes, policy.Instructions)
	case mcpMethodToolsCall:
		out := respBytes
		cleanTool := strings.ToLower(strings.TrimSpace(tool))
		if code, ok := policy.ResponseFilters[cleanTool]; ok && code != nil {
			var err error
			filtered, err := ApplyResponseFilter(ctx, out, reqBody, code)
			switch {
			case err == nil:
				out = filtered
			case policy.FenceExternalContent:
				// Fail closed: fence the unfiltered response rather than forwarding it raw.
				return FenceExternalContent(respBytes)
			default:
				return filtered, err
			}
		}
		if isGoogleCalendarGetEvents(server, rpcMethod, tool) {
			var err error
			out, err = AnnotateCalendarWeekdays(out, localTZ)
			if err != nil {
				return out, err
			}
		}
		if policy.FenceExternalContent {
			return FenceExternalContent(out)
		}
		return out, nil
	default:
		return respBytes, nil
	}
}

func shapeSSEBody(ctx context.Context, respBytes []byte, server, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy, localTZ *time.Location) ([]byte, error) {
	var buf bytes.Buffer
	if err := ShapeSSEStreamForServer(ctx, bytes.NewReader(respBytes), &buf, server, rpcMethod, tool, reqBody, policy, localTZ); err != nil {
		return respBytes, err
	}
	return buf.Bytes(), nil
}

// ShapeSSEStream streams and transforms SSE data: events line-by-line from r to w.
func ShapeSSEStream(ctx context.Context, r io.Reader, w io.Writer, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy) error {
	return ShapeSSEStreamForServer(ctx, r, w, "", rpcMethod, tool, reqBody, policy, time.Local)
}

// ShapeSSEStreamForServer streams and transforms SSE data: events line-by-line from r to w for a specific server.
func ShapeSSEStreamForServer(ctx context.Context, r io.Reader, w io.Writer, server, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy, localTZ *time.Location) error {
	scanner := bufio.NewScanner(r)
	const maxScanTokenSize = 16 * 1024 * 1024
	bufScan := make([]byte, 64*1024)
	scanner.Buffer(bufScan, maxScanTokenSize)

	for scanner.Scan() {
		outLine, err := transformSSELine(ctx, scanner.Bytes(), server, rpcMethod, tool, reqBody, policy, localTZ)
		if err != nil {
			return err
		}
		if _, writeErr := w.Write(outLine); writeErr != nil {
			return writeErr
		}
	}
	return scanner.Err()
}

func transformSSELine(ctx context.Context, line []byte, server, rpcMethod, tool string, reqBody []byte, policy env.ServerPolicy, localTZ *time.Location) ([]byte, error) {
	if !bytes.HasPrefix(line, []byte("data:")) {
		var out bytes.Buffer
		out.Write(line)
		out.WriteByte('\n')
		return out.Bytes(), nil
	}
	prefixLen := len("data:")
	spaceLen := 0
	if len(line) > prefixLen && line[prefixLen] == ' ' {
		spaceLen = 1
	}
	payload := line[prefixLen+spaceLen:]
	if len(bytes.TrimSpace(payload)) == 0 {
		// Empty data events (e.g. reconnect priming) carry nothing to shape or fence.
		return append(bytes.Clone(line), '\n'), nil
	}
	transformed, err := shapeSingleJSONRPC(ctx, payload, server, rpcMethod, tool, reqBody, policy, localTZ)
	if err != nil {
		if isGoogleCalendarGetEvents(server, rpcMethod, tool) || failsClosed(policy, rpcMethod) {
			return nil, err
		}
		var out bytes.Buffer
		out.Write(line)
		out.WriteByte('\n')
		return out.Bytes(), nil
	}
	if len(transformed) == 0 {
		if failsClosed(policy, rpcMethod) {
			return nil, oops.In(errDomain).New("fence external content: empty shaped SSE payload")
		}
		var out bytes.Buffer
		out.Write(line)
		out.WriteByte('\n')
		return out.Bytes(), nil
	}
	var out bytes.Buffer
	out.WriteString("data:")
	if spaceLen > 0 {
		out.WriteByte(' ')
	}
	out.Write(transformed)
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// AnnotateCalendarWeekdays annotates Google Calendar get_events JSON-RPC responses with explicit
// local weekday names, failing closed on malformed JSON-RPC envelopes or unparseable timestamps.
func AnnotateCalendarWeekdays(rawResp []byte, localTZ *time.Location) ([]byte, error) {
	if localTZ == nil {
		localTZ = time.Local
	}
	trimmed := bytes.TrimSpace(rawResp)
	if len(trimmed) == 0 {
		return nil, oops.In(errDomain).New("calendar weekday annotation: empty JSON-RPC response")
	}
	if trimmed[0] == '[' {
		var batch []map[string]any
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "calendar weekday annotation: malformed JSON-RPC batch")
		}
		for _, item := range batch {
			if err := annotateCalendarResultMap(item, localTZ); err != nil {
				return nil, err
			}
		}
		out, err := json.Marshal(batch)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "calendar weekday annotation: marshal batch response")
		}
		return out, nil
	}
	if trimmed[0] == '{' {
		var respRoot map[string]any
		if err := json.Unmarshal(trimmed, &respRoot); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "calendar weekday annotation: malformed JSON-RPC envelope")
		}
		if err := annotateCalendarResultMap(respRoot, localTZ); err != nil {
			return nil, err
		}
		out, err := json.Marshal(respRoot)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "calendar weekday annotation: marshal response")
		}
		return out, nil
	}
	return nil, oops.In(errDomain).New("calendar weekday annotation: malformed JSON-RPC envelope")
}

func annotateCalendarResultMap(respRoot map[string]any, localTZ *time.Location) error {
	result, ok := respRoot["result"].(map[string]any)
	if !ok {
		if _, hasErr := respRoot["error"]; hasErr {
			return nil
		}
		if _, hasRes := respRoot["result"]; hasRes {
			return oops.In(errDomain).New("calendar weekday annotation: result is not a JSON object")
		}
		return oops.In(errDomain).New("calendar weekday annotation: missing result in JSON-RPC envelope")
	}
	if isErr, hasErr := result["isError"].(bool); hasErr && isErr {
		return nil
	}
	rawContent, hasContent := result["content"]
	if !hasContent {
		return nil
	}
	contentList, ok := rawContent.([]any)
	if !ok {
		return oops.In(errDomain).New("calendar weekday annotation: content is not an array")
	}
	for i, item := range contentList {
		itemMap, isMap := item.(map[string]any)
		if !isMap {
			continue
		}
		if t, typeOK := itemMap["type"].(string); !typeOK || t != "text" {
			continue
		}
		textVal, textOK := itemMap["text"].(string)
		if !textOK {
			continue
		}
		annotated, err := annotateCalendarText(textVal, localTZ)
		if err != nil {
			return err
		}
		itemMap["text"] = annotated
		contentList[i] = itemMap
	}
	result["content"] = contentList
	return nil
}

func annotateCalendarText(text string, localTZ *time.Location) (string, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text, nil
	}
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return annotatePlainTextCalendarDates(text, localTZ)
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		if strings.HasPrefix(trimmed, "{") {
			return "", oops.In(errDomain).New("calendar weekday annotation: malformed JSON content payload")
		}
		return annotatePlainTextCalendarDates(text, localTZ)
	}
	if err := walkCalendarJSON(parsed, localTZ); err != nil {
		return "", err
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "calendar weekday annotation: marshal JSON payload")
	}
	return string(out), nil
}

func walkCalendarJSON(node any, localTZ *time.Location) error {
	switch v := node.(type) {
	case []any:
		for _, elem := range v {
			if err := walkCalendarJSON(elem, localTZ); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, pair := range [][2]string{{"start", "start_weekday"}, {"end", "end_weekday"}} {
			field, weekdayKey := pair[0], pair[1]
			raw, exists := v[field]
			if !exists || raw == nil {
				continue
			}
			wd, ok, err := extractCalendarFieldWeekday(raw, localTZ)
			if err != nil {
				return err
			}
			if ok {
				v[weekdayKey] = wd
			}
		}
		for _, val := range v {
			if err := walkCalendarJSON(val, localTZ); err != nil {
				return err
			}
		}
	}
	return nil
}

func extractCalendarFieldWeekday(raw any, localTZ *time.Location) (string, bool, error) {
	switch val := raw.(type) {
	case map[string]any:
		if dt, ok := val["dateTime"].(string); ok && strings.TrimSpace(dt) != "" {
			wd, err := parseCalendarDateOrTime(dt, localTZ)
			if err != nil {
				return "", false, err
			}
			return wd, true, nil
		}
		if d, ok := val["date"].(string); ok && strings.TrimSpace(d) != "" {
			wd, err := parseCalendarDateOrTime(d, localTZ)
			if err != nil {
				return "", false, err
			}
			return wd, true, nil
		}
	case string:
		if strings.TrimSpace(val) != "" {
			wd, err := parseCalendarDateOrTime(val, localTZ)
			if err != nil {
				return "", false, err
			}
			return wd, true, nil
		}
	}
	return "", false, nil
}

func parseCalendarDateOrTime(raw string, localTZ *time.Location) (string, error) {
	s := strings.TrimSpace(raw)
	if strings.ContainsAny(s, "Tt") {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t.Weekday().String(), nil
		}
		normalized := strings.Replace(s, "t", "T", 1)
		t, err := time.ParseInLocation("2006-01-02T15:04:05.999999999", normalized, localTZ)
		if err != nil {
			return "", oops.In(errDomain).Wrapf(err, "calendar weekday annotation: invalid timestamp %q", raw)
		}
		return t.Weekday().String(), nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, localTZ)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "calendar weekday annotation: invalid date %q", raw)
	}
	return t.Weekday().String(), nil
}

func annotatePlainTextCalendarDates(text string, localTZ *time.Location) (string, error) {
	matches := isoDateTimePattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	var b strings.Builder
	b.Grow(len(text) + len(matches)*12)
	cursor := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		token := text[start:end]
		wd, err := parseCalendarDateOrTime(token, localTZ)
		if err != nil {
			return "", err
		}
		b.WriteString(text[cursor:end])
		suffix := " (" + wd + ")"
		if !strings.HasPrefix(text[end:], suffix) {
			b.WriteString(suffix)
		}
		cursor = end
	}
	b.WriteString(text[cursor:])
	return b.String(), nil
}

const (
	externalContentBegin = "[BEGIN EXTERNAL CONTENT]"
	externalContentEnd   = "[END EXTERNAL CONTENT]"
)

// neutralizeFenceMarkers rewrites delimiter look-alikes so untrusted text cannot open or close a fence.
func neutralizeFenceMarkers(text string) string {
	text = strings.ReplaceAll(text, externalContentBegin, "[BEGIN-ESCAPED EXTERNAL CONTENT]")
	return strings.ReplaceAll(text, externalContentEnd, "[END-ESCAPED EXTERNAL CONTENT]")
}

func fenceText(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return text
	}
	// Already fenced exactly once: the interior must contain no markers, otherwise it is a forgery.
	if rest, ok := strings.CutPrefix(trimmed, externalContentBegin+"\n"); ok {
		if inner, ok := strings.CutSuffix(rest, "\n"+externalContentEnd); ok &&
			!strings.Contains(inner, externalContentBegin) && !strings.Contains(inner, externalContentEnd) {
			return text
		}
	}
	return externalContentBegin + "\n" + neutralizeFenceMarkers(text) + "\n" + externalContentEnd
}

// failsClosed reports whether a shaping failure must not forward upstream bytes unchanged.
func failsClosed(policy env.ServerPolicy, rpcMethod string) bool {
	return policy.FenceExternalContent && rpcMethod == mcpMethodToolsCall
}

func fenceResultMap(root map[string]any) {
	result, ok := root["result"].(map[string]any)
	if !ok {
		return
	}
	content, ok := result["content"].([]any)
	if !ok {
		return
	}
	for _, raw := range content {
		item, ok := raw.(map[string]any)
		if !ok || item["type"] != checklistTextContentType {
			continue
		}
		if text, ok := item["text"].(string); ok {
			item["text"] = fenceText(text)
		}
	}
}

// FenceExternalContent wraps non-empty text content items of tools/call JSON-RPC results in
// [BEGIN EXTERNAL CONTENT] / [END EXTERNAL CONTENT] delimiters. Idempotent; leaves non-text items
// and JSON-RPC error envelopes untouched.
func FenceExternalContent(rawResp []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(rawResp)
	if len(trimmed) == 0 {
		return rawResp, nil
	}
	switch trimmed[0] {
	case '[':
		var batch []map[string]any
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "fence external content: malformed JSON-RPC batch")
		}
		for _, item := range batch {
			fenceResultMap(item)
		}
		out, err := json.Marshal(batch)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "fence external content: marshal batch")
		}
		return out, nil
	case '{':
		var root map[string]any
		if err := json.Unmarshal(trimmed, &root); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "fence external content: malformed JSON-RPC envelope")
		}
		fenceResultMap(root)
		out, err := json.Marshal(root)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "fence external content: marshal response")
		}
		return out, nil
	}
	return rawResp, nil
}
