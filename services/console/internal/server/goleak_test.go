package server

import (
	"os"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/pkg/hermetictest"
)

// spanRecorder captures every span the console records under test.
var spanRecorder = tracetest.NewSpanRecorder()

// testSATokenPath is the temp service-account token every test client reads, so the pod's
// real token is never sent to a test server.
var testSATokenPath string

// testClients are upstream clients that read testSATokenPath.
var testClients upstreamClients

// installTestTracing installs sampled spans and W3C propagation, as in production. Tests that run
// main() restore it, since tracing.Init replaces the globals.
func installTestTracing() {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
}

// init runs before TestMain, so it installs the loopback guard itself before any client
// captures http.DefaultTransport.
func init() {
	hermetictest.Install()
	f, err := os.CreateTemp("", "console-test-sa-token-*")
	if err != nil {
		return
	}
	_, _ = f.WriteString("test-sa-token")
	_ = f.Close()
	testSATokenPath = f.Name()
	testClients = newUpstreamClients(testSATokenPath)
}

func TestMain(m *testing.M) {
	installTestTracing()
	hermetictest.Main(m,
		hermetictest.WithCleanup(closeConsoleTestClients),
		hermetictest.WithCleanup(func() {
			if testSATokenPath != "" {
				_ = os.Remove(testSATokenPath)
			}
		}),
	)
}

// closeConsoleTestClients drops idle connections on the console's package-level clients so
// goleak sees no lingering transport goroutines.
func closeConsoleTestClients() {
	brainBaseTransport.CloseIdleConnections()
	vanadisBaseTransport.CloseIdleConnections()
	if k8sHTTPClient != nil {
		k8sHTTPClient.CloseIdleConnections()
	}
	if globalGHPoller != nil && globalGHPoller.client != nil {
		globalGHPoller.client.CloseIdleConnections()
	}
}
