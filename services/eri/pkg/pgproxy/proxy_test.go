package pgproxy

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/sanitizer"
)

type startValidationCase struct {
	name             string
	nilDSN           bool
	emptyPath        bool
	badParent        bool
	tooLongPath      bool
	staleFile        bool
	staleNonEmptyDir bool
	cancelCtx        bool
	euid             int
	chownErr         error
	chmodErr         error
	wantErrSub       string
	wantMode         os.FileMode
	wantChownUID     int
	wantChownGID     int
}

func prepareStartSocketPath(t *testing.T, tc startValidationCase) string {
	t.Helper()
	if tc.emptyPath {
		return ""
	}
	dir := t.TempDir()
	sockPath := filepath.Join(dir, DefaultSocketName)
	if tc.badParent {
		blocker := filepath.Join(dir, "file")
		require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600), "WriteFile")
		sockPath = filepath.Join(blocker, "sub", DefaultSocketName)
	}
	if tc.tooLongPath {
		sockPath = filepath.Join(dir, strings.Repeat("a", 120), DefaultSocketName)
	}
	if tc.staleFile {
		require.NoError(t, os.WriteFile(sockPath, []byte("stale"), 0o600), "WriteFile stale")
	}
	if tc.staleNonEmptyDir {
		require.NoError(t, os.MkdirAll(filepath.Join(sockPath, "nested"), 0o755), "MkdirAll stale dir")
	}
	return sockPath
}

func runStartValidationCase(t *testing.T, tc startValidationCase) {
	t.Helper()
	sockPath := prepareStartSocketPath(t, tc)

	gotChownUID, gotChownGID := -1, -1
	var gotMode os.FileMode
	var dsnFn func() string
	if !tc.nilDSN {
		dsnFn = func() string { return "postgres://localhost/aerial" }
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	stop, err := Start(ctx, Options{
		SocketPath: sockPath,
		DSNFunc:    dsnFn,
		Geteuid:    func() int { return tc.euid },
		Chown: func(_ string, uid, gid int) error {
			gotChownUID, gotChownGID = uid, gid
			return tc.chownErr
		},
		Chmod: func(p string, mode os.FileMode) error {
			gotMode = mode
			if tc.chmodErr != nil {
				return tc.chmodErr
			}
			return os.Chmod(p, mode)
		},
	})

	if tc.wantErrSub != "" {
		require.ErrorContains(t, err, tc.wantErrSub, "Start()")
		return
	}
	require.NoError(t, err, "Start() unexpected error")
	if tc.cancelCtx {
		cancel()
	}
	defer stop()

	assert.Equal(t, tc.wantMode, gotMode, "chmod mode")
	assert.Equal(t, tc.wantChownUID, gotChownUID, "chown uid")
	assert.Equal(t, tc.wantChownGID, gotChownGID, "chown gid")
}

func TestStartValidationAndPermissions(t *testing.T) {
	t.Parallel()

	tests := []startValidationCase{
		{name: "nil_dsn", nilDSN: true, wantErrSub: "DSNFunc is required"},
		{name: "bad_parent", badParent: true, euid: 1000, wantErrSub: "create postgres socket dir"},
		{name: "listen_err", tooLongPath: true, euid: 1000, wantErrSub: "listen on postgres socket"},
		{name: "stale_dir_err", staleNonEmptyDir: true, euid: 1000, wantErrSub: "remove stale postgres socket"},
		{name: "non_root_0600", staleFile: true, cancelCtx: true, euid: 1000, wantMode: 0o600, wantChownUID: -1, wantChownGID: -1},
		{name: "root_0660", euid: 0, wantMode: 0o660, wantChownUID: 0, wantChownGID: 1000},
		{name: "chown_err", euid: 0, chownErr: errors.New("chown denied"), wantErrSub: "chown postgres socket"},
		{name: "chmod_err", euid: 1000, chmodErr: errors.New("chmod denied"), wantErrSub: "chmod postgres socket"},
		{name: "empty_socket_path_default", emptyPath: true, euid: 1000, wantErrSub: "postgres socket"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runStartValidationCase(t, tc)
		})
	}
}

func buildRawFrame(length uint32, body []byte) []byte {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], length)
	return append(hdr[:], body...)
}

func mustEncodeStartup(msg pgproto3.FrontendMessage) []byte {
	b, err := msg.Encode(nil)
	if err != nil {
		panic(err)
	}
	return b
}

