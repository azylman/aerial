package metrics

import (
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
)

func TestMetricsRegistryAndHandler(t *testing.T) {
	RecordTurnCompleted("success", "direct", "gemini-2.5-pro", 1500*time.Millisecond)
	RecordTokens("gemini-2.5-pro", "general", 100, 50, 25, 10, 185)
	RecordClassifierRun("success", "gemini-2.5-flash", 250*time.Millisecond, 0.95, "triage_pass")
	RecordRunnerExecution("success", "gemini-2.5-pro", "discord", 2000*time.Millisecond)
	RecordRunnerExecution("success", "gemini-2.5-flash", "voice", 350*time.Millisecond)
	RecordRunnerError("transient", "gemini-2.5-pro")
	RecordDelivery("success", 120*time.Millisecond)
	RecordMessageChunked()
	RecordThreadCreated("created")
	RecordThreadTitleDuration("success", "gemini-2.5-flash", 150*time.Millisecond)
	RecordDBQuery("insert_message", "success", 5*time.Millisecond)
	RecordHTTPRequest("/prompt", "POST", "200", 15*time.Millisecond)
	RecordChannelHistoryFetch("discord_api", "success", 150*time.Millisecond, 15)
	RecordWebhookDispatch("on_wake", "success", 25*time.Millisecond)
	RecordSessionRotation("pre_flight", "channel", "turns")
	RecordUnrotatedSessionTurn()
	RecordYieldTrap("resumed", "stderr_signature", "gemini-2.5-pro")
	RecordVoiceTTFR("sse", "success", 380*time.Millisecond)
	RecordVoiceTTFR("json", "success", 1200*time.Millisecond)

	ActiveWorkers.Set(2)
	QueueDepth.Set(5)
	InterruptedTurnsRecovered.Inc()
	DiscordEventsTotal.WithLabelValues("MESSAGE_CREATE").Inc()
	DiscordMessagesProcessedTotal.WithLabelValues("false", "enqueued").Inc()
	SchedulerExecutionsTotal.WithLabelValues("cron", "success").Inc()
	SchedulerExecutionDurationSeconds.WithLabelValues("cron").Observe(1.2)
	MemoryOperationsTotal.WithLabelValues("search", "success").Inc()
	MemorySearchDurationSeconds.Observe(0.015)
	ConfigReloadsTotal.WithLabelValues("SIGHUP", "success").Inc()

	// Register DB stats on a lazily opened pgx handle (no connection is made)
	db, err := sql.Open("pgx", "postgres://127.0.0.1:1/aerial")
	if err == nil {
		defer db.Close()
		RegisterDBStats(db)
	}

	handler := Handler()
	req := httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	expectedMetrics := []string{
		"aerial_brain_turns_total",
		"aerial_brain_turn_duration_seconds",
		"aerial_brain_tokens_total",
		"aerial_brain_active_workers",
		"aerial_brain_queue_depth",
		"aerial_brain_interrupted_turns_recovered_total",
		"aerial_brain_runner_executions_total",
		"aerial_brain_runner_duration_seconds",
		"aerial_brain_runner_errors_total",
		"aerial_brain_classifier_duration_seconds",
		"aerial_brain_classifier_decisions_total",
		"aerial_brain_classifier_confidence_score",
		"aerial_brain_discord_events_total",
		"aerial_brain_discord_messages_processed_total",
		"aerial_brain_discord_typing_sessions_active",
		"aerial_brain_discord_threads_created_total",
		"aerial_brain_discord_deliveries_total",
		"aerial_brain_discord_delivery_duration_seconds",
		"aerial_brain_discord_messages_chunked_total",
		"aerial_brain_scheduler_executions_total",
		"aerial_brain_scheduler_execution_duration_seconds",
		"aerial_brain_memory_operations_total",
		"aerial_brain_memory_search_duration_seconds",
		"aerial_brain_db_query_duration_seconds",
		"aerial_brain_http_requests_total",
		"aerial_brain_http_request_duration_seconds",
		"aerial_brain_http_in_flight_requests",
		"aerial_brain_channel_history_fetches_total",
		"aerial_brain_channel_history_fetch_duration_seconds",
		"aerial_brain_channel_history_messages_count",
		"aerial_brain_config_reloads_total",
		"aerial_brain_webhooks_dispatched_total",
		"aerial_brain_webhook_duration_seconds",
		"aerial_brain_session_rotations_total",
		"aerial_brain_unrotated_session_turns_total",
		"aerial_brain_yield_trap_total",
		"aerial_brain_voice_ttfr_duration_seconds",
		"aerial_brain_build_info",
		`aerial_brain_runner_executions_total{model="gemini-2.5-pro",source="discord",status="success"} `,
		`aerial_brain_runner_executions_total{model="gemini-2.5-flash",source="voice",status="success"} `,
		`aerial_brain_runner_duration_seconds_bucket{model="gemini-2.5-flash",source="voice",status="success",le="0.25"} `,
	}

	for _, m := range expectedMetrics {
		if !strings.Contains(body, m) {
			t.Errorf("expected metrics output to contain %q, but it was missing", m)
		}
	}

	for _, mode := range []string{"sse", "json"} {
		for _, status := range []string{"success", "error"} {
			expectedCount := fmt.Sprintf(`aerial_brain_voice_ttfr_duration_seconds_count{mode="%s",status="%s"}`, mode, status)
			if !strings.Contains(body, expectedCount) {
				t.Errorf("expected metrics output to contain %q, but it was missing", expectedCount)
			}
		}
	}
}

