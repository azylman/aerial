package restateingresstest_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/restatedev/sdk-go/ingress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/restateingresstest"
)

type testPayload struct {
	Value string `json:"value"`
}

func TestServer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		routes     map[string]restateingresstest.Response
		path       string
		key        string
		body       string
		wantStatus int
		wantBody   string
		wantKeySet bool
	}{
		{name: "unknown path defaults to 200", path: "/Svc/k/Run", body: `{"a":1}`, wantStatus: 200},
		{name: "send path defaults to JSON ack", path: "/Svc/k/Run/send", body: `{"a":1}`, wantStatus: 200, wantBody: `{"invocationId":"test-inv","status":"Accepted"}`},
		{name: "send path preserves non-empty body", routes: map[string]restateingresstest.Response{"/Svc/k/Run/send": {Status: 202, Body: `{"invocationId":"c1","status":"Accepted"}`}}, path: "/Svc/k/Run/send", body: `{"a":1}`, wantStatus: 202, wantBody: `{"invocationId":"c1","status":"Accepted"}`},
		{name: "send path preserves empty non-2xx body", routes: map[string]restateingresstest.Response{"/Svc/k/Run/send": {Status: 503}}, path: "/Svc/k/Run/send", body: `{"a":1}`, wantStatus: 503},
		{name: "zero status route is 200", routes: map[string]restateingresstest.Response{"/Svc/k/Run": {Body: "ok"}}, path: "/Svc/k/Run", wantStatus: 200, wantBody: "ok"},
		{name: "route status and key", routes: map[string]restateingresstest.Response{"/Svc/k/Run": {Status: 409, Body: `{"message":"busy"}`}}, path: "/Svc/k/Run", key: "idem-1", body: "x", wantStatus: 409, wantBody: `{"message":"busy"}`, wantKeySet: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := restateingresstest.New(t)
			srv.Routes = tc.routes
			status, got := postIngress(t, srv, tc.path, tc.key, tc.body)
			assert.Equal(t, tc.wantStatus, status, "response status")
			assert.Equal(t, tc.wantBody, got, "response body")
			assert.NoError(t, srv.Err(), "Err()")
			calls := srv.Calls()
			require.Len(t, calls, 1, "Calls()")
			c := calls[0]
			_, keySet := c.Header["Idempotency-Key"]
			assert.Equal(t, http.MethodPost, c.Method, "call method")
			assert.Equal(t, tc.path, c.Path, "call path")
			assert.Equal(t, tc.key, c.IdempotencyKey, "call idempotency key")
			assert.Equal(t, "application/json", c.ContentType, "call content type")
			assert.Equal(t, tc.body, string(c.Body), "call body")
			assert.Equal(t, tc.wantKeySet, keySet, "call Idempotency-Key header set")
		})
	}
}

// postIngress POSTs body to path (plus a query string the fake must ignore)
// and returns the response status and body.
func postIngress(t *testing.T, srv *restateingresstest.Server, path, key, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL()+path+"?q=1", strings.NewReader(body))
	require.NoError(t, err, "NewRequest")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := srv.Client().Do(req)
	require.NoError(t, err, "Do")
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err, "ReadAll")
	return resp.StatusCode, string(got)
}

func TestIngressObjectSend_DefaultAck(t *testing.T) {
	t.Parallel()
	srv := restateingresstest.New(t)
	client := ingress.NewClient(srv.URL(), ingress.WithHttpClient(srv.Client()))

	resp, err := ingress.ObjectSend[testPayload](client, "Svc", "simple", "Run").Send(
		context.Background(),
		testPayload{Value: "in"},
	)
	require.NoError(t, err, "Send")
	assert.Equal(t, "test-inv", resp.Id(), "SendResponse id")
	assert.Equal(t, "Accepted", resp.Status(), "SendResponse status")
}
