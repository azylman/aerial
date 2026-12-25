package runner

import (
	"context"
	"log/slog"
	"time"

	"github.com/azylman/aerial/services/eri/pkg/session"
)

type (
	MemoryRetriever         func(ctx context.Context, query string) (string, error)
	AmbientContextRetriever func(ctx context.Context) (string, error)
)

type SessionRecord struct {
	ActiveSessionID   string
	PreviousSessionID string
	TurnCount         int
}

type AgentSession interface {
	Send(prompt string, turn *TurnContext) error
	SessionID() string
}

type SessionLease interface {
	SessionID() string
	PreviousSessionID() string
	IsCold() bool
	IsEphemeral() bool
	TurnCount() int
	MarkDirty()
	Execute(ctx context.Context, turn *TurnContext) (*TurnResult, error)
	Release() error
}

type AgentPool interface {
	AcquireLease(ctx context.Context, targetKey string) (SessionLease, error)
	Initialize(ctx context.Context) error
	Close() error
}

// PoolConfig specifies parameters for initializing and configuring UnifiedProcessPool.
type PoolConfig struct {
	Engine, ClaudeBin, CodexBin, MuseBin                          string
	AgyBin, Model, DefaultModel, Cwd, GeminiHomeDir, Timezone     string
	Stack                                                         string
	Logger                                                        *slog.Logger
	Env, ExtraEnv, PrewarmedTargets                               []string
	MaxIdle, TargetLockTimeout, HandshakeTimeout                  time.Duration
	TranscriptRescuer                                             func(ctx context.Context, convID string, since time.Time) string
	TerminalTurnRescuer                                           func(ctx context.Context, convID string, since time.Time) string
	WatchdogInterval                                              time.Duration
	WatchdogIdleTimeout                                           time.Duration
	MemoryRetriever                                               MemoryRetriever
	AmbientContextRetriever                                       AmbientContextRetriever
	SessionManager                                                *session.Manager
	OnSessionRotated                                              func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error
	GetSessionRecord                                              func(ctx context.Context, targetKey string) (SessionRecord, error)
	MaxSessionTurns, MinSessionTurns, EmergencyRotationMultiplier int
	// MCPProxyPort is eri's HTTP port when MCP tracing is enabled ("" when disabled); daemons
	// then get ERI_DAEMON_ID and ERI_HOOK_ENDPOINT so the loopback MCP proxy can find their turn.
	MCPProxyPort string
	// DisableIdleEviction keeps pre-warmed daemons alive indefinitely instead of
	// reaping them after MaxIdle. Use for fixed-size pools (e.g. ephemeral workers)
	// where the target set is bounded; leave false for per-thread pools.
	DisableIdleEviction bool
	// IsIdleEvictionExempt exempts individual targets from MaxIdle reaping without affecting BeginDrain, MarkDirty, or Close.
	IsIdleEvictionExempt func(targetKey string) bool
	// ToolProfile and ToolProfileAllowed configure ERI_TOOL_PROFILE and ERI_TOOL_PROFILE_ALLOWED
	// on daemons spawned by this pool.
	ToolProfile        string
	ToolProfileAllowed string
	// ResolveBaseEnv optionally derives the base environment slice immediately
	// before spawning a daemon so live-rotated secrets (such as
	// CLAUDE_CODE_OAUTH_TOKEN) take effect without restarting the process.
	ResolveBaseEnv func(baseEnv []string) []string
}

// CloneConfig returns a copy of this pool's configuration with cloned slice fields so derived
// pools (such as isolated tool-profile runtimes) can override runtime home and env safely.
func (p *UnifiedProcessPool) CloneConfig() PoolConfig {
	p.mu.RLock()
	cfg := p.cfg
	p.mu.RUnlock()
	if cfg.Env != nil {
		cfg.Env = append([]string(nil), cfg.Env...)
	}
	if cfg.ExtraEnv != nil {
		cfg.ExtraEnv = append([]string(nil), cfg.ExtraEnv...)
	}
	if cfg.PrewarmedTargets != nil {
		cfg.PrewarmedTargets = append([]string(nil), cfg.PrewarmedTargets...)
	}
	return cfg
}
