package chaos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeCmdRunner struct {
	listOut string
}

func (f *fakeCmdRunner) Run(_ context.Context, _ string, _ string, args ...string) (string, error) {
	if len(args) > 0 && args[0] == "list" {
		return f.listOut, nil
	}
	return "", nil
}

func TestProcWrappers_BuildAndLifecycle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tmpDir := t.TempDir()

	port, err := AllocatePort(ctx)
	if err != nil || port <= 0 {
		t.Fatalf("AllocatePort = (%d, %v)", port, err)
	}

	bins, err := ResolveAndBuildBinaries(ctx, &fakeCmdRunner{
		listOut: "main example.com/crucible/cmd/worker\nmain example.com/crucible/cmd/api\n",
	}, tmpDir, "", "")
	if err != nil || len(bins) != 2 {
		t.Fatalf("ResolveAndBuildBinaries = (%v, %v)", bins, err)
	}

	binDir := t.TempDir()
	src := `package main
import (
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)
func main() {
	port := os.Getenv("HTTP_PORT")
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux}
	go func() {
		_ = srv.ListenAndServe()
	}()
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	<-ch
	fmt.Println("crucible-sigterm")
}
`
	if writeErr := os.WriteFile(filepath.Join(binDir, "go.mod"), []byte("module testproc\n\ngo 1.24\n"), 0o600); writeErr != nil {
		t.Fatalf("write go.mod: %v", writeErr)
	}
	if writeErr := os.WriteFile(filepath.Join(binDir, "main.go"), []byte(src), 0o600); writeErr != nil {
		t.Fatalf("write main.go: %v", writeErr)
	}

	binPath, err := ResolveAndBuildBinary(ctx, OSCommandRunner{}, binDir, ".", "")
	if err != nil {
		t.Fatalf("ResolveAndBuildBinary: %v", err)
	}

	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPath:    binPath,
		HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	if !strings.HasPrefix(h.BaseURL(), "http://127.0.0.1:") {
		t.Fatalf("BaseURL = %q", h.BaseURL())
	}

	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := h.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !strings.Contains(h.Logs(), "crucible-sigterm") {
		t.Fatalf("Logs missing sigterm marker: %q", h.Logs())
	}
}
