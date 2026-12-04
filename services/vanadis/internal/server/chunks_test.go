package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/vanadis/internal/storetest"
)

// memoryVanadisStore adds DAG-normalizing CreateBuild seeding to storetest.Store.
type memoryVanadisStore struct{ *storetest.Store }

func newMemoryVanadisStore() *memoryVanadisStore { return &memoryVanadisStore{storetest.New()} }

func (m *memoryVanadisStore) CreateBuild(_ context.Context, build VanadisBuild, chunks []VanadisChunk) error {
	normChunks, err := buildplan.NormalizeAndValidateBuildDAG(chunks)
	if err != nil {
		return err
	}
	m.Builds[build.ID], m.Chunks[build.ID] = build, normChunks
	return nil
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("read error") }

// mockRestateMisrouted rejects Build object calls that miss the build's
// runner: builds whose ID contains "runner-alpha" run on agent-alpha, Create
// always targets canonical Build, and every other build runs on Build.
func mockRestateMisrouted(w http.ResponseWriter, path string, bodyBytes []byte) bool {
	if strings.HasPrefix(path, "/BuildRouter") {
		return false
	}
	want := "/Build/"
	if strings.HasPrefix(path, want) {
		return false
	}
	w.WriteHeader(http.StatusTeapot)
	_, _ = w.Write([]byte(`{"message":"misrouted build object"}`))
	return true
}

func mockRestateCheckErrors(w http.ResponseWriter, path, bodyStr string) bool {
	if strings.Contains(path, "fail") {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"internal error"}`))
		return true
	}
	if strings.Contains(path, "missing") || strings.Contains(path, "c999") || strings.Contains(path, "unknown-id") || strings.Contains(bodyStr, "missing") {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found"}`))
		return true
	}
	if strings.Contains(path, "b-done") || strings.Contains(path, "conflict") || strings.Contains(bodyStr, "conflict") {
		status := http.StatusConflict
		if strings.Contains(path, "SteerChunk") {
			status = http.StatusPreconditionFailed
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"build state conflict"}`))
		return true
	}
	return false
}

func mockRestateRouteSuccess(w http.ResponseWriter, path string, bodyBytes []byte) {
	if strings.Contains(path, "UpdateBuild") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(VanadisBuild{ID: "b1", Status: "running"})
		return
	}
	if strings.Contains(path, "UpdateChunk") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(VanadisChunk{ID: "c1", Status: "pending"})
		return
	}
	if strings.Contains(path, "AppendChunks") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]VanadisChunk{{ID: "c2", Status: "pending"}})
		return
	}
	if strings.Contains(path, "RemoveChunk") {
		w.WriteHeader(http.StatusOK)
		return
	}
	if strings.Contains(path, "Cancel") {
		parts := strings.Split(path, "/")
		buildID := "b1"
		if len(parts) >= 3 {
			buildID = parts[2]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(VanadisBuild{ID: buildID, Status: statusCancelled})
		return
	}
	if strings.Contains(path, "Create") {
		var createReq CreateBuildRequest
		if err := json.Unmarshal(bodyBytes, &createReq); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		buildID := strutil.FirstNonEmpty(createReq.ID, "b1")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(VanadisBuild{
			ID:              buildID,
			ThreadID:        createReq.ThreadID,
			Tier:            createReq.Tier,
			Title:           createReq.Title,
			Objective:       createReq.Objective,
			Status:          "running",
			StatusMessageID: "msg-1",
		})
		return
	}
	w.WriteHeader(http.StatusOK)
}

func newMockRestateServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		var bodyBytes []byte
		if r.Body != nil {
			var err error
			bodyBytes, err = io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		}
		if mockRestateMisrouted(w, path, bodyBytes) || mockRestateCheckErrors(w, path, string(bodyBytes)) {
			return
		}
		mockRestateRouteSuccess(w, path, bodyBytes)
	}))
}
