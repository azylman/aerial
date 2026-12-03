package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type schemaArgs struct {
	Name  string   `json:"name"`
	Count *int     `json:"count,omitempty"`
	Tags  []string `json:"tags,omitempty"`
}

func TestInputSchema(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		wantRequired []string
		wantTypes    map[string]string
	}{
		{"required string, optional pointer and slice collapse to plain types", []string{"name"}, map[string]string{"name": "string", "count": "integer", "tags": "array"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := InputSchema[schemaArgs]()
			assert.Equal(t, tc.wantRequired, s.Required, "required")
			for prop, want := range tc.wantTypes {
				p := s.Properties[prop]
				if assert.NotNil(t, p, "property %s", prop) {
					assert.Equal(t, want, p.Type, "property %s type", prop)
					assert.Nil(t, p.Types, "property %s want plain type %s", prop, want)
				}
			}
		})
	}
}

func TestInputSchemaPanicsOnUninferableType(t *testing.T) {
	t.Parallel()
	tests := []struct{ name string }{{"channel type cannot be inferred"}}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Panics(t, func() { InputSchema[chan int]() }, "expected panic")
		})
	}
}

type echoArgs struct {
	Text string `json:"text"`
	Fail bool   `json:"fail,omitempty"`
}

func TestAddTextTool(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		args    map[string]any
		wantErr bool
		want    string
	}{
		{"success", map[string]any{"text": "hi"}, false, "echo:hi"},
		{"error result", map[string]any{"text": "bad", "fail": true}, true, "echo:bad"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "1"}, nil)
			AddTextTool(srv, &mcp.Tool{Name: "echo", Description: "d", InputSchema: InputSchema[echoArgs]()},
				func(_ context.Context, a echoArgs) (string, bool) { return "echo:" + a.Text, a.Fail })
			ct, st := mcp.NewInMemoryTransports()
			_, err := srv.Connect(ctx, st, nil)
			require.NoError(t, err)
			cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, ct, nil)
			require.NoError(t, err)
			defer cs.Close()
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: tc.args})
			require.NoError(t, err)
			assert.Equal(t, tc.wantErr, res.IsError, "IsError")
			if tcnt, ok := res.Content[0].(*mcp.TextContent); assert.True(t, ok, "content = %#v, want text content", res.Content[0]) {
				assert.Equal(t, tc.want, tcnt.Text, "content text")
			}
		})
	}
}

func TestHandleHealth(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, method, wantAllow string
		wantStatus              int
	}{
		{"GET ok", http.MethodGet, "", 200},
		{"HEAD ok", http.MethodHead, "", 200},
		{"POST rejected", http.MethodPost, "GET, HEAD", 405},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := httptest.NewRecorder()
			HandleHealth(w, httptest.NewRequest(tc.method, "/health", http.NoBody))
			assert.Equal(t, tc.wantStatus, w.Code, "status")
			assert.Equal(t, tc.wantAllow, w.Header().Get("Allow"), "Allow header")
		})
	}
}
