package main

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/vanadis-restate/internal/app"
)

func TestMain_Execution(t *testing.T) {
	origLoad, origRun, origExit, origTracing, origRead := loadConfigFn, runAppFn, exitFn, initTracingFn, readFileFn
	t.Cleanup(func() {
		loadConfigFn, runAppFn, exitFn, initTracingFn, readFileFn = origLoad, origRun, origExit, origTracing, origRead
	})
	readFileFn = func(string) ([]byte, error) {
		return []byte("vanadis_restate:\n  github_owner: acme\n  github_app_id: \"1111\"\n"), nil
	}
	var tracedService string
	flushes := 0
	initTracingFn = func(_ context.Context, service, _ string) (tracing.Config, func()) {
		tracedService = service
		return tracing.Config{}, func() { flushes++ }
	}

	loadConfigFn = func(func(string) string) (app.Config, error) {
		return app.Config{HealthPort: "4026", RestatePort: "9080", VanadisURL: "http://vanadis.aerial:4025", GitHubAppID: "9991", GitHubAppInstallationID: "9992"}, nil
	}

	// 1. Success case: the owner and App IDs read at startup reach RunApp
	var got app.Config
	runAppFn = func(ctx context.Context, cfg app.Config) error {
		got = cfg
		return nil
	}
	exited := false
	exitFn = func(format string, v ...any) {
		exited = true
	}
	main()
	assert.False(t, exited)
	assert.Equal(t, "vanadis-restate", tracedService)
	assert.Equal(t, 1, flushes)
	assert.Equal(t, "acme", got.GitHubOwner)
	assert.Equal(t, "1111", got.GitHubAppID)
	assert.Equal(t, "9992", got.GitHubAppInstallationID)

	// 2. Error case
	runAppFn = func(ctx context.Context, cfg app.Config) error {
		return errors.New("startup failed")
	}
	main()
	assert.True(t, exited)

	// 3. Missing github_owner exits before RunApp
	exited = false
	ran := false
	runAppFn = func(context.Context, app.Config) error {
		ran = true
		return nil
	}
	readFileFn = func(string) ([]byte, error) { return []byte("vanadis_restate: {}\n"), nil }
	main()
	assert.True(t, exited)
	assert.False(t, ran)

	// 4. Config load error exits before RunApp (with valid service settings YAML so ReadServiceSettings would succeed)
	exited = false
	ran = false
	var exitArgs []any
	exitFn = func(format string, v ...any) {
		exited = true
		exitArgs = v
	}
	readFileFn = func(string) ([]byte, error) {
		return []byte("vanadis_restate:\n  github_owner: acme\n  github_app_id: \"1111\"\n"), nil
	}
	loadErr := errors.New("POSTGRES_PASSWORD is required when POSTGRES_HOST is set")
	loadConfigFn = func(func(string) string) (app.Config, error) {
		return app.Config{}, loadErr
	}
	main()
	assert.True(t, exited)
	assert.False(t, ran)
	if assert.Len(t, exitArgs, 1) {
		gotErr, ok := exitArgs[0].(error)
		assert.True(t, ok)
		assert.ErrorIs(t, gotErr, loadErr)
	}
}
