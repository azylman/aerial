package chaos

import (
	"context"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

// ProcessConfig configures a single Dockyard process replica (one or more co-launched binaries).
type ProcessConfig = spec02.ProcessConfig

// ProcessHandle represents a running Dockyard process replica.
type ProcessHandle = spec02.ProcessHandle

// CommandRunner executes external commands (e.g. go list, go build).
type CommandRunner = spec02.CommandRunner

// OSCommandRunner executes commands via os/exec.
type OSCommandRunner = spec02.OSCommandRunner

// StartProcess spawns one or more compiled Dockyard binaries as a single logical replica
// with shared environment variables and waits for GET /healthz to return 200 OK.
func StartProcess(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
	return spec02.StartProcess(ctx, cfg)
}

// AllocatePort reserves an available ephemeral TCP port on loopback.
func AllocatePort(ctx context.Context) (int, error) {
	return spec02.AllocatePort(ctx)
}

// ResolveAndBuildBinaries returns binaryPath if non-empty, compiles packagePath if specified,
// or discovers and compiles all main packages under ./cmd/... in workspaceDir.
func ResolveAndBuildBinaries(ctx context.Context, runner CommandRunner, workspaceDir, packagePath, binaryPath string) ([]string, error) {
	return spec02.ResolveAndBuildBinariesWithName(ctx, runner, workspaceDir, packagePath, binaryPath, "dockyard")
}
