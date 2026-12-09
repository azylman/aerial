// Package tracing is the single home of OpenTelemetry setup for every Aerial Go service.
//
// Services load their settings with LoadConfig, install the global tracer provider and
// W3C TraceContext + Baggage propagator with Setup, wrap inbound handlers with Middleware and
// outbound clients with Transport. Span attributes never carry request content: no tool
// arguments, credentials, URL paths or query strings. Prompt and response text is recorded
// only when an operator sets capture_content, and then only through ContentAttr, which
// caps it. Secret values are masked by the OpenTelemetry Collector in front of VictoriaTraces.
package tracing

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/samber/oops"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"gopkg.in/yaml.v3"
)

const errDomain = "pkg.tracing"

// ScopeName is the instrumentation scope used for spans created by this package.
const ScopeName = "github.com/azylman/aerial/pkg/tracing"

// Attribute keys shared by Aerial services.
const (
	AttrAgent         = attribute.Key("aerial.agent")
	AttrStack         = attribute.Key("aerial.stack")
	AttrMCPMethodName = attribute.Key("mcp.method.name")
	AttrGenAIToolName = attribute.Key("gen_ai.tool.name")
	// AttrGenAIInputMessages and AttrGenAIOutputMessages carry captured prompt and response
	// text (see ContentAttr); they are only set when Config.CaptureContent is on.
	AttrGenAIInputMessages  = attribute.Key("gen_ai.input.messages")
	AttrGenAIOutputMessages = attribute.Key("gen_ai.output.messages")
)

// Message roles accepted by ContentAttr.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// Config is the content of /config/tracing/tracing.yaml.
type Config struct {
	Enabled     bool    `yaml:"enabled"`
	Endpoint    string  `yaml:"endpoint"`
	SampleRatio float64 `yaml:"sample_ratio"`
	Agent       string  `yaml:"agent"`
	Stack       string  `yaml:"stack"`
	// CaptureContent records size-capped prompt and response text on agent spans.
	// Off by default: span content is otherwise limited to names, sizes and usage.
	CaptureContent bool `yaml:"capture_content"`
}

// LoadConfig reads a tracing config file. A missing file yields a disabled Config and no
// error so services run untraced until the config is delivered. Malformed YAML, or an
// enabled config without an endpoint, returns an error; callers log it and run disabled.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, oops.In(errDomain).Wrapf(err, "read tracing config")
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, oops.In(errDomain).Wrapf(err, "parse tracing config")
	}
	if cfg.Enabled && strings.TrimSpace(cfg.Endpoint) == "" {
		return Config{}, oops.In(errDomain).New("tracing config: endpoint is required when enabled")
	}
	if cfg.SampleRatio < 0 || cfg.SampleRatio > 1 {
		return Config{}, oops.In(errDomain).Errorf("tracing config: sample_ratio %v must be within [0, 1]", cfg.SampleRatio)
	}
	return cfg, nil
}

// sampleRatio treats an unset (zero) ratio as "sample everything"; disabling is done with enabled: false.
func (c Config) sampleRatio() float64 {
	if c.SampleRatio <= 0 {
		return 1
	}
	return c.SampleRatio
}

// Setup installs the global W3C TraceContext + Baggage propagator and tracer provider for
// service. A disabled config installs a noop provider: no spans are exported, but inbound
// traceparent and baggage headers are still extracted and forwarded on outbound calls. The
// returned shutdown flushes pending spans and must be called on SIGTERM.
//
// The YAML config is the source of truth; the standard OpenTelemetry SDK variables are the
// only override layer. OTEL_EXPORTER_OTLP_TRACES_ENDPOINT or OTEL_EXPORTER_OTLP_ENDPOINT
// replaces the YAML endpoint, OTEL_TRACES_SAMPLER (with OTEL_TRACES_SAMPLER_ARG) replaces the
// YAML ratio sampler, and OTEL_RESOURCE_ATTRIBUTES / OTEL_SERVICE_NAME extend or override the
// resource (see newResource).
func Setup(ctx context.Context, service string, cfg Config) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if !cfg.Enabled {
		otel.SetTracerProvider(noop.NewTracerProvider())
		return func(context.Context) error { return nil }, nil
	}
	env := envOverrides(os.Getenv)
	var exporterOpts []otlptracehttp.Option
	if !env.endpoint {
		exporterOpts = append(exporterOpts, otlptracehttp.WithEndpointURL(cfg.Endpoint))
	}
	exporter, err := otlptracehttp.New(ctx, exporterOpts...)
	if err != nil {
		otel.SetTracerProvider(noop.NewTracerProvider())
		return func(context.Context) error { return nil }, oops.In(errDomain).Wrapf(err, "create otlp exporter")
	}
	res, err := newResource(ctx, service, cfg)
	if err != nil {
		// resource.New still returns every attribute it could detect; a malformed
		// OTEL_RESOURCE_ATTRIBUTES must not turn tracing off.
		log.Printf("[Tracing] Partial resource detection: %v", err)
	}
	opts := []sdktrace.TracerProviderOption{sdktrace.WithBatcher(exporter), sdktrace.WithResource(res)}
	if !env.sampler {
		opts = append(opts, sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.sampleRatio()))))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)
	return tp.Shutdown, nil
}

