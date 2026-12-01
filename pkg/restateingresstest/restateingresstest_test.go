package restateingresstest_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"

	"github.com/azylman/aerial/pkg/restateingresstest"
)

type testPayload struct {
	Value string `json:"value"`
}

type testReply struct {
	Result string `json:"result"`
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
			if status != tc.wantStatus || got != tc.wantBody {
				t.Errorf("response = %d %q, want %d %q", status, got, tc.wantStatus, tc.wantBody)
			}
			if err := srv.Err(); err != nil {
				t.Errorf("Err() = %v, want nil", err)
			}
			calls := srv.Calls()
			if len(calls) != 1 {
				t.Fatalf("Calls() len = %d, want 1", len(calls))
			}
			c := calls[0]
			_, keySet := c.Header["Idempotency-Key"]
			if c.Method != http.MethodPost || c.Path != tc.path || c.IdempotencyKey != tc.key || c.ContentType != "application/json" || string(c.Body) != tc.body || keySet != tc.wantKeySet {
				t.Errorf("call = %+v (key set %v), want POST %s key %q body %q (key set %v)", c, keySet, tc.path, tc.key, tc.body, tc.wantKeySet)
			}
		})
	}
}

// postIngress POSTs body to path (plus a query string the fake must ignore)
// and returns the response status and body.
func postIngress(t *testing.T, srv *restateingresstest.Server, path, key, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL()+path+"?q=1", strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return resp.StatusCode, string(got)
}

func TestIngressObject_Request(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		objectKey   string
		idemKey     string
		route       restateingresstest.Response
		wantResult  string
		wantErrCode int
		wantErrMsg  string
	}{
		{
			name:       "json response",
			objectKey:  "simple",
			route:      restateingresstest.Response{Body: `{"result":"ok"}`},
			wantResult: "ok",
		},
		{
			name:       "escaped slash and hash key with idempotency",
			objectKey:  "azylman/aerial#123",
			idemKey:    "req-123",
			route:      restateingresstest.Response{Body: `{"result":"escaped"}`},
			wantResult: "escaped",
		},
		{
			name:        "restate json error",
			objectKey:   "err-json",
			route:       restateingresstest.Response{Status: 409, Body: `{"message":"busy","code":409}`},
			wantErrCode: 409,
			wantErrMsg:  "busy",
		},
		{
			name:        "empty non-2xx error",
			objectKey:   "err-empty",
			route:       restateingresstest.Response{Status: 503},
			wantErrCode: 503,
			wantErrMsg:  "<empty response resBody>",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := restateingresstest.New(t)
			wantPath := "/Svc/" + tc.objectKey + "/Run"
			srv.Routes = map[string]restateingresstest.Response{wantPath: tc.route}

			client := ingress.NewClient(srv.URL(), ingress.WithHttpClient(srv.Client()))
			var opts []ingress.RequestOption
			if tc.idemKey != "" {
				opts = append(opts, restate.WithIdempotencyKey(tc.idemKey))
			}

			got, err := ingress.Object[testPayload, testReply](client, "Svc", url.PathEscape(tc.objectKey), "Run").Request(
				context.Background(),
				testPayload{Value: "in"},
				opts...,
			)
			if tc.wantErrCode != 0 {
				assertIngressError(t, err, tc.wantErrCode, tc.wantErrMsg)
				return
			}
			if err != nil {
				t.Fatalf("Request: %v", err)
			}
			if got.Result != tc.wantResult {
				t.Errorf("Result = %q, want %q", got.Result, tc.wantResult)
			}
			calls := srv.Calls()
			if len(calls) != 1 || calls[0].Path != wantPath || calls[0].IdempotencyKey != tc.idemKey {
				t.Errorf("calls = %+v, want path %q key %q", calls, wantPath, tc.idemKey)
			}
		})
	}
}

func TestIngressObjectSend_Send(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		objectKey   string
		idemKey     string
		routes      map[string]restateingresstest.Response
		wantID      string
		wantStatus  string
		wantErrCode int
		wantErrMsg  string
	}{
		{
			name:       "default send ack",
			objectKey:  "simple",
			wantID:     "test-inv",
			wantStatus: "Accepted",
		},
		{
			name:       "escaped slash and hash key with idempotency",
			objectKey:  "azylman/aerial#123",
			idemKey:    "send-123",
			wantID:     "test-inv",
			wantStatus: "Accepted",
		},
		{
			name:      "custom send ack",
			objectKey: "custom",
			routes: map[string]restateingresstest.Response{
				"/Svc/custom/Run/send": {Body: `{"invocationId":"custom-1","status":"PreviouslyAccepted"}`},
			},
			wantID:     "custom-1",
			wantStatus: "PreviouslyAccepted",
		},
		{
			name:      "send error",
			objectKey: "bad",
			routes: map[string]restateingresstest.Response{
				"/Svc/bad/Run/send": {Status: 400, Body: `{"message":"bad request","code":400}`},
			},
			wantErrCode: 400,
			wantErrMsg:  "bad request",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := restateingresstest.New(t)
			srv.Routes = tc.routes
			wantPath := "/Svc/" + tc.objectKey + "/Run/send"

			client := ingress.NewClient(srv.URL(), ingress.WithHttpClient(srv.Client()))
			var opts []ingress.SendOption
			if tc.idemKey != "" {
				opts = append(opts, restate.WithIdempotencyKey(tc.idemKey))
			}

			resp, err := ingress.ObjectSend[testPayload](client, "Svc", url.PathEscape(tc.objectKey), "Run").Send(
				context.Background(),
				testPayload{Value: "in"},
				opts...,
			)
			if tc.wantErrCode != 0 {
				assertIngressError(t, err, tc.wantErrCode, tc.wantErrMsg)
				return
			}
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if resp.Id() != tc.wantID || resp.Status() != tc.wantStatus {
				t.Errorf("SendResponse = (%q, %q), want (%q, %q)", resp.Id(), resp.Status(), tc.wantID, tc.wantStatus)
			}
			calls := srv.Calls()
			if len(calls) != 1 || calls[0].Path != wantPath || calls[0].IdempotencyKey != tc.idemKey {
				t.Errorf("calls = %+v, want path %q key %q", calls, wantPath, tc.idemKey)
			}
		})
	}
}

func assertIngressError(t *testing.T, err error, wantCode int, wantMsg string) {
	t.Helper()
	ie, ok := errors.AsType[ingress.Error](err)
	if !ok {
		t.Fatalf("err = %v, want ingress.Error", err)
	}
	if int(ie.Code()) != wantCode || ie.Message() != wantMsg {
		t.Errorf("ingress.Error = (%d, %q), want (%d, %q)", ie.Code(), ie.Message(), wantCode, wantMsg)
	}
}
