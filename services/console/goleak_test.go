package main

import (
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/pkg/hermetictest"
)

// spanRecorder captures every span the console records under test.
var spanRecorder = tracetest.NewSpanRecorder()

// installTestTracing installs sampled spans and W3C propagation.
func installTestTracing() {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
}

func init() {
	hermetictest.Install()
}

func TestMain(m *testing.M) {
	installTestTracing()
	hermetictest.Main(m)
}