// sdkEnvOverrides reports which YAML settings a standard OTEL_* SDK variable replaces.
type sdkEnvOverrides struct {
	endpoint bool // otlptracehttp reads OTEL_EXPORTER_OTLP_TRACES_ENDPOINT / OTEL_EXPORTER_OTLP_ENDPOINT
	sampler  bool // the SDK reads OTEL_TRACES_SAMPLER / OTEL_TRACES_SAMPLER_ARG
}

func envOverrides(getenv func(string) string) sdkEnvOverrides {
	set := func(key string) bool { return strings.TrimSpace(getenv(key)) != "" }
	return sdkEnvOverrides{
		endpoint: set("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") || set("OTEL_EXPORTER_OTLP_ENDPOINT"),
		sampler:  set("OTEL_TRACES_SAMPLER"),
	}
}

// newResource describes service with semantic-convention attributes: service.name,
// service.namespace (the agent/stack, omitted when empty), the telemetry.sdk.* attributes, and the
// aerial.agent resource attribute (with aerial.stack kept for backward-compatible saved queries).
// OTEL_RESOURCE_ATTRIBUTES (k8s.*, service.version) and OTEL_SERVICE_NAME are applied last,
// so they win per SDK precedence.
func newResource(ctx context.Context, service string, cfg Config) (*resource.Resource, error) {
	attrs := []attribute.KeyValue{semconv.ServiceName(service)}
	agent := strings.TrimSpace(cfg.Agent)
	if agent == "" {
		agent = strings.TrimSpace(cfg.Stack)
	}
	if agent != "" {
		attrs = append(attrs, semconv.ServiceNamespace(agent))
	}
	if agent != "" {
		attrs = append(attrs, AttrAgent.String(agent))
	}
	attrs = append(attrs, AttrStack.String(agent))
	return resource.New(ctx,
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithAttributes(attrs...),
		resource.WithTelemetrySDK(),
		resource.WithFromEnv(),
	)
}

// DefaultConfigPath is where every traced service reads its config, mounted from the optional
// tracing-config ConfigMap; an absent file means tracing is off.
const DefaultConfigPath = "/config/tracing/tracing.yaml"

// Init loads the config at path and runs Setup for service. Config and setup errors are logged
// and leave the service with propagation only. It returns the effective config (Enabled is false
// unless spans are actually exported) and a func that flushes pending spans on shutdown.
func Init(ctx context.Context, service, path string) (Config, func()) {
	cfg, err := LoadConfig(path)
	if err != nil {
		log.Printf("[Tracing] Invalid tracing config, running with tracing disabled: %v", err)
		cfg = Config{}
	}
	shutdown, err := Setup(ctx, service, cfg)
	if err != nil {
		log.Printf("[Tracing] Setup failed, running with tracing disabled: %v", err)
		cfg.Enabled = false
	}
	return cfg, func() {
		// Runs at shutdown, usually after ctx is canceled; the flush gets its own grace period.
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := shutdown(flushCtx); err != nil {
			log.Printf("[Tracing] Shutdown failed: %v", err)
		}
	}
}

// Tracer returns the global tracer for Aerial's instrumentation scope.
func Tracer() trace.Tracer {
	return otel.Tracer(ScopeName)
}

// Client returns a copy of c (a zero client when nil) whose transport is wrapped with Transport,
// keeping its timeout and other settings.
func Client(c *http.Client) *http.Client {
	var out http.Client
	if c != nil {
		out = *c
	}
	out.Transport = Transport(out.Transport)
	return &out
}

// ExternalClient returns a copy of c (a zero client when nil) whose transport is wrapped with
// ExternalTransport, keeping its timeout and other settings. Use it for third-party APIs.
func ExternalClient(c *http.Client) *http.Client {
	var out http.Client
	if c != nil {
		out = *c
	}
	out.Transport = ExternalTransport(out.Transport)
	return &out
}

