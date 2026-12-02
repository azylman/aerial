package chaos

import (
	"context"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

// ProcessConfig configures a single Relay process replica (one or more co-launched binaries).
type ProcessConfig = spec02.ProcessConfig

// ProcessHandle represents a running Relay process replica.
type ProcessHandle = spec02.ProcessHandle

// CommandRunner executes external commands (e.g. go list, go build).
type CommandRunner = spec02.CommandRunner

// OSCommandRunner executes commands via os/exec.
type OSCommandRunner = spec02.OSCommandRunner

// ReverseProxy distributes incoming HTTP/1.1 and HTTP/2 cleartext (h2c) requests
// round-robin across a fixed set of Relay replica target URLs.
type ReverseProxy = spec02.ReverseProxy

// StartProcess spawns one or more compiled Relay binaries as a single logical replica
// with shared environment variables and waits for GET /healthz to return 200 OK.
func StartProcess(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
	return spec02.StartProcess(ctx, cfg)
}

// AllocatePort reserves an available ephemeral TCP port on loopback.
func AllocatePort(ctx context.Context) (int, error) {
	return spec02.AllocatePort(ctx)
}

// StartReverseProxy creates and starts a round-robin reverse proxy on an ephemeral loopback port.
func StartReverseProxy(ctx context.Context, rawTargets []string) (*ReverseProxy, error) {
	return spec02.StartReverseProxy(ctx, rawTargets)
}

// ResolveAndBuildBinaries returns binaryPath if non-empty, compiles packagePath if specified,
// or discovers and compiles all main packages under ./cmd/... in workspaceDir.
func ResolveAndBuildBinaries(ctx context.Context, runner CommandRunner, workspaceDir, packagePath, binaryPath string) ([]string, error) {
	return spec02.ResolveAndBuildBinariesWithName(ctx, runner, workspaceDir, packagePath, binaryPath, "relay")
}
