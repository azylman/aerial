package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/otelcol"
)

func TestComponentsRegistersRequiredFactories(t *testing.T) {
	t.Parallel()

	factories, err := components()
	require.NoError(t, err)

	assert.NotNil(t, factories.Telemetry)

	assert.Len(t, factories.Extensions, 1)
	assert.Contains(t, factories.Extensions, component.MustNewType("health_check"))

	assert.Len(t, factories.Receivers, 1)
	assert.Contains(t, factories.Receivers, component.MustNewType("otlp"))

	assert.Len(t, factories.Processors, 3)
	assert.Contains(t, factories.Processors, component.MustNewType("memory_limiter"))
	assert.Contains(t, factories.Processors, component.MustNewType("transform"))
	assert.Contains(t, factories.Processors, component.MustNewType("batch"))

	// otlphttpexporter registers both "otlphttp" and its deprecated alias "otlp_http".
	assert.Contains(t, factories.Exporters, component.MustNewType("otlphttp"))
	for typ := range factories.Exporters {
		assert.Contains(t, []string{"otlphttp", "otlp_http"}, typ.String())
	}
}

func TestConfigProviderValidatesRedactionConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	statementsPath := filepath.Join(dir, "statements.yaml")
	statementsYAML := `- context: span
  statements:
    - replace_all_patterns(span.attributes, "value", "aerial-redaction-canary-5e1f9b", "[REDACTED]")
`
	require.NoError(t, os.WriteFile(statementsPath, []byte(statementsYAML), 0o600))

	configPath := filepath.Join(dir, "config.yaml")
	configYAML := fmt.Sprintf(`extensions:
  health_check:
    endpoint: 0.0.0.0:13133
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
      http:
        endpoint: 0.0.0.0:4318
processors:
  memory_limiter:
    check_interval: 1s
    limit_percentage: 80
    spike_limit_percentage: 20
  transform/redact:
    error_mode: silent
    trace_statements: ${file:%s}
  batch:
    send_batch_size: 1024
    timeout: 2s
exporters:
  otlphttp/victoriatraces:
    traces_endpoint: http://victoriatraces.default.svc.cluster.local:10428/insert/opentelemetry/v1/traces
    compression: gzip
service:
  extensions: [health_check]
  telemetry:
    logs:
      encoding: json
    metrics:
      level: normal
      readers:
        - pull:
            exporter:
              prometheus:
                host: 0.0.0.0
                port: 8888
  pipelines:
    traces:
      receivers: [otlp]
      processors: [memory_limiter, transform/redact, batch]
      exporters: [otlphttp/victoriatraces]
`, statementsPath)
	require.NoError(t, os.WriteFile(configPath, []byte(configYAML), 0o600))

	factories, err := components()
	require.NoError(t, err)

	provider, err := otelcol.NewConfigProvider(configProviderSettings([]string{configPath}))
	require.NoError(t, err)

	cfg, err := provider.Get(t.Context(), factories)
	require.NoError(t, err)
	require.NoError(t, cfg.Validate())
}

func TestNewCommandAndRun(t *testing.T) {
	t.Parallel()

	cmd := newCommand()
	require.NotNil(t, cmd)
	assert.Equal(t, "otel-collector", cmd.Use)

	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--help"})
	assert.Equal(t, 0, run(cmd, &stderr))
	assert.Contains(t, stdout.String(), "otel-collector")

	badCmd := newCommand()
	badCmd.SetOut(&stdout)
	badCmd.SetErr(&stderr)
	badCmd.SetArgs([]string{"--definitely-invalid-flag"})
	assert.Equal(t, 1, run(badCmd, &stderr))
	assert.Contains(t, stderr.String(), "collector server run finished with error")
}