// ContextWithTraceparent returns ctx carrying the remote span context parsed from a W3C
// traceparent value persisted on queued work (see Traceparent). Empty or malformed values
// return ctx unchanged.
func ContextWithTraceparent(ctx context.Context, traceparent string) context.Context {
	if traceparent == "" {
		return ctx
	}
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// Traceparent renders the span context carried by ctx as a W3C traceparent header value,
// or "" when ctx carries no valid span context. Used to persist trace context on queued work.
func Traceparent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// TraceparentFromContext returns the W3C traceparent carried by ctx, or "" if none.
func TraceparentFromContext(ctx context.Context) string {
	return Traceparent(ctx)
}

// Middleware extracts inbound trace context and wraps next in a server span named
// "<METHOD> <route pattern>" (operation when no route matched). When Middleware wraps a
// handler the mux already routed, the span is named up front so next may rename it (e.g.
// "mcp tools/call"); when it wraps a whole mux, the name is set after routing. Attributes
// never include the URL path or query string. Probe paths (/health, /healthz, /readyz,
// /livez, /metrics) are served without a span.
func Middleware(operation string, next http.Handler) http.Handler {
	return newMiddleware(otel.GetTracerProvider(), otel.GetTextMapPropagator(), operation, next)
}

func newMiddleware(tp trace.TracerProvider, prop propagation.TextMapPropagator, operation string, next http.Handler) http.Handler {
	tracer := tp.Tracer(ScopeName)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probePaths[r.URL.Path] {
			// Health and scrape probes are served untraced: no span, no extracted context.
			next.ServeHTTP(w, r)
			return
		}
		ctx := prop.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		name, attrs := operation, []attribute.KeyValue{attribute.String("http.request.method", r.Method)}
		preRouted := routeFromPattern(routedPattern(next, r))
		if preRouted != "" {
			name = r.Method + " " + preRouted
			attrs = append(attrs, attribute.String("http.route", preRouted))
		}
		ctx, span := tracer.Start(ctx, name, trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(attrs...))
		defer span.End()

		rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		req := r.WithContext(ctx)
		next.ServeHTTP(rec, req)

		if route := routeFromPattern(req.Pattern); preRouted == "" && route != "" {
			span.SetName(r.Method + " " + route)
			span.SetAttributes(attribute.String("http.route", route))
		}
		span.SetAttributes(attribute.Int("http.response.status_code", rec.status))
		if rec.status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, "")
		}
	})
}

// routedPattern returns the ServeMux pattern for r. When next is a whole *http.ServeMux the
// pattern is resolved before routing, so the span is named up front and a routed handler may
// still rename it (e.g. "mcp tools/call").
func routedPattern(next http.Handler, r *http.Request) string {
	if mux, ok := next.(*http.ServeMux); ok && r.Pattern == "" {
		_, pattern := mux.Handler(r)
		return pattern
	}
	return r.Pattern
}

// probePaths are liveness, readiness and metrics endpoints that Middleware never traces.
var probePaths = map[string]bool{
	"/health":  true,
	"/healthz": true,
	"/readyz":  true,
	"/livez":   true,
	"/metrics": true,
}

// routeFromPattern strips the optional method and host from a ServeMux pattern.
func routeFromPattern(pattern string) string {
	if _, after, ok := strings.Cut(pattern, " "); ok {
		pattern = strings.TrimSpace(after)
	}
	if i := strings.IndexByte(pattern, '/'); i > 0 {
		pattern = pattern[i:]
	}
	return pattern
}

type statusWriter struct {
	http.ResponseWriter

	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status, w.wroteHeader = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Hijack hands the connection to websocket upgraders, which assert http.Hijacker on the writer
// directly instead of using http.ResponseController. A successful hijack records 101.
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil && !w.wroteHeader {
		w.status, w.wroteHeader = http.StatusSwitchingProtocols, true
	}
	return conn, rw, err
}

// Transport wraps base (http.DefaultTransport when nil) with client spans and traceparent
// injection. The url.full attribute is reduced to scheme://host.
func Transport(base http.RoundTripper) http.RoundTripper {
	return newTransport(otel.GetTracerProvider(), otel.GetTextMapPropagator(), base, true)
}

// ExternalTransport wraps base (http.DefaultTransport when nil) for third-party APIs: it records
// a client span only when the request context already carries a span (background calls stay
// untraced instead of opening orphan roots) and never adds trace headers to the request.
func ExternalTransport(base http.RoundTripper) http.RoundTripper {
	return newTransport(otel.GetTracerProvider(), otel.GetTextMapPropagator(), base, false)
}

func newTransport(tp trace.TracerProvider, prop propagation.TextMapPropagator, base http.RoundTripper, propagate bool) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &transport{base: base, tracer: tp.Tracer(ScopeName), prop: prop, propagate: propagate}
}