func TestMetrics_DefaultFallbacks(t *testing.T) {
	// Call every recorder with empty strings / negative numbers to exercise fallback defaults.
	// Zero-value token counts intentionally record no series (only fallback label resolution runs);
	// every other call must surface its unknown-label fallback series below.
	RecordTurnCompleted("", "", "", 10*time.Millisecond)
	RecordTokens("", "", 0, 0, 0, 0, 0)
	RecordRunnerExecution("", "", "", 10*time.Millisecond)
	RecordRunnerError("", "")
	RecordClassifierRun("", "", 10*time.Millisecond, -1.0, "")
	RecordDelivery("", 10*time.Millisecond)
	RecordThreadCreated("")
	RecordThreadTitleDuration("", "", 10*time.Millisecond)
	RecordDBQuery("", "", 10*time.Millisecond)
	RecordHTTPRequest("", "", "", 10*time.Millisecond)
	RecordChannelHistoryFetch("", "", 10*time.Millisecond, 0)
	RecordWebhookDispatch("", "", 10*time.Millisecond)
	RecordSessionRotation("", "", "")
	RecordYieldTrap("", "", "")

	handler := Handler()
	req := httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	// Fallback series: empty status/model/source/decision/op/endpoint/hook/phase labels
	// resolve to "unknown" (empty model to "default", empty trigger to "direct",
	// empty method/status to "GET"/"200", empty scope to "thread").
	expectedFallbacks := []string{
		`aerial_brain_turns_total{model="default",status="unknown",trigger_type="direct"}`,
		`aerial_brain_runner_executions_total{model="default",source="unknown",status="unknown"}`,
		`aerial_brain_runner_errors_total{error_type="unknown",model="default"}`,
		`aerial_brain_yield_trap_total{action="resumed",model="default",source="unknown"}`,
		`aerial_brain_classifier_decisions_total{decision="unknown",model="default"}`,
		`aerial_brain_classifier_duration_seconds_count{model="default",status="unknown"}`,
		`aerial_brain_discord_deliveries_total{status="unknown"}`,
		`aerial_brain_discord_threads_created_total{status="unknown"}`,
		`aerial_brain_thread_title_duration_seconds_count{model="default",status="unknown"}`,
		`aerial_brain_db_query_duration_seconds_count{op="unknown",status="unknown"}`,
		`aerial_brain_http_requests_total{endpoint="unknown",method="GET",status="200"}`,
		`aerial_brain_channel_history_fetches_total{source="unknown",status="unknown"}`,
		`aerial_brain_webhooks_dispatched_total{hook="unknown",status="unknown"}`,
		`aerial_brain_session_rotations_total{phase="unknown",reason="unknown",scope="thread"}`,
	}

	for _, m := range expectedFallbacks {
		if !strings.Contains(body, m) {
			t.Errorf("expected metrics output to contain fallback series %q, but it was missing", m)
		}
	}
}