func TestReadStartupMessage(t *testing.T) {
	t.Parallel()

	startupBytes := mustEncodeStartup(&pgproto3.StartupMessage{
		ProtocolVersion: pgproto3.ProtocolVersionNumber,
		Parameters:      map[string]string{"user": "aerial"},
	})
	sslBytes := mustEncodeStartup(&pgproto3.SSLRequest{})
	gssBytes := mustEncodeStartup(&pgproto3.GSSEncRequest{})
	cancelBytes := mustEncodeStartup(&pgproto3.CancelRequest{ProcessID: 42, SecretKey: []byte{1, 2, 3, 4}})

	tests := []struct {
		name      string
		raw       []byte
		wantType  string
		wantTrail string
		wantErr   bool
	}{
		{name: "startup_pipelined", raw: append(slicesClone(startupBytes), []byte("pipelined")...), wantType: "*pgproto3.StartupMessage", wantTrail: "pipelined"},
		{name: "ssl_request", raw: sslBytes, wantType: "*pgproto3.SSLRequest"},
		{name: "gss_request", raw: gssBytes, wantType: "*pgproto3.GSSEncRequest"},
		{name: "cancel_request", raw: cancelBytes, wantType: "*pgproto3.CancelRequest"},
		{name: "truncated_hdr", raw: []byte{0, 0}, wantErr: true},
		{name: "len_too_small", raw: buildRawFrame(3, nil), wantErr: true},
		{name: "len_too_large", raw: buildRawFrame(maxStartupPacketLen+1, nil), wantErr: true},
		{name: "truncated_body", raw: buildRawFrame(16, []byte{1, 2}), wantErr: true},
		{name: "bad_proto_ver", raw: buildRawFrame(8, []byte{0x99, 0x99, 0x99, 0x99}), wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := bytes.NewReader(tc.raw)
			msg, frame, err := readStartupMessage(r)
			if tc.wantErr {
				require.Error(t, err, "readStartupMessage()")
				return
			}
			require.NoError(t, err, "readStartupMessage()")
			assert.Equal(t, tc.wantType, fmt.Sprintf("%T", msg), "msg type")
			assert.NotEmpty(t, frame, "expected non-empty raw frame")
			trail, rErr := io.ReadAll(r)
			require.NoError(t, rErr, "ReadAll")
			assert.Equal(t, tc.wantTrail, string(trail), "trailing bytes")
		})
	}
}

func slicesClone(b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func proxyClientDSN(socketDir, user, dbName, sslMode, extraQuery string) string {
	q := url.Values{"host": {socketDir}, "sslmode": {sslMode}}
	if extraQuery != "" {
		if parsed, err := url.ParseQuery(extraQuery); err == nil {
			maps.Copy(q, parsed)
		}
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, "ignored-client-password"),
		Path:     "/" + dbName,
		RawQuery: q.Encode(),
	}
	return u.String()
}

type proxyConnCase struct {
	name        string
	upstreamDSN string
	clientUser  string
	clientDB    string
	sslMode     string
	extraQuery  string
	query       string
	wantVal     string
	wantErrCode string
	wantErrSub  string
	wantOmitSub string
}

func assertConnectErr(t *testing.T, conn *pgx.Conn, err error, tc proxyConnCase) {
	t.Helper()
	if err == nil {
		if cErr := conn.Close(t.Context()); cErr != nil {
			t.Logf("Close: %v", cErr)
		}
		require.FailNow(t, fmt.Sprintf("expected connection error with code %s, got nil", tc.wantErrCode))
	}
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	require.True(t, ok, "Connect error = %v, want *pgconn.PgError", err)
	require.Equal(t, tc.wantErrCode, pgErr.Code, "Connect error = %v code", err)
	if tc.wantErrSub != "" {
		assert.Contains(t, pgErr.Message, tc.wantErrSub, "pgErr.Message")
	}
	if tc.wantOmitSub != "" {
		assert.NotContains(t, err.Error(), tc.wantOmitSub, "Connect error leaked secret")
	}
}

func resolveUpstreamDB(val, upstream string) string {
	if val != "{upstream}" {
		return val
	}
	uCfg, err := pgconn.ParseConfig(upstream)
	if err != nil {
		return val
	}
	return uCfg.Database
}