type transport struct {
	base   http.RoundTripper
	tracer trace.Tracer
	prop   propagation.TextMapPropagator
	// propagate injects trace headers and traces untraced requests as roots; external
	// transports leave both off.
	propagate bool
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !t.propagate && !trace.SpanContextFromContext(r.Context()).IsValid() {
		return t.base.RoundTrip(r)
	}
	ctx, span := t.tracer.Start(r.Context(), r.Method,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("http.request.method", r.Method),
			attribute.String("server.address", r.URL.Hostname()),
			attribute.String("url.full", originOnly(r.URL)),
		),
	)
	defer span.End()

	out := r.WithContext(ctx)
	if t.propagate {
		out = r.Clone(ctx)
		t.prop.Inject(ctx, propagation.HeaderCarrier(out.Header))
	}
	resp, err := t.base.RoundTrip(out)
	if err != nil {
		span.SetStatus(codes.Error, transportErrorMessage(err))
		return resp, err
	}
	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, "")
	}
	return resp, nil
}

// CloseIdleConnections forwards to the base transport so http.Client.CloseIdleConnections keeps
// working on wrapped clients.
func (t *transport) CloseIdleConnections() {
	if c, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// Unwrap returns the underlying RoundTripper so callers can inspect or unwrap it.
func (t *transport) Unwrap() http.RoundTripper {
	return t.base
}

func originOnly(u *url.URL) string {
	if u == nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

// transportErrorMessage drops the request URL that *url.Error embeds in its message.
func transportErrorMessage(err error) string {
	var uerr *url.Error
	if errors.As(err, &uerr) && uerr.Err != nil {
		return uerr.Op + ": " + uerr.Err.Error()
	}
	return err.Error()
}

// MCPRequestAttrs extracts the JSON-RPC method (and the tool name for tools/call) from an
// MCP request body. Arguments and every other param are never returned.
func MCPRequestAttrs(body []byte) []attribute.KeyValue {
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Method == "" {
		return nil
	}
	attrs := []attribute.KeyValue{AttrMCPMethodName.String(req.Method)}
	if req.Method != "tools/call" {
		return attrs
	}
	var call struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(req.Params, &call) == nil && call.Name != "" {
		attrs = append(attrs, AttrGenAIToolName.String(call.Name))
	}
	return attrs
}

// MaxContentRunes caps the text ContentAttr records, truncation marker included.
const MaxContentRunes = 16384

const (
	truncatedPrefix = "[truncated]…"
	truncatedSuffix = "…[truncated]"
)

// ContentAttr returns key set to text as OpenTelemetry gen_ai message JSON
// ([{"role":role,"parts":[{"type":"text","content":text}]}]). The text is
// capped at MaxContentRunes: user input keeps its tail (prompts put history first and the request
// last), anything else keeps its head.
func ContentAttr(key attribute.Key, role, text string) attribute.KeyValue {
	type part struct {
		Type    string `json:"type"`
		Content string `json:"content"`
	}
	type message struct {
		Role  string `json:"role"`
		Parts []part `json:"parts"`
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep Discord mentions like <@123> readable
	if err := enc.Encode([]message{{Role: role, Parts: []part{{Type: "text", Content: capContent(role, text)}}}}); err != nil {
		return key.String("") // unreachable: string-only structs always encode
	}
	return key.String(strings.TrimSuffix(buf.String(), "\n"))
}

// capContent truncates text to MaxContentRunes runes, keeping the tail of user input and the
// head of everything else.
func capContent(role, text string) string {
	runes := []rune(text)
	if len(runes) <= MaxContentRunes {
		return text
	}
	if role == RoleUser {
		keep := MaxContentRunes - len([]rune(truncatedPrefix))
		return truncatedPrefix + string(runes[len(runes)-keep:])
	}
	keep := MaxContentRunes - len([]rune(truncatedSuffix))
	return string(runes[:keep]) + truncatedSuffix
}

// SlogHandler wraps h so every record logged with a context carrying a valid span gains
// trace_id and span_id attributes, joining logs to traces.
func SlogHandler(h slog.Handler) slog.Handler {
	return slogHandler{Handler: h}
}

type slogHandler struct{ slog.Handler }

func (h slogHandler) Handle(ctx context.Context, r slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		r = r.Clone()
		r.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	return h.Handler.Handle(ctx, r)
}

func (h slogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return slogHandler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h slogHandler) WithGroup(name string) slog.Handler {
	return slogHandler{Handler: h.Handler.WithGroup(name)}
}