func TestRecordTokens_AutoCalculatesTotalWhenZero(t *testing.T) {
	// Exercise auto-summing of total tokens when individual counts exist but total is 0
	RecordTokens("gemini-test-model", "test-chan", 120, 80, 50, 20, 0)

	handler := Handler()
	req := httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, `aerial_brain_tokens_total{channel="test-chan",model="gemini-test-model",type="total"} 270`) {
		t.Errorf("expected total tokens metric of 270, got body: %s", body)
	}
	if !strings.Contains(body, `aerial_brain_tokens_total{channel="test-chan",model="gemini-test-model",type="input"} 120`) {
		t.Errorf("expected input tokens metric of 120, got body: %s", body)
	}
}

func TestSanitizeChannelLabel(t *testing.T) {
	cases := []struct {
		input    string
		expected string
	}{
		{"", "unknown"},
		{"   ", "unknown"},
		{"#general-chat", "general-chat"},
		{"Lounge", "lounge"},
		{"#Dev-Chat", "dev-chat"},
		{"1534436119888793750", "unknown"},
		{"9999999999", "unknown"},
		{"low_effort:1534436119888793750", "unknown"},
		{"medium_effort:#aerial-dev", "aerial-dev"},
		{"460f77b2-927a-4c58-920a-c1f4f6119c9d", "unknown"},
		{"session-460f77b2-927a-4c58-920a-c1f4f6119c9d", "unknown"},
		{"460f77b2-927a-4c58-920a-c1f4f6119c9z", "460f77b2-927a-4c58-920a-c1f4f6119c9z"},
		{"dispatch:vanadis", "vanadis"},
		{"schedule", "schedule"},
		{"http", "http"},
		{"chan-token-test-1", "chan-token-test-1"},
	}

	for idx, c := range cases {
		if got := SanitizeChannelLabel(c.input); got != c.expected {
			t.Errorf("case %d: SanitizeChannelLabel(%q) = %q, expected %q", idx, c.input, got, c.expected)
		}
	}
}

func TestRecordTurnTimeout(t *testing.T) {
	// Not parallel: rows read before/after deltas on shared global counter series.
	tests := []struct {
		name       string
		reason     string
		wantSeries string
	}{
		{name: "turn cap", reason: TurnTimeoutReasonCap, wantSeries: "turn_cap"},
		{name: "watchdog", reason: TurnTimeoutReasonWatchdog, wantSeries: "watchdog"},
		{name: "empty reason falls back to unknown", reason: "", wantSeries: "unknown"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := testutil.ToFloat64(TurnTimeoutsTotal.WithLabelValues(tc.wantSeries))
			RecordTurnTimeout(tc.reason)
			if got := testutil.ToFloat64(TurnTimeoutsTotal.WithLabelValues(tc.wantSeries)) - before; got != 1 {
				t.Errorf("aerial_brain_turn_timeouts_total{reason=%q} delta = %v, want 1", tc.wantSeries, got)
			}
		})
	}
}

func TestRecordVoiceTTFR(t *testing.T) {
	// Not parallel: rows read before/after deltas on shared global histogram series.
	tests := []struct {
		name       string
		mode       string
		status     string
		duration   time.Duration
		wantMode   string
		wantStatus string
		wantSum    float64
	}{
		{name: "sse success observed in seconds", mode: "sse", status: "success", duration: 250 * time.Millisecond, wantMode: "sse", wantStatus: "success", wantSum: 0.25},
		{name: "json error observed in seconds", mode: "json", status: "error", duration: 1500 * time.Millisecond, wantMode: "json", wantStatus: "error", wantSum: 1.5},
		{name: "empty labels fall back to unknown", mode: "", status: "", duration: 500 * time.Millisecond, wantMode: "unknown", wantStatus: "unknown", wantSum: 0.5},
		{name: "negative duration clamps to zero", mode: "sse", status: "error", duration: -5 * time.Millisecond, wantMode: "sse", wantStatus: "error", wantSum: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			countBefore, sumBefore := voiceTTFRSnapshot(t, tc.wantMode, tc.wantStatus)
			RecordVoiceTTFR(tc.mode, tc.status, tc.duration)
			countAfter, sumAfter := voiceTTFRSnapshot(t, tc.wantMode, tc.wantStatus)

			if got := countAfter - countBefore; got != 1 {
				t.Errorf("sample count delta = %d, want 1", got)
			}
			if got := sumAfter - sumBefore; math.Abs(got-tc.wantSum) > 1e-9 {
				t.Errorf("sample sum delta = %v, want %v", got, tc.wantSum)
			}
		})
	}
}