func runProxyConnCase(t *testing.T, tc proxyConnCase) {
	t.Helper()
	upstream := tc.upstreamDSN
	if upstream == "" {
		upstream = pgtest.NewDSN(t)
	}
	sockDir := t.TempDir()
	stop, err := Start(t.Context(), Options{
		SocketPath: filepath.Join(sockDir, DefaultSocketName),
		DSNFunc:    func() string { return upstream },
	})
	require.NoError(t, err, "Start")
	defer stop()

	clientDB := resolveUpstreamDB(tc.clientDB, upstream)
	wantVal := resolveUpstreamDB(tc.wantVal, upstream)

	cDSN := proxyClientDSN(sockDir, tc.clientUser, clientDB, tc.sslMode, tc.extraQuery)
	conn, err := pgx.Connect(t.Context(), cDSN)
	if tc.wantErrCode != "" {
		assertConnectErr(t, conn, err, tc)
		return
	}
	require.NoError(t, err, "pgx.Connect")
	defer func() {
		if cErr := conn.Close(t.Context()); cErr != nil {
			t.Logf("Close: %v", cErr)
		}
	}()

	var got string
	require.NoError(t, conn.QueryRow(t.Context(), tc.query).Scan(&got), "QueryRow(%q)", tc.query)
	assert.Equal(t, wantVal, got, "QueryRow(%q)", tc.query)
}

func TestProxyConnections(t *testing.T) {
	t.Parallel()

	const leakedSecret = "super_secret_pg_password_token_12345"
	sanitizer.RegisterSensitiveTokens(leakedSecret)

	tests := []proxyConnCase{
		{
			name:       "ubuntu_default_db",
			clientUser: "ubuntu",
			clientDB:   "ubuntu",
			sslMode:    "prefer",
			extraQuery: "application_name=eri_proxy_test",
			query:      "SELECT current_setting('application_name')",
			wantVal:    "eri_proxy_test",
		},
		{
			name:       "matching_upstream_db",
			clientUser: "unprivileged",
			clientDB:   "{upstream}",
			sslMode:    "disable",
			query:      "SELECT current_database()",
			wantVal:    "{upstream}",
		},
		{
			name:        "disallowed_db_3D000",
			clientUser:  "aerial",
			clientDB:    "disallowed_catalog_99999",
			sslMode:     "disable",
			wantErrCode: "3D000",
			wantErrSub:  "is not permitted; proxy is restricted to",
		},
		{
			name:        "replication_rejected",
			clientUser:  "aerial",
			clientDB:    "aerial",
			sslMode:     "disable",
			extraQuery:  "replication=database",
			wantErrCode: "0A000",
			wantErrSub:  "replication connections are not permitted",
		},
		{
			name:        "empty_upstream_dsn",
			upstreamDSN: "   ",
			clientUser:  "aerial",
			clientDB:    "aerial",
			sslMode:     "disable",
			wantErrCode: "08006",
			wantErrSub:  "upstream database DSN is not configured",
		},
		{
			name:        "secret_redacted_err",
			upstreamDSN: "postgres://aerial:" + leakedSecret + "@127.0.0.1:1/aerial?sslmode=disable&connect_timeout=1",
			clientUser:  "aerial",
			clientDB:    "aerial",
			sslMode:     "disable",
			wantErrCode: "08006",
			wantOmitSub: leakedSecret,
		},
		{
			name:        "nonexistent_db_3D000",
			clientUser:  "aerial",
			clientDB:    "nonexistent_db_99999",
			sslMode:     "disable",
			wantErrCode: "3D000",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runProxyConnCase(t, tc)
		})
	}
}

