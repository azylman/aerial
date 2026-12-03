package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/azylman/aerial/services/transcripts/internal/config"
)

// TestMainFunc checks main wires its package vars into httpkit.RunService;
// the bootstrap branches themselves are covered by httpkit's TestRunService.
func TestMainFunc(t *testing.T) {
	origConfigPath, origLoad, origRun, origExit := configPath, loadConfigFn, runAppFn, exitFn
	t.Cleanup(func() {
		configPath, loadConfigFn, runAppFn, exitFn = origConfigPath, origLoad, origRun, origExit
	})

	exitCalled := false
	gotPort := ""
	exitFn = func(string, ...any) { exitCalled = true }
	loadConfigFn = func(string) (*config.Config, error) { return &config.Config{Port: "8080"}, nil }
	runAppFn = func(_ context.Context, cfg *config.Config) error {
		gotPort = cfg.Port
		return nil
	}

	main()

	assert.Equal(t, "8080", gotPort, "runAppFn cfg.Port")
	assert.False(t, exitCalled, "exitFn called on clean run")
}
