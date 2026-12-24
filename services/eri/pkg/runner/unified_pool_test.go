package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/session"
)

func waitPoolBackground(p *UnifiedProcessPool) {
	if p != nil {
		p.bgWg.Wait()
	}
}

func poolHasDaemon(p *UnifiedProcessPool, targetKey string) bool {
	if p == nil {
		return false
	}
	_, ok := p.Get(targetKey)
	return ok
}

type pipeMockSpawnerOpts struct {
	pid               int
	killErr           error
	spawnErrOn        int
	failSpawn         *atomic.Bool
	skipInitOnAttempt int
	closeIn           bool
	initSessID        string
	onSpawn           func(cfg DaemonConfig)
	echoRes           string
	onUser            func(attempt int, line string) (resp, errStr, status string)
}

func handlePipeMockUserLine(outW io.Writer, line string, attemptCount *atomic.Int32, opts pipeMockSpawnerOpts) {
	if opts.onUser == nil {
		if opts.echoRes != "" {
			if _, err := fmt.Fprintf(outW, `{"event":"result","result":{"status":"SUCCESS","response":%q}}`+"\n", opts.echoRes); err != nil {
				return
			}
		}
		return
	}
	att := int(attemptCount.Add(1))
	resp, errStr, status := opts.onUser(att, line)
	if status == "" {
		status = "SUCCESS"
		if errStr != "" && resp == "" {
			status = "ERROR"
		}
	}
	if _, err := fmt.Fprintf(outW, `{"event":"result","response":%q,"error":%q,"status":%q}`+"\n", resp, errStr, status); err != nil {
		return
	}
}