func TestProxyPipelinedQueryAndCancel(t *testing.T) {
	t.Parallel()

	upstream := pgtest.NewDSN(t)
	sockDir := t.TempDir()
	sockPath := filepath.Join(sockDir, DefaultSocketName)
	stop, err := Start(t.Context(), Options{
		SocketPath: sockPath,
		DSNFunc:    func() string { return upstream },
	})
	require.NoError(t, err, "Start")
	defer stop()

	// 1. Send GSSRequest + StartupMessage + pipelined SimpleQuery + Terminate in raw frames
	rawConn, err := (&net.Dialer{}).DialContext(t.Context(), "unix", sockPath)
	require.NoError(t, err, "Dial unix")
	defer closeQuietly(rawConn)

	gssFrame := mustEncodeStartup(&pgproto3.GSSEncRequest{})
	_, wErr := rawConn.Write(gssFrame)
	require.NoError(t, wErr, "Write GSSEncRequest")
	var gssResp [1]byte
	_, rErr := io.ReadFull(rawConn, gssResp[:])
	require.NoError(t, rErr, "GSSEncRequest response")
	require.Equal(t, byte('N'), gssResp[0], "GSSEncRequest response")

	msgs := []pgproto3.FrontendMessage{
		&pgproto3.StartupMessage{
			ProtocolVersion: pgproto3.ProtocolVersionNumber,
			Parameters:      map[string]string{"user": "ubuntu", "database": "ubuntu"},
		},
		&pgproto3.Query{String: "SELECT 'pipelined_ok'"},
		&pgproto3.Terminate{},
	}
	pipelined := make([]byte, 0, 128)
	for _, msg := range msgs {
		pipelined = append(pipelined, mustEncodeStartup(msg)...)
	}

	_, wErr = rawConn.Write(pipelined)
	require.NoError(t, wErr, "Write pipelined startup+query")
	allResp, err := io.ReadAll(rawConn)
	require.NoError(t, err, "ReadAll pipelined response")
	require.Contains(t, string(allResp), "pipelined_ok", "pipelined response")

	// 2. Test CancelRequest forwarding through the proxy
	cDSN := proxyClientDSN(sockDir, "ubuntu", "ubuntu", "disable", "")
	pgConn, err := pgconn.Connect(t.Context(), cDSN)
	require.NoError(t, err, "pgconn.Connect")
	defer func() {
		if cErr := pgConn.Close(t.Context()); cErr != nil {
			t.Logf("Close: %v", cErr)
		}
	}()

	require.NoError(t, pgConn.CancelRequest(t.Context()), "pgConn.CancelRequest through proxy")

	// 3. Truncated startup frame and double SSLRequest close cleanly
	for _, payload := range [][]byte{
		{0, 0},
		append(mustEncodeStartup(&pgproto3.SSLRequest{}), mustEncodeStartup(&pgproto3.SSLRequest{})...),
	} {
		c, dErr := (&net.Dialer{}).DialContext(t.Context(), "unix", sockPath)
		require.NoError(t, dErr, "Dial unix")
		_, wErr := c.Write(payload)
		require.NoError(t, wErr, "Write payload")
		_, rErr := io.ReadAll(c)
		require.NoError(t, rErr, "ReadAll payload response")
		require.NoError(t, c.Close(), "Close payload conn")
	}
}

func TestProxyHandleCancelRequest(t *testing.T) {
	t.Parallel()

	fakeUpstream, lErr := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, lErr, "Listen fake upstream")
	defer closeQuietly(fakeUpstream)

	cancelFrame := mustEncodeStartup(&pgproto3.CancelRequest{ProcessID: 1, SecretKey: []byte{1, 2, 3, 4}})
	receivedCancel := make(chan []byte, 1)
	go func() {
		uConn, aErr := fakeUpstream.Accept()
		if aErr != nil {
			return
		}
		defer closeQuietly(uConn)
		buf := make([]byte, len(cancelFrame))
		if _, rErr := io.ReadFull(uConn, buf); rErr == nil {
			receivedCancel <- buf
		}
	}()

	fakeDSN := fmt.Sprintf("postgres://%s/aerial?sslmode=disable&connect_timeout=1", fakeUpstream.Addr().String())
	s := &server{dsnFn: func() string { return fakeDSN }, startupTimeout: time.Second}
	s.handleCancelRequest(t.Context(), cancelFrame)

	select {
	case got := <-receivedCancel:
		require.Equal(t, cancelFrame, got, "handleCancelRequest forwarded")
	case <-time.After(time.Second):
		require.FailNow(t, "timed out waiting for cancel frame to arrive at fake upstream")
	}

	for _, dsn := range []string{"", "postgres://127.0.0.1:1/aerial?sslmode=disable&connect_timeout=1"} {
		errServer := &server{dsnFn: func() string { return dsn }, startupTimeout: 100 * time.Millisecond}
		errServer.handleCancelRequest(t.Context(), cancelFrame)
	}
}

func TestWriteConnectError(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	writeConnectError(&buf, &pgconn.PgError{Severity: "FATAL", Code: "28P01", Message: "auth failed"})

	frontend := pgproto3.NewFrontend(bytes.NewReader(buf.Bytes()), io.Discard)
	msg, err := frontend.Receive()
	require.NoError(t, err, "frontend.Receive")
	errResp, ok := msg.(*pgproto3.ErrorResponse)
	require.True(t, ok, "msg = %T, want *pgproto3.ErrorResponse", msg)
	assert.Equal(t, "FATAL", errResp.Severity, "ErrorResponse severity")
	assert.Equal(t, "28P01", errResp.Code, "ErrorResponse code")
	assert.Contains(t, errResp.Message, "auth failed", "ErrorResponse message")
}