// voiceTTFRSnapshot returns the sample count and sum of one voice TTFR histogram series.
func voiceTTFRSnapshot(t *testing.T, mode, status string) (uint64, float64) {
	t.Helper()
	obs, err := VoiceTTFRDurationSeconds.GetMetricWithLabelValues(mode, status)
	if err != nil {
		t.Fatalf("voice TTFR series %s/%s: %v", mode, status, err)
	}
	hist, ok := obs.(prometheus.Metric)
	if !ok {
		t.Fatalf("voice TTFR observer is %T, want prometheus.Metric", obs)
	}
	m := &dto.Metric{}
	if err := hist.Write(m); err != nil {
		t.Fatalf("write voice TTFR series %s/%s: %v", mode, status, err)
	}
	return m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum()
}

func TestRecordToolAndSkillExecution(t *testing.T) {
	RecordToolExecution("run_command", "native", "ok", 150*time.Millisecond)
	RecordToolExecution("", "", "", -5*time.Millisecond)
	RecordToolExecution("create_pull_request", "github", "error", 1200*time.Millisecond)

	RecordSkillActivation("self-improvement", "discord")
	RecordSkillActivation("", "")

	handler := Handler()
	req := httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	body := rec.Body.String()
	if !strings.Contains(body, `aerial_brain_tool_calls_total{mcp_server="native",status="ok",tool="run_command"}`) &&
		!strings.Contains(body, `aerial_brain_tool_calls_total{tool="run_command",mcp_server="native",status="ok"}`) {
		t.Errorf("expected tool_calls_total for run_command, got:\n%s", body)
	}
	if !strings.Contains(body, `aerial_brain_tool_calls_total{mcp_server="github",status="error",tool="create_pull_request"}`) &&
		!strings.Contains(body, `aerial_brain_tool_calls_total{tool="create_pull_request",mcp_server="github",status="error"}`) {
		t.Errorf("expected tool_calls_total for create_pull_request, got:\n%s", body)
	}
	if !strings.Contains(body, `aerial_brain_tool_calls_total{mcp_server="native",status="ok",tool="unknown"}`) &&
		!strings.Contains(body, `aerial_brain_tool_calls_total{tool="unknown",mcp_server="native",status="ok"}`) {
		t.Errorf("expected tool_calls_total for unknown fallback, got:\n%s", body)
	}

	if !strings.Contains(body, `aerial_brain_tool_duration_seconds_bucket{mcp_server="native",tool="run_command",le="0.25"}`) &&
		!strings.Contains(body, `aerial_brain_tool_duration_seconds_bucket{tool="run_command",mcp_server="native",le="0.25"}`) {
		t.Errorf("expected tool_duration_seconds_bucket le=0.25, got:\n%s", body)
	}

	if !strings.Contains(body, `aerial_brain_skill_invocations_total{skill="self-improvement",source="discord"}`) {
		t.Errorf("expected skill_invocations_total for self-improvement, got:\n%s", body)
	}
	if !strings.Contains(body, `aerial_brain_skill_invocations_total{skill="unknown",source="unknown"}`) {
		t.Errorf("expected skill_invocations_total for unknown fallback, got:\n%s", body)
	}
}

func TestNormalizeRotationReason(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"daemon marked dirty during in-flight turn", "dirty"},
		{"dirty", "dirty"},
		{"step count threshold exceeded (185 >= 180)", "steps"},
		{"transcript step count threshold exceeded (180 >= 180)", "steps"},
		{"steps", "steps"},
		{"turn count threshold exceeded (10 >= 10)", "turns"},
		{"transcript turn count threshold exceeded (10 >= 10)", "turns"},
		{"turns", "turns"},
		{"transcript file size threshold exceeded (1048576 >= 524288 bytes)", "bytes"},
		{"bytes", "bytes"},
		{"session DB size threshold exceeded (2097152 >= 1048576 bytes)", "db_bytes"},
		{"db_bytes", "db_bytes"},
		{"", "unknown"},
		{"unknown", "unknown"},
		{"   ", "unknown"},
		{"random arbitrary reason", "other"},
	}

	for _, tt := range tests {
		got := NormalizeRotationReason(tt.input)
		if got != tt.expected {
			t.Errorf("NormalizeRotationReason(%q) = %q; want %q", tt.input, got, tt.expected)
		}
	}
}