func runCodexPipeMockPump(inR io.Reader, outW io.WriteCloser, sessID string, idx int, opts pipeMockSpawnerOpts) {
	defer outW.Close()
	if opts.skipInitOnAttempt != 0 && idx == opts.skipInitOnAttempt {
		return
	}
	scanner := bufio.NewScanner(inR)
	for scanner.Scan() {
		var req codexRPCRequest
		if err := json.Unmarshal([]byte(scanner.Text()), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","id":%d,"result":{}}`+"\n", req.ID); err != nil {
				return
			}
		case "initialized":
		case "thread/start", "thread/resume":
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","id":%d,"result":{"thread":{"id":%q}}}`+"\n", req.ID, sessID); err != nil {
				return
			}
		case "turn/start":
			if opts.echoRes != "" {
				if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-1","type":"agentMessage","text":%q}}}`+"\n", opts.echoRes); err != nil {
					return
				}
			}
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`+"\n"); err != nil {
				return
			}
		}
	}
}

func runMusePipeMockPump(inR io.Reader, outW io.WriteCloser, sessID string, idx int, opts pipeMockSpawnerOpts) {
	defer outW.Close()
	if opts.skipInitOnAttempt != 0 && idx == opts.skipInitOnAttempt {
		return
	}
	scanner := bufio.NewScanner(inR)
	for scanner.Scan() {
		var req codexRPCRequest
		if err := json.Unmarshal([]byte(scanner.Text()), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","id":%d,"result":{}}`+"\n", req.ID); err != nil {
				return
			}
		case "initialized":
		case "session/start", "session/resume":
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","id":%d,"result":{"session":{"id":%q}}}`+"\n", req.ID, sessID); err != nil {
				return
			}
		case "session/setApprovalMode":
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","id":%d,"result":{}}`+"\n", req.ID); err != nil {
				return
			}
		case "turn/start":
			if opts.echoRes != "" {
				if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"id":"item-1","type":"agentMessage","text":%q}}}`+"\n", opts.echoRes); err != nil {
					return
				}
			}
			if _, err := fmt.Fprintf(outW, `{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`+"\n"); err != nil {
				return
			}
		}
	}
}

func runPipeMockPump(inR io.Reader, outW io.WriteCloser, sessID string, idx int, attemptCount *atomic.Int32, opts pipeMockSpawnerOpts, cfg DaemonConfig) {
	if cfg.IsCodex() {
		runCodexPipeMockPump(inR, outW, sessID, idx, opts)
		return
	}
	if cfg.IsMuse() {
		runMusePipeMockPump(inR, outW, sessID, idx, opts)
		return
	}
	defer outW.Close()
	if opts.skipInitOnAttempt == 0 || idx != opts.skipInitOnAttempt {
		if _, err := fmt.Fprintf(outW, `{"event":"init","session_id":%q}`+"\n", sessID); err != nil {
			return
		}
	}
	buf := make([]byte, 4096)
	for {
		n, err := inR.Read(buf)
		if err != nil {
			return
		}
		line := string(buf[:n])
		if strings.Contains(line, `"event":"user"`) {
			handlePipeMockUserLine(outW, line, attemptCount, opts)
		}
	}
}

func resolvePipeMockSessionID(cfg DaemonConfig, idx int, initSessID string) string {
	if cfg.SessionID != "" {
		return cfg.SessionID
	}
	if idx > 1 || initSessID == "" {
		return fmt.Sprintf("00000000-0000-0000-0000-%012d", idx)
	}
	return initSessID
}

func newPipeMockSpawner(opts pipeMockSpawnerOpts) *MockDaemonSpawner {
	var count, attemptCount atomic.Int32
	return &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			idx := int(count.Add(1))
			if opts.onSpawn != nil {
				opts.onSpawn(cfg)
			}
			if (opts.failSpawn != nil && opts.failSpawn.Load()) || (opts.spawnErrOn > 0 && idx == opts.spawnErrOn) {
				return nil, nil, nil, nil, errors.New("daemon spawn failed")
			}
			outR, outW := io.Pipe()
			inR, inW := io.Pipe()
			errR, errW := io.Pipe()
			defer errW.Close()

			if opts.closeIn {
				_ = inR.Close()
				_ = inW.Close()
			}

			sessID := resolvePipeMockSessionID(cfg, idx, opts.initSessID)
			go runPipeMockPump(inR, outW, sessID, idx, &attemptCount, opts, cfg)

			pid := opts.pid
			if pid == 0 {
				pid = idx * 100
			}
			return inW, outR, errR, &MockProcessHandle{pid: pid, killErr: opts.killErr}, nil
		},
	}
}

func TestUnifiedProcessPool_SingleflightPrewarming(t *testing.T) {
	var spawnCount atomic.Int32
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		initSessID: "00000000-0000-0000-0000-000000000010",
		onSpawn:    func(cfg DaemonConfig) { spawnCount.Add(1) },
	})
	pool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"kiosk"}, DefaultModel: "gemini-2.5-pro", MaxIdle: 24 * time.Hour}, mock)
	defer pool.Close()
	require.NoError(t, pool.Initialize(context.Background()), "failed to initialize pool")
	d1, err1 := pool.GetOrCreate(context.Background(), "kiosk", "")
	d2, err2 := pool.GetOrCreate(context.Background(), "kiosk", "")
	require.NoError(t, err1, "kiosk get failed")
	require.NoError(t, err2, "kiosk get failed")
	require.Same(t, d1, d2, "kiosk get failed: d1=%p d2=%p", d1, d2)
	require.Equal(t, int32(1), spawnCount.Load(), "kiosk spawn count")
}

func TestUnifiedProcessPool_Defaults(t *testing.T) {
	pool := NewUnifiedProcessPool(PoolConfig{}, nil)
	defer pool.Close()
	assert.NotNil(t, pool.spawner, "unexpected default spawner")
	assert.Equal(t, 15*time.Minute, pool.cfg.MaxIdle, "unexpected default MaxIdle")
}

type modelResolutionCase struct {
	name, model, defaultModel, updateModel, wantModel, wantUpdatedModel                        string
	engine, updateEngine, updateClaudeBin, wantEngine, wantUpdatedEngine, wantUpdatedClaudeBin string
	nilPool, checkDaemon                                                                       bool
}

func assertDaemonSpawnCfg(t *testing.T, pool *UnifiedProcessPool, mock *MockSpawner, wantModel, wantEngine, wantBin string, step string) {
	t.Helper()
	daemon, err := pool.GetOrCreate(context.Background(), "target-1", "")
	require.NoError(t, err, "[%s] unexpected GetOrCreate result", step)
	require.NotNil(t, daemon, "[%s] unexpected GetOrCreate result", step)
	mock.mu.Lock()
	spawnCfg := mock.lastSpawnCfg
	mock.mu.Unlock()
	require.Equal(t, wantModel, spawnCfg.Model, "[%s] model", step)
	if wantEngine != "" {
		require.Equal(t, wantEngine, spawnCfg.Engine, "[%s] engine", step)
	}
	if wantBin != "" {
		require.Equal(t, wantBin, spawnCfg.ClaudeBin, "[%s] bin", step)
	}
}

func runModelResolutionCase(t *testing.T, tc modelResolutionCase) {
	t.Helper()
	if tc.nilPool {
		var p *UnifiedProcessPool
		assert.Empty(t, p.Model(), "nil pool Model()")
		assert.Empty(t, p.Engine(), "nil pool Engine()")
		p.UpdateModel(tc.updateModel)
		p.UpdateEngine(tc.updateEngine, tc.updateClaudeBin)
		return
	}
	mock := NewMockSpawner()
	pool := NewUnifiedProcessPool(PoolConfig{Model: tc.model, DefaultModel: tc.defaultModel, Engine: tc.engine}, mock)
	defer pool.Close()
	require.Equal(t, tc.wantModel, pool.Model(), "pool model")
	if tc.wantEngine != "" {
		require.Equal(t, tc.wantEngine, pool.Engine(), "pool engine")
	}
	if tc.checkDaemon {
		assertDaemonSpawnCfg(t, pool, mock, tc.wantModel, tc.wantEngine, "", "initial")
	}
	if tc.updateModel != "" {
		pool.UpdateModel(tc.updateModel)
	}
	if tc.updateEngine != "" {
		pool.UpdateEngine(tc.updateEngine, tc.updateClaudeBin)
	}
	pool.MarkDirty()
	waitPoolBackground(pool)
	require.Equal(t, tc.wantUpdatedModel, pool.Model(), "updated pool model")
	if tc.wantUpdatedEngine != "" {
		require.Equal(t, tc.wantUpdatedEngine, pool.Engine(), "updated pool engine")
	}
	if tc.wantUpdatedClaudeBin != "" {
		require.Equal(t, tc.wantUpdatedClaudeBin, pool.cfg.ClaudeBin, "updated claude bin")
	}
	if tc.checkDaemon {
		assertDaemonSpawnCfg(t, pool, mock, tc.wantUpdatedModel, tc.wantUpdatedEngine, tc.wantUpdatedClaudeBin, "updated")
	}
}

func TestUnifiedProcessPool_ModelResolution(t *testing.T) {
	t.Parallel()
	tests := []modelResolutionCase{
		{name: "NilPoolUpdateModel", nilPool: true, updateModel: "claude-sonnet-5-5-low"},
		{name: "ModelBoundAndHotReload", model: "gemini-3.8-flash-low", updateModel: "gpt-oss-120b-medium", wantModel: "gemini-3.8-flash-low", wantUpdatedModel: "gpt-oss-120b-medium", checkDaemon: true},
		{name: "ModelFallbackAndEmptyUpdateIgnored", defaultModel: "gemini-2.5-pro", updateModel: "   ", wantModel: "gemini-2.5-pro", wantUpdatedModel: "gemini-2.5-pro"},
		{name: "UpdateEngineSwitchToClaude", model: "gemini-3.8-flash-low", wantModel: "gemini-3.8-flash-low", wantUpdatedModel: "gemini-3.8-flash-low", engine: "agy", updateEngine: "claude", updateClaudeBin: "/opt/bin/claude", wantEngine: "agy", wantUpdatedEngine: "claude", wantUpdatedClaudeBin: "/opt/bin/claude", checkDaemon: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runModelResolutionCase(t, tc)
		})
	}
}

func TestUnifiedProcessPool_GetOrCreateAndReuse(t *testing.T) {
	t.Parallel()
	var nilPool *UnifiedProcessPool
	assert.NoError(t, nilPool.Close(), "expected nil error from nilPool.Close()")

	var reuseSpawnCount atomic.Int32
	reuseMock := newPipeMockSpawner(pipeMockSpawnerOpts{
		initSessID: "00000000-0000-0000-0000-000000000001",
		onSpawn:    func(cfg DaemonConfig) { reuseSpawnCount.Add(1) },
	})
	reusePool := NewUnifiedProcessPool(PoolConfig{}, reuseMock)
	defer reusePool.Close()

	ctx := context.Background()
	d1, err := reusePool.GetOrCreate(ctx, "thread-1", "")
	require.NoError(t, err, "first GetOrCreate failed")
	d2, err := reusePool.GetOrCreate(ctx, "thread-1", "")
	require.NoError(t, err, "reuse failed")
	require.Same(t, d1, d2, "reuse failed: d1=%p d2=%p", d1, d2)
	require.Equal(t, int32(1), reuseSpawnCount.Load(), "reuse spawn count")
	require.NoError(t, d1.Close(), "failed closing d1")
	d3, err := reusePool.GetOrCreate(ctx, "thread-1", "")
	require.NoError(t, err, "replacement failed")
	require.NotSame(t, d1, d3, "replacement failed: d1=%p d3=%p", d1, d3)
	require.Equal(t, int32(2), reuseSpawnCount.Load(), "replacement spawn count")

	var multiSpawnCount atomic.Int32
	multiMock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) { multiSpawnCount.Add(1) },
	})
	multiPool := NewUnifiedProcessPool(PoolConfig{}, multiMock)
	defer multiPool.Close()

	dAlpha, errAlpha := multiPool.GetOrCreate(ctx, "thread-alpha", "")
	dVoice, errVoice := multiPool.GetOrCreate(ctx, "device-voice", "")
	assert.NoError(t, errAlpha, "multiple targets failed")
	assert.NoError(t, errVoice, "multiple targets failed")
	assert.NotSame(t, dAlpha, dVoice, "multiple targets failed")
	assert.Equal(t, int32(2), multiSpawnCount.Load(), "multiple targets spawn count")
}

func TestUnifiedProcessPool_SpawnCloseAndPrewarmErrors(t *testing.T) {
	t.Parallel()
	spawnFailMock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return nil, nil, nil, nil, errors.New("simulated spawn failure")
		},
	}
	spawnFailPool := NewUnifiedProcessPool(PoolConfig{}, spawnFailMock)
	defer spawnFailPool.Close()
	_, err := spawnFailPool.GetOrCreate(context.Background(), "failed-target", "")
	assert.ErrorContains(t, err, "failed to start daemon")

	closedPool := NewUnifiedProcessPool(PoolConfig{}, newPipeMockSpawner(pipeMockSpawnerOpts{}))
	require.NoError(t, closedPool.Close(), "expected close success")
	require.Error(t, closedPool.Initialize(context.Background()), "expected Initialize error on closed pool")
	_, err = closedPool.GetOrCreate(context.Background(), "any", "")
	assert.Error(t, err, "expected error calling GetOrCreate on closed pool")

	closeErrPool := NewUnifiedProcessPool(PoolConfig{}, newPipeMockSpawner(pipeMockSpawnerOpts{pid: 600, killErr: errors.New("kill failed")}))
	_, err = closeErrPool.GetOrCreate(context.Background(), "error-target", "")
	require.NoError(t, err, "failed GetOrCreate")
	err1 := closeErrPool.Close()
	require.ErrorContains(t, err1, "errors closing pool daemons")
	require.EqualError(t, closeErrPool.Close(), err1.Error(), "expected idempotent close error")

	prewarmFailMock := &MockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			return nil, nil, nil, nil, errors.New("prewarm boom")
		},
	}
	prewarmPool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"bad-prewarm"}}, prewarmFailMock)
	defer prewarmPool.Close()
	require.NoError(t, prewarmPool.Initialize(context.Background()), "unexpected Initialize error")
}

func TestUnifiedProcessPool_CloseDuringSpawn(t *testing.T) {
	spawnStarted, allowSpawn := make(chan struct{}), make(chan struct{})
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		pid:     500,
		killErr: errors.New("fail kill"),
		onSpawn: func(cfg DaemonConfig) {
			close(spawnStarted)
			<-allowSpawn
		},
	})
	pool := NewUnifiedProcessPool(PoolConfig{}, mock)
	errChan := make(chan error, 1)
	go func() {
		_, err := pool.GetOrCreate(context.Background(), "slow-target", "")
		errChan <- err
	}()
	<-spawnStarted
	_ = pool.Close()
	close(allowSpawn)
	require.ErrorContains(t, <-errChan, "process pool is closed")
}

func TestUnifiedProcessPool_Initialize_Sequential(t *testing.T) {
	var mu sync.Mutex
	var activeSpawns, maxConcurrentSpawns int
	var order []string
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) {
			mu.Lock()
			activeSpawns++
			if activeSpawns > maxConcurrentSpawns {
				maxConcurrentSpawns = activeSpawns
			}
			order = append(order, cfg.ThreadID)
			activeSpawns--
			mu.Unlock()
		},
	})
	pool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"seq-target-1", "seq-target-2", "seq-target-3"}}, mock)
	defer pool.Close()
	require.NoError(t, pool.Initialize(context.Background()), "unexpected Initialize error")
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, maxConcurrentSpawns, "sequential initialization max concurrent spawns")
	assert.Equal(t, []string{"seq-target-1", "seq-target-2", "seq-target-3"}, order, "sequential initialization order")
}

func TestUnifiedProcessPool_Initialize_ContextCancellation(t *testing.T) {
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{pid: 100})
	pool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"cancel-target-1", "cancel-target-2"}}, mock)
	defer pool.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.ErrorIs(t, pool.Initialize(ctx), context.Canceled)
}

func createTranscriptFixture(tmpDir, sessID string, steps, turns int, bBytes, dbBytes int64) {
	logsDir := filepath.Join(tmpDir, ".gemini", "antigravity-cli", "brain", sessID, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		panic(err)
	}
	tPath := filepath.Join(logsDir, "transcript.jsonl")
	if steps > 0 {
		if err := os.WriteFile(tPath, []byte(fmt.Sprintf(`{"step_index": %d, "type": "PLANNER_RESPONSE"}`+"\n", steps)), 0o644); err != nil {
			panic(err)
		}
	}
	if bBytes > 0 {
		if err := os.WriteFile(tPath, make([]byte, bBytes), 0o644); err != nil {
			panic(err)
		}
	}
	if dbBytes > 0 {
		convDir := filepath.Join(tmpDir, "conversations")
		if err := os.MkdirAll(convDir, 0o755); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(convDir, sessID+".db"), make([]byte, dbBytes), 0o644); err != nil {
			panic(err)
		}
	}
	if turns > 0 {
		var sb strings.Builder
		for i := range turns {
			fmt.Fprintf(&sb, `{"step_index": %d, "source": "USER_EXPLICIT", "type": "USER_INPUT", "content": "Turn %d"}`+"\n", i*2, i+1)
			fmt.Fprintf(&sb, `{"step_index": %d, "source": "MODEL", "type": "PLANNER_RESPONSE", "content": "Resp %d"}`+"\n", i*2+1, i+1)
		}
		if err := os.WriteFile(tPath, []byte(sb.String()), 0o644); err != nil {
			panic(err)
		}
	}
}

func TestUnifiedProcessPool_ShouldRotate(t *testing.T) {
	tests := []struct {
		name             string
		daemon           *StreamingDaemon
		transcriptSteps  int
		transcriptBytes  int64
		sessionDBBytes   int64
		transcriptTurns  int
		poolCfg          PoolConfig
		setupSessionMgr  bool
		wantRotate       bool
		wantReasonSubstr string
	}{
		{name: "nil daemon", wantRotate: false},
		{name: "turn count exceeded", daemon: &StreamingDaemon{turnCount: DefaultMaxSessionTurns, state: StateReady}, wantRotate: true, wantReasonSubstr: "turn count threshold exceeded"},
		{name: "raw daemon step count alone does not trigger", daemon: &StreamingDaemon{turnCount: 2, stepCount: 185, state: StateReady}, wantRotate: false},
		{name: "below threshold", daemon: &StreamingDaemon{turnCount: 5, stepCount: 100, state: StateReady}, wantRotate: false},
		{name: "inflight turn gating", daemon: &StreamingDaemon{turnCount: 15, stepCount: 250, inflight: []*TurnContext{{TurnID: "turn-inflight"}}, state: StateReady}, wantRotate: false},
		{name: "dirty daemon with 0 inflight", daemon: &StreamingDaemon{dirty: true, state: StateReady}, wantRotate: true, wantReasonSubstr: "daemon marked dirty during in-flight turn"},
		{name: "dirty daemon with inflight > 0", daemon: &StreamingDaemon{dirty: true, state: StateExecuting, inflight: []*TurnContext{{TurnID: "turn-inflight"}}}, wantRotate: false},
		{name: "transcript step count threshold exceeded", daemon: &StreamingDaemon{turnCount: DefaultMinSessionTurns, state: StateReady}, setupSessionMgr: true, transcriptSteps: DefaultMaxSessionSteps - 1, wantRotate: true, wantReasonSubstr: "transcript step count threshold exceeded"},
		{name: "transcript file size threshold exceeded", daemon: &StreamingDaemon{turnCount: DefaultMinSessionTurns, state: StateReady}, setupSessionMgr: true, transcriptBytes: session.DefaultMaxTranscriptBytes + 10, wantRotate: true, wantReasonSubstr: "transcript file size threshold exceeded"},
		{name: "session DB size threshold exceeded", daemon: &StreamingDaemon{turnCount: DefaultMinSessionTurns, state: StateReady}, setupSessionMgr: true, sessionDBBytes: session.DefaultMaxSessionDBBytes + 10, wantRotate: true, wantReasonSubstr: "session DB size threshold exceeded"},
		{name: "transcript turn count threshold exceeded", daemon: &StreamingDaemon{state: StateReady}, setupSessionMgr: true, transcriptTurns: DefaultMaxSessionTurns, wantRotate: true, wantReasonSubstr: "transcript turn count threshold exceeded"},
		{name: "under min turns standard thresholds do not rotate", daemon: &StreamingDaemon{turnCount: 1, state: StateReady}, setupSessionMgr: true, transcriptSteps: DefaultMaxSessionSteps, sessionDBBytes: DefaultMaxSessionDBBytes, wantRotate: false},
		{name: "under min turns 3x emergency step blowout rotates", daemon: &StreamingDaemon{turnCount: 1, state: StateReady}, setupSessionMgr: true, transcriptSteps: DefaultEmergencyRotationMultiplier * DefaultMaxSessionSteps, wantRotate: true, wantReasonSubstr: "transcript step count emergency threshold exceeded"},
		{name: "under min turns 3x emergency transcript size blowout rotates", daemon: &StreamingDaemon{turnCount: 1, state: StateReady}, setupSessionMgr: true, transcriptBytes: DefaultEmergencyRotationMultiplier*DefaultMaxTranscriptBytes + 10, wantRotate: true, wantReasonSubstr: "transcript file size emergency threshold exceeded"},
		{name: "under min turns 3x emergency DB size blowout rotates", daemon: &StreamingDaemon{turnCount: 2, state: StateReady}, setupSessionMgr: true, sessionDBBytes: DefaultEmergencyRotationMultiplier*DefaultMaxSessionDBBytes + 10, wantRotate: true, wantReasonSubstr: "session DB size emergency threshold exceeded"},
		{name: "under min turns dirty daemon rotates immediately", daemon: &StreamingDaemon{turnCount: 1, dirty: true, state: StateReady}, wantRotate: true, wantReasonSubstr: "daemon marked dirty"},
		{name: "custom min turns and emergency multiplier", daemon: &StreamingDaemon{turnCount: 3, state: StateReady}, setupSessionMgr: true, sessionDBBytes: 2*DefaultMaxSessionDBBytes + 10, poolCfg: PoolConfig{MinSessionTurns: 5, EmergencyRotationMultiplier: 2}, wantRotate: true, wantReasonSubstr: "session DB size emergency threshold exceeded"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.poolCfg
			tmpDir := t.TempDir()
			if tt.setupSessionMgr {
				cfg.SessionManager = session.New(tmpDir, tmpDir)
				if tt.daemon != nil {
					sessID := "sess-" + uuid.NewString()
					tt.daemon.sessionID = sessID
					createTranscriptFixture(tmpDir, sessID, tt.transcriptSteps, tt.transcriptTurns, tt.transcriptBytes, tt.sessionDBBytes)
				}
			}

			pool := NewUnifiedProcessPool(cfg, nil)
			defer pool.Close()

			gotRotate, gotReason := pool.ShouldRotate(tt.daemon)
			require.Equal(t, tt.wantRotate, gotRotate, "ShouldRotate() (reason: %q)", gotReason)
			if tt.wantReasonSubstr != "" {
				assert.Contains(t, gotReason, tt.wantReasonSubstr, "ShouldRotate() reason")
			}
		})
	}
}

func TestUnifiedProcessPool_SetSessionManager(t *testing.T) {
	pool := NewUnifiedProcessPool(PoolConfig{}, nil)
	defer pool.Close()
	sm := session.New(t.TempDir(), t.TempDir())
	pool.SetSessionManager(sm)
	require.Same(t, sm, pool.cfg.SessionManager, "expected session manager to be updated")
	var nilPool *UnifiedProcessPool
	nilPool.SetSessionManager(sm)
}

func TestUnifiedProcessPool_WatchdogRescue(t *testing.T) {
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{pid: 250})
	pool := NewUnifiedProcessPool(PoolConfig{
		WatchdogInterval:    5 * time.Millisecond,
		WatchdogIdleTimeout: 15 * time.Millisecond,
		TerminalTurnRescuer: func(ctx context.Context, convID string, since time.Time) string {
			return "Rescued turn from pool watchdog"
		},
	}, mock)
	defer pool.Close()

	res, err := pool.ExecuteEphemeral(context.Background(), "target:watchdog", "stalled prompt")
	require.NoError(t, err, "ExecuteEphemeral failed")
	require.Equal(t, "Rescued turn from pool watchdog", res)
}

func TestUnifiedProcessPool_GetOrCreate_PreflightRotationAndGuardrails(t *testing.T) {
	var lastSpawnedSessionID atomic.Pointer[string]
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) {
			sID := cfg.SessionID
			lastSpawnedSessionID.Store(&sID)
		},
	})

	tmpDir := t.TempDir()
	sessMgr := session.New(tmpDir, tmpDir)
	pool := NewUnifiedProcessPool(PoolConfig{SessionManager: sessMgr}, mock)
	defer pool.Close()

	ctx := context.Background()
	d1, err := pool.GetOrCreate(ctx, "target-1", "")
	require.NoError(t, err, "failed creating initial daemon")
	d1.mu.Lock()
	d1.turnCount = DefaultMaxSessionTurns
	d1.mu.Unlock()

	d2, err := pool.GetOrCreate(ctx, "target-1", "")
	require.NoError(t, err, "expected new daemon after pre-flight rotation")
	require.NotSame(t, d1, d2, "expected new daemon after pre-flight rotation")
	waitPoolBackground(pool)
	require.Equal(t, StateClosed, d1.State(), "expected old daemon to be closed")

	guardTests := []struct {
		name            string
		target          string
		sessID          string
		transcriptBytes int64
		sessionDBBytes  int64
		transcriptSteps int
		transcriptTurns int
	}{
		{name: "transcript size exceeded", target: "target-oversized", sessID: "550e8400-e29b-41d4-a716-446655440001", transcriptBytes: session.DefaultMaxTranscriptBytes + 10},
		{name: "db size exceeded", target: "target-oversized-db", sessID: "550e8400-e29b-41d4-a716-446655440002", sessionDBBytes: session.DefaultMaxSessionDBBytes + 10},
		{name: "transcript steps exceeded", target: "target-oversized-steps", sessID: "550e8400-e29b-41d4-a716-446655440003", transcriptSteps: DefaultMaxSessionSteps},
		{name: "transcript turns exceeded", target: "target-oversized-turns", sessID: "550e8400-e29b-41d4-a716-446655440004", transcriptTurns: DefaultMaxSessionTurns},
	}

	for _, gt := range guardTests {
		t.Run(gt.name, func(t *testing.T) {
			createTranscriptFixture(tmpDir, gt.sessID, gt.transcriptSteps, gt.transcriptTurns, gt.transcriptBytes, gt.sessionDBBytes)
			d, err := pool.GetOrCreate(ctx, gt.target, gt.sessID)
			require.NoError(t, err, "failed GetOrCreate for oversized session %q", gt.name)
			require.Equal(t, gt.sessID, d.SessionID(), "failed GetOrCreate for oversized session %q", gt.name)
		})
	}
}

func TestUnifiedProcessPool_RotateDaemon(t *testing.T) {
	pool := NewUnifiedProcessPool(PoolConfig{}, newPipeMockSpawner(pipeMockSpawnerOpts{}))
	defer pool.Close()
	ctx := context.Background()
	d1, err := pool.GetOrCreate(ctx, "target-session", "")
	require.NoError(t, err, "failed creating daemon")
	d1.mu.Lock()
	d1.turnCount, d1.stepCount = DefaultMaxSessionTurns, 185
	d1.mu.Unlock()

	d2, err := pool.RotateDaemon(ctx, "target-session", "compacted conversation history summary")
	require.NoError(t, err, "rotate failed")
	require.NotSame(t, d1, d2, "rotate failed")
	require.Equal(t, StateClosed, d1.State(), "rotate failed: d1 state")
	require.Zero(t, d2.TurnCount(), "rotate failed: d2 turn count")
	d3, err := pool.RotateDaemon(ctx, "non-existent-target", "")
	require.NoError(t, err, "failed rotating non-existent target")
	require.NotNil(t, d3, "failed rotating non-existent target")
	require.NoError(t, pool.Close(), "failed closing pool")
	_, errClosed := pool.RotateDaemon(ctx, "target-session", "")
	assert.ErrorContains(t, errClosed, "process pool is closed", "expected error on closed pool rotation")
}

func TestUnifiedProcessPool_RotateDaemon_Errors(t *testing.T) {
	var failSpawn atomic.Bool
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{pid: 100, killErr: errors.New("kill failed"), failSpawn: &failSpawn})
	pool := NewUnifiedProcessPool(PoolConfig{}, mock)
	defer pool.Close()
	ctx := context.Background()
	d1, err := pool.GetOrCreate(ctx, "kill-err-target", "")
	require.NoError(t, err, "failed creating initial daemon")
	d2, err := pool.RotateDaemon(ctx, "kill-err-target", "")
	require.NoError(t, err, "expected RotateDaemon to succeed")
	require.NotSame(t, d1, d2, "expected RotateDaemon to return a new daemon")
	failSpawn.Store(true)
	_, errFail := pool.RotateDaemon(ctx, "fail-spawn-target", "")
	assert.ErrorContains(t, errFail, "failed creating rotated daemon")
}

func TestUnifiedProcessPool_GetAndMarkDirty(t *testing.T) {
	var nilPool *UnifiedProcessPool
	nilD, nilOK := nilPool.Get("kiosk")
	assert.False(t, nilOK, "expected false from nil UnifiedProcessPool")
	assert.Nil(t, nilD, "expected nil from nil UnifiedProcessPool")
	nilPool.MarkDirty()

	pool := NewUnifiedProcessPool(PoolConfig{}, newPipeMockSpawner(pipeMockSpawnerOpts{pid: 99, initSessID: "00000000-0000-0000-0000-000000000099"}))
	defer pool.Close()
	_, ok := pool.Get("kiosk")
	assert.False(t, ok, "expected false for unspawned target")
	d, err := pool.GetOrCreate(context.Background(), "kiosk", "")
	require.NoError(t, err, "failed creating daemon")
	got, ok := pool.Get("kiosk")
	assert.True(t, ok, "expected pool.Get to find daemon")
	assert.Same(t, d, got, "expected pool.Get to return daemon")
	pool.MarkDirty()
	assert.True(t, d.IsDirty(), "expected daemon dirty after pool.MarkDirty()")
	_ = d.Close()
	_, ok = pool.Get("kiosk")
	assert.False(t, ok, "expected false for closed daemon")
}

func TestUnifiedProcessPool_SessionIDFor(t *testing.T) {
	t.Parallel()

	pool := &UnifiedProcessPool{daemons: map[string]*StreamingDaemon{
		"live":       {sessionID: "sess-live", state: StateReady},
		"closed":     {sessionID: "sess-closed", state: StateClosed},
		"nil-daemon": nil,
	}}

	tests := []struct {
		name      string
		pool      *UnifiedProcessPool
		targetKey string
		wantID    string
		wantOK    bool
	}{
		{name: "nil pool", pool: nil, targetKey: "live", wantID: "", wantOK: false},
		{name: "live daemon", pool: pool, targetKey: "live", wantID: "sess-live", wantOK: true},
		{name: "closed daemon", pool: pool, targetKey: "closed", wantID: "", wantOK: false},
		{name: "nil daemon entry", pool: pool, targetKey: "nil-daemon", wantID: "", wantOK: false},
		{name: "unknown target", pool: pool, targetKey: "missing", wantID: "", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			id, ok := tc.pool.SessionIDFor(tc.targetKey)
			assert.Equal(t, tc.wantOK, ok, "SessionIDFor() ok")
			assert.Equal(t, tc.wantID, id, "SessionIDFor() id")
		})
	}
}

type executeEphemeralCase struct {
	name, targetKey, prompt, spawnerOpt, echoRes, wantRes, wantErrSub string
	poolCfg                                                           PoolConfig
	isNilPool, isClosed, preCancel, wantErr                           bool
	timeout                                                           time.Duration
	wantErrIs                                                         error
}

func makeEphemeralSpawner(opt, echoRes string) DaemonSpawner {
	switch opt {
	case "echo":
		return newPipeMockSpawner(pipeMockSpawnerOpts{echoRes: echoRes})
	case "spawn_err":
		return newPipeMockSpawner(pipeMockSpawnerOpts{spawnErrOn: 1})
	case "stdin_closed":
		return newPipeMockSpawner(pipeMockSpawnerOpts{closeIn: true, pid: 203})
	default:
		return &MockDaemonSpawner{}
	}
}

func makeEphemeralContext(preCancel bool, timeout time.Duration) (context.Context, context.CancelFunc) {
	ctx := context.Background()
	if preCancel {
		cCtx, cancel := context.WithCancel(ctx)
		cancel()
		return cCtx, func() {}
	}
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return ctx, func() {}
}

func runExecuteEphemeralCase(t *testing.T, tt executeEphemeralCase) {
	t.Helper()
	spawner := makeEphemeralSpawner(tt.spawnerOpt, tt.echoRes)
	var pool *UnifiedProcessPool
	if !tt.isNilPool {
		pool = NewUnifiedProcessPool(tt.poolCfg, spawner)
		defer pool.Close()
		if tt.isClosed {
			_ = pool.Close()
		}
	}

	ctx, cancel := makeEphemeralContext(tt.preCancel, tt.timeout)
	defer cancel()

	res, err := pool.ExecuteEphemeral(ctx, tt.targetKey, tt.prompt)
	if tt.wantErr {
		require.Error(t, err, "expected error, got nil")
		if tt.wantErrIs != nil {
			assert.ErrorIs(t, err, tt.wantErrIs)
		}
		if tt.wantErrSub != "" {
			assert.ErrorContains(t, err, tt.wantErrSub)
		}
		return
	}
	require.NoError(t, err, "unexpected ExecuteEphemeral")
	require.Equal(t, tt.wantRes, res, "unexpected ExecuteEphemeral")
}

func TestUnifiedProcessPool_ExecuteEphemeral(t *testing.T) {
	tests := []executeEphemeralCase{
		{name: "success", targetKey: "ephemeral:classifier", prompt: "test prompt", poolCfg: PoolConfig{DefaultModel: "test-model"}, spawnerOpt: "echo", echoRes: "ephemeral result ok", wantRes: "ephemeral result ok"},
		{name: "nil pool error", targetKey: "key", prompt: "prompt", isNilPool: true, wantErr: true},
		{name: "empty targetKey error", targetKey: "", prompt: "prompt", wantErr: true, wantErrSub: "target key cannot be empty"},
		{name: "whitespace targetKey error", targetKey: "   ", prompt: "prompt", wantErr: true, wantErrSub: "target key cannot be empty"},
		{name: "context already cancelled", targetKey: "target", prompt: "prompt", spawnerOpt: "echo", preCancel: true, wantErr: true, wantErrIs: context.Canceled},
		{name: "context timeout awaiting result", targetKey: "target", prompt: "prompt", spawnerOpt: "mock", timeout: 20 * time.Millisecond, wantErr: true, wantErrIs: context.DeadlineExceeded},
		{name: "spawn failure", targetKey: "t1", prompt: "p1", spawnerOpt: "spawn_err", wantErr: true, wantErrSub: "daemon spawn failed"},
		{name: "closed pool failure", targetKey: "t2", prompt: "p2", spawnerOpt: "mock", isClosed: true, wantErr: true},
		{name: "stdin write failure", targetKey: "t3", prompt: "p3", spawnerOpt: "stdin_closed", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runExecuteEphemeralCase(t, tt)
		})
	}
}

func TestUnifiedProcessPool_EphemeralLLMFunc(t *testing.T) {
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{echoRes: "llm func reply"})
	pool := NewUnifiedProcessPool(PoolConfig{}, mock)
	defer pool.Close()
	llm := pool.EphemeralLLMFunc("target:classifier")
	res, err := llm(context.Background(), "any-model", "test prompt")
	require.NoError(t, err, "EphemeralLLMFunc failed")
	require.Equal(t, "llm func reply", res, "EphemeralLLMFunc failed")
	var nilPool *UnifiedProcessPool
	_, err = nilPool.EphemeralLLMFunc("target")(context.Background(), "model", "prompt")
	require.Error(t, err, "expected error from nil pool EphemeralLLMFunc")
}

type geminiHomeDirCase struct {
	name             string
	createBlocker    bool
	wantErrSub       string
	wantEnvSanitized bool
	saTokenSrc       string
	wantSATokenEnv   bool
}

func prepareGeminiHomeTarget(t *testing.T, tc geminiHomeDirCase) string {
	t.Helper()
	tmpDir := t.TempDir()
	if tc.createBlocker {
		blocker := filepath.Join(tmpDir, "blocker-file")
		require.NoError(t, os.WriteFile(blocker, []byte("blocker"), 0o644), "failed to create blocker file")
		t.Setenv("TMPDIR", blocker)
		return filepath.Join(tmpDir, "runtime-home")
	}
	t.Setenv("TMPDIR", tmpDir)
	if tc.wantEnvSanitized {
		return filepath.Join(tmpDir, "runtime-home")
	}
	return ""
}

func assertGeminiHomeEnvSanitized(t *testing.T, targetHome string, capturedEnv []string, daemon *StreamingDaemon) {
	t.Helper()
	require.NoDirExists(t, targetHome, "buildDaemonConfig must not create <home>")
	require.NoDirExists(t, filepath.Join(targetHome, ".gemini"), "expected .gemini not to be created by buildDaemonConfig")
	turnEnvDir := TurnEnvDir(targetHome)
	require.DirExists(t, turnEnvDir, "expected turn_env dir to exist")
	envStr := strings.Join(capturedEnv, "\n")
	expectedTurnEnv := filepath.Join(turnEnvDir, "kiosk.sh")
	assert.Contains(t, envStr, "HOME="+targetHome, "expected HOME in daemon env")
	assert.Contains(t, envStr, "GEMINI_CLI_HOME="+targetHome, "expected GEMINI_CLI_HOME in daemon env")
	assert.Contains(t, envStr, "TZ=America/Los_Angeles", "expected TZ in daemon env")
	assert.Contains(t, envStr, "BASH_ENV="+expectedTurnEnv, "expected BASH_ENV in daemon env")
	assert.Equal(t, expectedTurnEnv, daemon.cfg.TurnEnvFile, "TurnEnvFile")
}

func runGeminiHomeDirCase(t *testing.T, tc geminiHomeDirCase) {
	t.Helper()
	targetHome := prepareGeminiHomeTarget(t, tc)
	var capturedEnv []string
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) { capturedEnv = cfg.Env },
	})

	pool := NewUnifiedProcessPool(PoolConfig{
		GeminiHomeDir: targetHome,
		Env:           []string{"CUSTOM_A=1", "CUSTOM_B=2"},
		Timezone:      "America/Los_Angeles",
	}, mock)
	defer pool.Close()

	daemon, err := pool.GetOrCreate(context.Background(), "kiosk", "")
	if tc.wantErrSub != "" {
		require.ErrorContains(t, err, tc.wantErrSub)
		return
	}
	require.NoError(t, err, "unexpected GetOrCreate error")
	require.NotNil(t, daemon, "unexpected GetOrCreate daemon")
	if tc.wantEnvSanitized {
		assertGeminiHomeEnvSanitized(t, targetHome, capturedEnv, daemon)
	}
	wantTokenPath := ""
	if tc.wantSATokenEnv {
		wantTokenPath = filepath.Join(os.TempDir(), "aerial-turn-env", SanitizeDaemonTargetKey(targetHome), "sa-token")
	}
	assert.Equal(t, wantTokenPath, envValue(capturedEnv, "AERIAL_SA_TOKEN_PATH"), "AERIAL_SA_TOKEN_PATH")
}

func TestUnifiedProcessPool_GeminiHomeDirInjection(t *testing.T) {
	tests := []geminiHomeDirCase{
		{name: "CreateDirFailure", saTokenSrc: "token", createBlocker: true, wantErrSub: "failed to create turn env directory"},
		{name: "HomeDirInjectedSuccessfully", saTokenSrc: "token", wantEnvSanitized: true, wantSATokenEnv: true},
		{name: "UnreadableSATokenSourceOmitsExport", saTokenSrc: "token-dir", wantEnvSanitized: true},
		{name: "EmptyHomeDirIgnored", saTokenSrc: "token"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setTurnSATokenSrc(t, tc.saTokenSrc)
			runGeminiHomeDirCase(t, tc)
		})
	}
}

func TestUnifiedProcessPool_CloseConcurrentMultipleDaemons(t *testing.T) {
	pool := NewUnifiedProcessPool(PoolConfig{Model: "gemini-3.8-flash-low"}, newPipeMockSpawner(pipeMockSpawnerOpts{pid: 300}))
	ctx := context.Background()
	d1, err1 := pool.GetOrCreate(ctx, "target-a", "")
	d2, err2 := pool.GetOrCreate(ctx, "target-b", "")
	d3, err3 := pool.GetOrCreate(ctx, "target-c", "")
	require.NoError(t, err1, "failed creating daemons")
	require.NoError(t, err2, "failed creating daemons")
	require.NoError(t, err3, "failed creating daemons")
	require.NoError(t, pool.Close(), "unexpected pool.Close() error")
	assert.Equal(t, StateClosed, d1.State(), "expected d1 closed")
	assert.Equal(t, StateClosed, d2.State(), "expected d2 closed")
	assert.Equal(t, StateClosed, d3.State(), "expected d3 closed")
}

func TestUnifiedProcessPool_ConfigThreading(t *testing.T) {
	t.Parallel()
	logger := slog.New(slog.DiscardHandler)
	tests := []struct {
		name       string
		poolStack  string
		poolLogger *slog.Logger
		wantStack  string
		wantLogger *slog.Logger
	}{
		{name: "with stack and logger", poolStack: "dev", poolLogger: logger, wantStack: "dev", wantLogger: logger},
		{name: "empty defaults", poolStack: "", poolLogger: nil, wantStack: "", wantLogger: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var captured DaemonConfig
			mock := newPipeMockSpawner(pipeMockSpawnerOpts{
				onSpawn: func(cfg DaemonConfig) { captured = cfg },
			})
			pool := NewUnifiedProcessPool(PoolConfig{
				Stack:  tc.poolStack,
				Logger: tc.poolLogger,
			}, mock)
			defer pool.Close()
			d, err := pool.GetOrCreate(context.Background(), "t1", "")
			require.NoError(t, err, "unexpected error")
			require.NotNil(t, d, "unexpected nil daemon")
			assert.Equal(t, tc.wantStack, captured.Stack, "captured.Stack")
			assert.Same(t, tc.wantLogger, captured.Logger, "captured.Logger")
		})
	}
}

type dirtyEvictionCase struct {
	name, initialKey                                                                          string
	prewarmed, updatePre                                                                      []string
	spawnerErrOn, expectSpawns                                                                int
	killErr                                                                                   error
	markDirty, setInflight, closeBeforeMarkDirty, expectEvicted, expectRewarmed, expectClosed bool
}

func setupDirtyEvictionInitialDaemon(ctx context.Context, pool *UnifiedProcessPool, tc dirtyEvictionCase) (*StreamingDaemon, error) {
	if tc.initialKey == "" {
		return nil, nil
	}
	initialDaemon, err := pool.GetOrCreate(ctx, tc.initialKey, "")
	if err != nil {
		return nil, err
	}
	if tc.setInflight {
		initialDaemon.inflightMu.Lock()
		initialDaemon.inflight = append(initialDaemon.inflight, &TurnContext{TurnID: "inflight-1"})
		initialDaemon.inflightMu.Unlock()
	}
	return initialDaemon, nil
}

func assertDirtyEvictionExpectations(t *testing.T, pool *UnifiedProcessPool, initialDaemon *StreamingDaemon, tc dirtyEvictionCase, spawnCount *atomic.Int32) {
	t.Helper()
	if initialDaemon != nil {
		if tc.expectClosed {
			assert.Equal(t, StateClosed, initialDaemon.State(), "expected initial daemon closed")
		} else {
			assert.NotEqual(t, StateClosed, initialDaemon.State(), "expected initial daemon NOT closed")
		}
	}
	if tc.expectEvicted {
		_, ok := pool.Get(tc.initialKey)
		assert.False(t, ok, "expected %q evicted", tc.initialKey)
	}
	if tc.expectRewarmed {
		for _, target := range tc.prewarmed {
			d, ok := pool.Get(target)
			if assert.True(t, ok, "expected prewarmed %q ready", target) && assert.NotNil(t, d, "expected prewarmed %q ready", target) {
				assert.NotSame(t, initialDaemon, d, "expected prewarmed %q replaced", target)
				assert.NotEqual(t, StateClosed, d.State(), "expected prewarmed %q ready", target)
			}
		}
	}
	if tc.expectSpawns > 0 {
		assert.Equal(t, tc.expectSpawns, int(spawnCount.Load()), "total spawns")
	}
}

func runDirtyEvictionCase(t *testing.T, tc dirtyEvictionCase) {
	t.Helper()
	if tc.closeBeforeMarkDirty {
		pool := NewUnifiedProcessPool(PoolConfig{}, &MockDaemonSpawner{})
		_ = pool.Close()
		pool.MarkDirty()
		return
	}

	var spawnCount atomic.Int32
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		killErr:    tc.killErr,
		spawnErrOn: tc.spawnerErrOn,
		onSpawn:    func(cfg DaemonConfig) { spawnCount.Add(1) },
	})

	pool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: tc.prewarmed}, mock)
	defer pool.Close()

	ctx := context.Background()
	initialDaemon, err := setupDirtyEvictionInitialDaemon(ctx, pool, tc)
	require.NoError(t, err, "failed creating initial daemon")

	if len(tc.updatePre) > 0 {
		pool.UpdatePrewarmedTargets(tc.updatePre)
	}
	if tc.markDirty {
		pool.MarkDirty()
		waitPoolBackground(pool)
	}

	assertDirtyEvictionExpectations(t, pool, initialDaemon, tc, &spawnCount)
}

func TestUnifiedProcessPool_DirtyEvictionAndReconciliation_Suite(t *testing.T) {
	t.Parallel()
	tests := []dirtyEvictionCase{
		{name: "IdlePrewarmedEvictedAndReplaced", initialKey: "kiosk", markDirty: true, prewarmed: []string{"kiosk"}, expectEvicted: false, expectRewarmed: true, expectClosed: true, expectSpawns: 2},
		{name: "IdleNonPrewarmedEvictedAndClosed", initialKey: "thread-nonprewarmed", markDirty: true, prewarmed: []string{"kiosk"}, expectEvicted: true, expectRewarmed: true, expectClosed: true, expectSpawns: 2},
		{name: "InflightPreservedDuringMarkDirty", initialKey: "thread-inflight", markDirty: true, setInflight: true, expectEvicted: false, expectClosed: false, expectSpawns: 1},
		{name: "EvictedDaemonCloseErrorLogged", initialKey: "thread-evict-err", markDirty: true, killErr: errors.New("simulated eviction kill error"), expectEvicted: true, expectClosed: true, expectSpawns: 1},
		{name: "RewarmingFailureLogged", initialKey: "kiosk", markDirty: true, prewarmed: []string{"kiosk"}, spawnerErrOn: 2, expectEvicted: true, expectRewarmed: false, expectClosed: true, expectSpawns: 2},
		{name: "ReconcilesNewlyAddedPrewarmedTargets", initialKey: "kiosk", markDirty: true, prewarmed: []string{"kiosk"}, updatePre: []string{"touch-kiosk-2"}, expectEvicted: true, expectClosed: true, expectSpawns: 2},
		{name: "ClosedPoolMarkDirtyReturnsEarly", closeBeforeMarkDirty: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDirtyEvictionCase(t, tc)
		})
	}
}

func TestUnifiedProcessPool_InflightRotatedOnCompletion(t *testing.T) {
	t.Parallel()
	var spawnCounter atomic.Int32
	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) { spawnCounter.Add(1) },
	})
	pool := NewUnifiedProcessPool(PoolConfig{}, mock)
	defer pool.Close()

	d1, err := pool.GetOrCreate(context.Background(), "thread-inflight-rot", "")
	require.NoError(t, err, "failed creating initial daemon")
	d1.inflight = append(d1.inflight, &TurnContext{TurnID: "t-inflight", Sink: newMockTurnSink(), CreatedAt: time.Now()})
	pool.MarkDirty()
	require.NotEqual(t, StateClosed, d1.State(), "expected in-flight daemon not closed")
	require.True(t, d1.IsDirty(), "expected in-flight daemon marked dirty")
	d1.dispatchNDJSONLine(`{"event":"result","result":{"status":"SUCCESS","response":"finished"}}`)
	should, reason := pool.ShouldRotate(d1)
	require.True(t, should, "expected dirty daemon to indicate rotation needed after turn completion")
	require.NotEmpty(t, reason, "expected rotation reason after turn completion")
	rotatedSess, err := pool.RotateDaemon(context.Background(), "thread-inflight-rot", "")
	require.NoError(t, err, "rotation failed")
	require.NotNil(t, rotatedSess, "rotation failed")
	require.NotSame(t, d1, rotatedSess, "rotation failed")
	require.Equal(t, StateClosed, d1.State(), "rotation failed: d1 state")
	require.Equal(t, int32(2), spawnCounter.Load(), "rotation failed: spawn count")
	require.Equal(t, "fallback-id", (&unifiedSessionLease{sessionID: "fallback-id"}).SessionID(), "expected fallback session ID")
	_ = pool.Close()
	_, err = pool.RotateDaemon(context.Background(), "thread-inflight-rot", "")
	require.Error(t, err, "expected RotateDaemon error on closed pool")
}

func TestUnifiedProcessPool_MarkDirty_SingleflightBarrier(t *testing.T) {
	t.Parallel()
	var concurrentSpawns, maxConcurrentSpawns, totalSpawns atomic.Int32
	spawnGate := make(chan struct{})

	mock := newPipeMockSpawner(pipeMockSpawnerOpts{
		onSpawn: func(cfg DaemonConfig) {
			cur := concurrentSpawns.Add(1)
			defer concurrentSpawns.Add(-1)
			for {
				oldMax := maxConcurrentSpawns.Load()
				if cur <= oldMax || maxConcurrentSpawns.CompareAndSwap(oldMax, cur) {
					break
				}
			}
			if totalSpawns.Add(1) > 1 {
				<-spawnGate
			}
		},
	})

	pool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"kiosk"}}, mock)
	defer pool.Close()

	d1, err := pool.GetOrCreate(context.Background(), "kiosk", "")
	require.NoError(t, err, "failed creating initial daemon")
	require.Zero(t, d1.InflightCount(), "initial daemon inflight count")
	for range 10 {
		pool.MarkDirty()
	}
	close(spawnGate)
	waitPoolBackground(pool)
	d2, ok := pool.Get("kiosk")
	require.True(t, ok, "expected kiosk daemon replacement")
	require.NotNil(t, d2, "expected kiosk daemon replacement")
	require.NotSame(t, d1, d2, "expected kiosk daemon replacement")
	require.NotEqual(t, StateClosed, d2.State(), "expected kiosk daemon replacement")
	assert.LessOrEqual(t, maxConcurrentSpawns.Load(), int32(1), "spawn concurrency check failed")
	assert.Equal(t, int32(2), totalSpawns.Load(), "spawn concurrency check failed")
}

func TestUnifiedProcessPool_GetOrCreate_RejectsDirtyDaemon(t *testing.T) {
	tests := []struct {
		name         string
		killErr      error
		expectSpawns int
	}{
		{name: "SpawnsFreshAndClosesDirty", expectSpawns: 2},
		{name: "DirtyDaemonCloseErrorLogged", killErr: errors.New("simulated dirty daemon kill error"), expectSpawns: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var spawnCounter atomic.Int32
			var d1Ptr atomic.Pointer[StreamingDaemon]
			var d1StateDuringSpawn2 atomic.Value
			mock := newPipeMockSpawner(pipeMockSpawnerOpts{
				killErr: tc.killErr,
				onSpawn: func(cfg DaemonConfig) {
					if spawnCounter.Add(1) == 2 {
						if prev := d1Ptr.Load(); prev != nil {
							d1StateDuringSpawn2.Store(prev.State())
						}
					}
				},
			})

			pool := NewUnifiedProcessPool(PoolConfig{}, mock)
			defer pool.Close()

			ctx := context.Background()
			d1, err := pool.GetOrCreate(ctx, "thread-dirty-target", "")
			require.NoError(t, err, "initial GetOrCreate failed")
			d1Ptr.Store(d1)

			d1.MarkDirty()
			d2, err := pool.GetOrCreate(ctx, "thread-dirty-target", "")
			require.NoError(t, err, "second GetOrCreate failed")
			require.NotSame(t, d1, d2, "second GetOrCreate failed")
			require.False(t, d2.IsDirty(), "second GetOrCreate returned dirty daemon")

			waitPoolBackground(pool)
			assert.Equal(t, StateClosed, d1.State(), "rejected dirty daemon check failed: d1 state")
			if tc.expectSpawns > 0 {
				assert.Equal(t, tc.expectSpawns, int(spawnCounter.Load()), "rejected dirty daemon check failed: spawns")
			}
			assert.Equal(t, StateClosed, d1StateDuringSpawn2.Load(), "expected evicted daemon closed synchronously before spawning replacement")
		})
	}
}

func TestUnifiedProcessPool_UpdatePrewarmedTargets(t *testing.T) {
	t.Parallel()
	(*UnifiedProcessPool)(nil).UpdatePrewarmedTargets([]string{"test"})

	tests := []struct {
		name   string
		update []string
		want   []string
	}{
		{name: "NilClearsTargets", update: nil, want: nil},
		{name: "FiltersWhitespaceAndEmpty", update: []string{"  target1  ", "", "   ", "target2"}, want: []string{"target1", "target2"}},
		{name: "DeduplicatesTargets", update: []string{"kiosk", "kiosk", "touch-kiosk-2", "  kiosk  "}, want: []string{"kiosk", "touch-kiosk-2"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"initial"}}, &MockDaemonSpawner{})
			defer pool.Close()
			pool.UpdatePrewarmedTargets(tc.update)
			pool.mu.RLock()
			got := pool.cfg.PrewarmedTargets
			pool.mu.RUnlock()
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestUnifiedProcessPool_RegisterSpawnedDaemon_StateLifecycle(t *testing.T) {
	t.Parallel()
	pool := NewUnifiedProcessPool(PoolConfig{}, &MockDaemonSpawner{})
	defer pool.Close()

	d1 := &StreamingDaemon{state: StateReady}
	d2 := &StreamingDaemon{state: StateReady}
	require.NoError(t, pool.registerSpawnedDaemon("target", d1), "unexpected error registering d1")

	require.NoError(t, pool.registerSpawnedDaemon("target", d2), "unexpected error registering d2")
	pool.mu.RLock()
	stored := pool.daemons["target"]
	pool.mu.RUnlock()
	assert.Same(t, d2, stored, "expected d2 to be stored in pool.daemons")

	_ = pool.Close()
	d3 := &StreamingDaemon{state: StateReady}
	assert.Error(t, pool.registerSpawnedDaemon("target", d3), "expected error registering daemon on closed pool")
}

type idleReapingTestCase struct {
	name                string
	isLocked            bool
	closeBeforeRun      bool
	disableIdleEviction bool
	inflightCount       int
	turnCount           int
	maxTurns            int
	cancelRotation      bool
	idleDuration        time.Duration
	maxIdle             time.Duration
	wantEvicted         bool
	wantRotate          bool
}

func TestUnifiedProcessPool_ReapIdlePrewarmedDaemons(t *testing.T) {
	t.Parallel()

	tests := []idleReapingTestCase{
		{
			name:         "idle unleased daemon exceeding MaxIdle is reaped",
			idleDuration: 20 * time.Minute,
			maxIdle:      15 * time.Minute,
			turnCount:    5,
			maxTurns:     3,
			wantEvicted:  true,
			wantRotate:   true,
		},
		{
			name:           "recent unleased daemon below MaxIdle with cancelled rotation over limit",
			idleDuration:   5 * time.Minute,
			maxIdle:        15 * time.Minute,
			turnCount:      5,
			maxTurns:       3,
			cancelRotation: true,
			wantEvicted:    false,
			wantRotate:     false,
		},
		{
			name:         "locked daemon exceeding MaxIdle is kept untouched",
			isLocked:     true,
			idleDuration: 20 * time.Minute,
			maxIdle:      15 * time.Minute,
			turnCount:    1,
			maxTurns:     3,
			wantEvicted:  false,
			wantRotate:   false,
		},
		{
			name:          "active turn daemon exceeding MaxIdle is kept untouched",
			inflightCount: 1,
			idleDuration:  20 * time.Minute,
			maxIdle:       15 * time.Minute,
			turnCount:     1,
			maxTurns:      3,
			wantEvicted:   false,
			wantRotate:    false,
		},
		{
			name:                "idle eviction disabled daemon exceeding MaxIdle is kept",
			disableIdleEviction: true,
			idleDuration:        20 * time.Minute,
			maxIdle:             15 * time.Minute,
			turnCount:           1,
			maxTurns:            3,
			wantEvicted:         false,
			wantRotate:          false,
		},
		{
			name:           "closed pool reap is a safe no-op",
			closeBeforeRun: true,
			idleDuration:   20 * time.Minute,
			maxIdle:        15 * time.Minute,
			turnCount:      1,
			maxTurns:       3,
			wantEvicted:    false,
			wantRotate:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := NewUnifiedProcessPool(PoolConfig{MaxIdle: tc.maxIdle, MaxSessionTurns: tc.maxTurns, DisableIdleEviction: tc.disableIdleEviction}, &MockDaemonSpawner{})
			defer pool.Close()

			d := &StreamingDaemon{
				state:    StateReady,
				lastUsed: time.Now().Add(-tc.idleDuration),
			}
			if tc.inflightCount > 0 {
				d.inflight = []*TurnContext{{}}
			}

			lease := &unifiedSessionLease{
				pool:           pool,
				targetKey:      "target-test",
				daemon:         d,
				turnCount:      tc.turnCount,
				cancelRotation: tc.cancelRotation,
			}
			assert.Equal(t, tc.wantRotate, lease.ShouldRotate(), "ShouldRotate()")

			target := "target-test"
			pool.mu.Lock()
			pool.daemons[target] = d
			pool.mu.Unlock()

			if tc.isLocked {
				tl, acquired := pool.tryAcquireTargetLock(target)
				require.True(t, acquired, "failed to acquire target lock for test")
				defer pool.releaseTargetLock(target, tl)
			}
			if tc.closeBeforeRun {
				_ = pool.Close()
			}

			pool.reapIdlePrewarmedDaemons()
			waitPoolBackground(pool)

			pool.mu.RLock()
			_, exists := pool.daemons[target]
			pool.mu.RUnlock()

			if tc.wantEvicted {
				assert.False(t, exists, "expected daemon %q to be evicted from pool", target)
			}
			if !tc.wantEvicted && !tc.closeBeforeRun {
				assert.True(t, exists, "expected daemon %q to remain in pool", target)
			}
		})
	}
}

func TestUnifiedProcessPool_IdleWatchdogWithoutPrewarmedTargets(t *testing.T) {
	t.Parallel()
	pool := NewUnifiedProcessPool(PoolConfig{
		WatchdogInterval:    10 * time.Millisecond,
		MaxIdle:             20 * time.Millisecond,
		DisableIdleEviction: false,
	}, &MockDaemonSpawner{})
	defer func() {
		assert.NoError(t, pool.Close())
	}()

	d := &StreamingDaemon{
		state:    StateReady,
		lastUsed: time.Now().Add(-30 * time.Millisecond),
	}
	target := "idle-target"
	pool.mu.Lock()
	pool.daemons[target] = d
	pool.mu.Unlock()

	require.Eventually(t, func() bool {
		pool.mu.RLock()
		_, exists := pool.daemons[target]
		pool.mu.RUnlock()
		return !exists && d.State() == StateClosed
	}, 2*time.Second, 10*time.Millisecond, "expected background watchdog to evict and close idle unleased daemon")
}

func TestUnifiedProcessPool_ReapIdleMixedExemptAndNonExempt(t *testing.T) {
	t.Parallel()

	pool := NewUnifiedProcessPool(PoolConfig{
		MaxIdle:          15 * time.Minute,
		PrewarmedTargets: []string{" voice:kiosk-kitchen "},
		IsIdleEvictionExempt: func(targetKey string) bool {
			return targetKey == "discord:channel-room"
		},
	}, &MockDaemonSpawner{})
	defer func() {
		assert.NoError(t, pool.Close())
	}()

	staleTime := time.Now().Add(-20 * time.Minute)
	prewarmedDaemon := &StreamingDaemon{state: StateReady, lastUsed: staleTime}
	exemptDaemon := &StreamingDaemon{state: StateReady, lastUsed: staleTime}
	evictableDaemon := &StreamingDaemon{state: StateReady, lastUsed: staleTime}

	pool.mu.Lock()
	pool.daemons["voice:kiosk-kitchen"] = prewarmedDaemon
	pool.daemons["discord:channel-room"] = exemptDaemon
	pool.daemons["discord:thread-ephemeral"] = evictableDaemon
	pool.mu.Unlock()

	pool.reapIdlePrewarmedDaemons()
	waitPoolBackground(pool)

	pool.mu.RLock()
	_, prewarmedExists := pool.daemons["voice:kiosk-kitchen"]
	_, exemptExists := pool.daemons["discord:channel-room"]
	_, evictableExists := pool.daemons["discord:thread-ephemeral"]
	pool.mu.RUnlock()

	assert.True(t, prewarmedExists, "prewarmed target should remain in pool past MaxIdle")
	assert.True(t, exemptExists, "exempt target should remain in pool past MaxIdle")
	assert.False(t, evictableExists, "non-exempt target should be evicted past MaxIdle")
	assert.Equal(t, StateClosed, evictableDaemon.State(), "evicted daemon should be closed")
}

func TestUnifiedProcessPool_CloneConfig(t *testing.T) {
	t.Parallel()
	pool := NewUnifiedProcessPool(PoolConfig{
		GeminiHomeDir:    "/tmp/discord",
		Env:              []string{"A=1"},
		ExtraEnv:         []string{"B=2"},
		PrewarmedTargets: []string{"t1"},
	}, &MockDaemonSpawner{})
	defer func() {
		assert.NoError(t, pool.Close())
	}()

	cloned := pool.CloneConfig()
	cloned.Env[0] = "MUTATED=1"
	cloned.ExtraEnv[0] = "MUTATED=2"
	cloned.PrewarmedTargets[0] = "mutated"

	again := pool.CloneConfig()
	assert.Equal(t, []string{"A=1"}, again.Env)
	assert.Equal(t, []string{"B=2"}, again.ExtraEnv)
	assert.Equal(t, []string{"t1"}, again.PrewarmedTargets)
}

func TestUnifiedProcessPool_Initialize_SkipsRetiredTarget(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var spawned []string
	var pool *UnifiedProcessPool
	spawner := &MockDaemonSpawner{
		SpawnFn: func(_ context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			mu.Lock()
			spawned = append(spawned, cfg.ThreadID)
			mu.Unlock()
			if cfg.ThreadID == "w-0" {
				pool.UpdatePrewarmedTargets([]string{"w-0"})
			}
			return nil, nil, nil, nil, errors.New("stop spawn")
		},
	}
	pool = NewUnifiedProcessPool(PoolConfig{PrewarmedTargets: []string{"w-0", "w-1"}}, spawner)
	t.Cleanup(func() { _ = pool.Close() })

	require.NoError(t, pool.Initialize(context.Background()))
	mu.Lock()
	got := append([]string(nil), spawned...)
	mu.Unlock()
	assert.Equal(t, []string{"w-0"}, got)
}
