package metrics

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

func TestCollectJetStreamQueueMetrics(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name           string
		nilQuerier     bool
		bots           []string
		defaultAgent   string
		stats          pubsubtest.ConsumerStats
		wantErr        bool
		wantSubstr     string
		wantDepth      map[[2]string]float64
		wantAgentDepth map[[3]string]float64
	}{
		{
			name:         "nil querier zeroes known queues without error",
			nilQuerier:   true,
			defaultAgent: "alpha",
			wantDepth: map[[2]string]float64{
				{"discord_ingress", "pending"}:       0,
				{"discord_interaction", "in_flight"}: 0,
			},
		},
		{
			name:         "querier error returns wrapped error",
			stats:        pubsubtest.ConsumerStats{Err: errors.New("nats down")},
			defaultAgent: "alpha",
			wantErr:      true,
			wantSubstr:   "consumer stats",
		},
		{
			name:         "aggregates pending and in_flight across static and default-agent consumers",
			defaultAgent: "alpha",
			stats: pubsubtest.ConsumerStats{
				Pending:  map[string]int64{"synapse-github": 3, "synapse-deploy": 4, "synapse-discord-ingress-alpha": 5, "synapse-discord-interaction-alpha": 2},
				Inflight: map[string]int64{"synapse-github": 1, "synapse-deploy": 2, "synapse-discord-ingress-alpha": 3, "synapse-discord-interaction-alpha": 1},
			},
			wantDepth: map[[2]string]float64{
				{"default", "pending"}:               7,
				{"default", "in_flight"}:             3,
				{"discord_ingress", "pending"}:       5,
				{"discord_interaction", "in_flight"}: 1,
			},
		},
		{
			name:         "sums per-agent durables into existing discord series",
			bots:         []string{"beta", "alpha"},
			defaultAgent: "alpha",
			stats: pubsubtest.ConsumerStats{
				Pending:  map[string]int64{"synapse-discord-ingress-alpha": 2, "synapse-discord-ingress-beta": 7, "synapse-discord-interaction-alpha": 0, "synapse-discord-interaction-beta": 3},
				Inflight: map[string]int64{"synapse-discord-ingress-alpha": 1, "synapse-discord-ingress-beta": 1, "synapse-discord-interaction-alpha": 0, "synapse-discord-interaction-beta": 2},
			},
			wantDepth: map[[2]string]float64{
				{"discord_ingress", "pending"}:       9,
				{"discord_ingress", "in_flight"}:     2,
				{"discord_interaction", "pending"}:   3,
				{"discord_interaction", "in_flight"}: 2,
			},
			wantAgentDepth: map[[3]string]float64{
				{"discord_ingress", "alpha", "pending"}:       2,
				{"discord_ingress", "beta", "pending"}:        7,
				{"discord_ingress", "beta", "in_flight"}:      1,
				{"discord_interaction", "beta", "pending"}:    3,
				{"discord_interaction", "alpha", "in_flight"}: 0,
			},
		},
		{
			name:         "default owner outside bots and sanitized agent get their own durables",
			bots:         []string{" Ops.Bot "},
			defaultAgent: "gamma",
			stats: pubsubtest.ConsumerStats{
				Pending:  map[string]int64{"synapse-discord-ingress-ops_bot": 4, "synapse-discord-ingress-gamma": 6},
				Inflight: map[string]int64{"synapse-discord-ingress-ops_bot": 0, "synapse-discord-ingress-gamma": 2},
			},
			wantDepth: map[[2]string]float64{
				{"discord_ingress", "pending"}:   10,
				{"discord_ingress", "in_flight"}: 2,
			},
			wantAgentDepth: map[[3]string]float64{
				{"discord_ingress", "ops_bot", "pending"}: 4,
				{"discord_ingress", "gamma", "in_flight"}: 2,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var q ConsumerStatsQuerier
			if !tc.nilQuerier {
				q = tc.stats
			}
			err := CollectJetStreamQueueMetrics(ctx, q, NewDiscordRouting(tc.bots, tc.defaultAgent))
			require.Equal(t, tc.wantErr, (err != nil), "CollectJetStreamQueueMetrics()")
			if tc.wantSubstr != "" {
				assert.ErrorContains(t, err, tc.wantSubstr)
			}
			for labels, want := range tc.wantDepth {
				assert.Equal(t, want, testutil.ToFloat64(QueueDepth.WithLabelValues(labels[0], labels[1])), "QueueDepth%v", labels)
			}
			for labels, want := range tc.wantAgentDepth {
				assert.Equal(t, want, testutil.ToFloat64(DiscordAgentQueueDepth.WithLabelValues(labels[0], labels[1], labels[2])), "DiscordAgentQueueDepth%v", labels)
			}
		})
	}
}

func TestRecordJobHelpers(t *testing.T) {
	RecordJobEnqueued("", "", "")
	RecordJobEnqueued("default", "test_kind", "success")
	assert.GreaterOrEqual(t, testutil.ToFloat64(JobsEnqueuedTotal.WithLabelValues("default", "unknown", "unknown")), 1.0, "JobsEnqueuedTotal default/unknown/unknown")

	RecordJobRetry("", "", "")
	RecordJobRetry("default", "test_kind", "error")
	assert.GreaterOrEqual(t, testutil.ToFloat64(JobRetriesTotal.WithLabelValues("default", "unknown", "unknown")), 1.0, "JobRetriesTotal default/unknown/unknown")

	RecordJobDropped("", "", "")
	RecordJobDropped("default", "test_kind", "cancelled")
	assert.GreaterOrEqual(t, testutil.ToFloat64(JobsDroppedTotal.WithLabelValues("default", "unknown", "unknown")), 1.0, "JobsDroppedTotal default/unknown/unknown")

	SetDiscordGatewayLatency(0.42)
	assert.Equal(t, 0.42, testutil.ToFloat64(DiscordGatewayLatencySeconds), "DiscordGatewayLatencySeconds")
}

func TestNormalizeJobArgs(t *testing.T) {
	t.Parallel()

	gh := model.GitHubWebhookArgs{Event: "push"}
	deploy := model.DeployWebhookArgs{IdempotencyKey: "k1"}
	ingress := model.DiscordIngressArgs{MessageID: "m1"}
	interaction := model.DiscordInteractionArgs{InteractionID: "i1"}

	tests := []struct {
		name string
		in   any
		want any
	}{
		{name: "nil github ptr", in: (*model.GitHubWebhookArgs)(nil), want: (*model.GitHubWebhookArgs)(nil)},
		{name: "github ptr", in: &gh, want: gh},
		{name: "nil deploy ptr", in: (*model.DeployWebhookArgs)(nil), want: (*model.DeployWebhookArgs)(nil)},
		{name: "deploy ptr", in: &deploy, want: deploy},
		{name: "nil ingress ptr", in: (*model.DiscordIngressArgs)(nil), want: (*model.DiscordIngressArgs)(nil)},
		{name: "ingress ptr", in: &ingress, want: ingress},
		{name: "nil interaction ptr", in: (*model.DiscordInteractionArgs)(nil), want: (*model.DiscordInteractionArgs)(nil)},
		{name: "interaction ptr", in: &interaction, want: interaction},
		{name: "plain string", in: "unsupported", want: "unsupported"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NormalizeJobArgs(tc.in)
			assert.Equal(t, tc.want, got, "NormalizeJobArgs(%v)", tc.in)
		})
	}
}

func TestResolveJobQueueAndKind(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		in        any
		wantQueue string
		wantKind  string
	}{
		{name: "github args", in: model.GitHubWebhookArgs{}, wantQueue: QueueDefault, wantKind: "github_webhook"},
		{name: "deploy args", in: model.DeployWebhookArgs{}, wantQueue: QueueDefault, wantKind: "deploy_webhook"},
		{name: "ingress args", in: model.DiscordIngressArgs{}, wantQueue: QueueDiscordIngress, wantKind: "discord_ingress"},
		{name: "interaction args", in: model.DiscordInteractionArgs{}, wantQueue: QueueDiscordInteraction, wantKind: "discord_interaction"},
		{name: "unknown", in: "string", wantQueue: QueueDefault, wantKind: "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, k := ResolveJobQueueAndKind(tc.in)
			assert.Equal(t, tc.wantQueue, q, "ResolveJobQueueAndKind() queue")
			assert.Equal(t, tc.wantKind, k, "ResolveJobQueueAndKind() kind")
		})
	}
}

func TestResolveJetStreamJobCoords(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		in           any
		bots         []string
		defaultAgent string
		wantSubject  string
		wantMsgID    string
	}{
		{
			name:         "github args",
			in:           model.GitHubWebhookArgs{Delivery: "d123"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.github",
			wantMsgID:    "github:d123",
		},
		{
			name:         "deploy args",
			in:           model.DeployWebhookArgs{IdempotencyKey: "dep123"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.deploy",
			wantMsgID:    "deploy:dep123",
		},
		{
			name:         "ingress args without agent route to default owner",
			in:           model.DiscordIngressArgs{MessageID: "msg123"},
			bots:         []string{"alpha", "beta"},
			defaultAgent: "beta",
			wantSubject:  "aerial.jobs.synapse.discord_ingress.beta",
			wantMsgID:    "discord:msg:msg123",
		},
		{
			name:         "ingress args with agent",
			in:           model.DiscordIngressArgs{MessageID: "msg123", Agent: "alpha"},
			bots:         []string{"alpha", "beta"},
			defaultAgent: "beta",
			wantSubject:  "aerial.jobs.synapse.discord_ingress.alpha",
			wantMsgID:    "discord:msg:alpha:msg123",
		},
		{
			name:         "ingress args with padded mixed-case agent keep raw dedup id",
			in:           model.DiscordIngressArgs{MessageID: "msg123", Agent: " Alpha "},
			bots:         []string{"alpha"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.discord_ingress.alpha",
			wantMsgID:    "discord:msg:Alpha:msg123",
		},
		{
			name:         "ingress args with unconfigured agent route to default owner",
			in:           model.DiscordIngressArgs{MessageID: "msg123", Agent: "delta"},
			bots:         []string{"alpha", "beta"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.discord_ingress.alpha",
			wantMsgID:    "discord:msg:delta:msg123",
		},
		{
			name:         "ingress args with agent needing sanitization",
			in:           model.DiscordIngressArgs{MessageID: "msg123", Agent: "ops.bot>*"},
			bots:         []string{"ops.bot>*"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.discord_ingress.ops_bot__",
			wantMsgID:    "discord:msg:ops.bot>*:msg123",
		},
		{
			name:         "interaction args without agent route to default owner",
			in:           model.DiscordInteractionArgs{InteractionID: "int123"},
			bots:         []string{"alpha", "beta"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.discord_interaction.alpha",
			wantMsgID:    "discord:ix:int123",
		},
		{
			name:         "interaction args with agent",
			in:           model.DiscordInteractionArgs{InteractionID: "int123", Agent: "beta"},
			bots:         []string{"alpha", "beta"},
			defaultAgent: "alpha",
			wantSubject:  "aerial.jobs.synapse.discord_interaction.beta",
			wantMsgID:    "discord:ix:beta:int123",
		},
		{
			name:         "interaction pointer args with no bots use default owner",
			in:           &model.DiscordInteractionArgs{InteractionID: "int456", Agent: "beta"},
			defaultAgent: "beta",
			wantSubject:  "aerial.jobs.synapse.discord_interaction.beta",
			wantMsgID:    "discord:ix:beta:int456",
		},
		{
			name:        "blank default owner falls back to unknown token",
			in:          model.DiscordIngressArgs{MessageID: "msg789"},
			wantSubject: "aerial.jobs.synapse.discord_ingress.unknown",
			wantMsgID:   "discord:msg:msg789",
		},
		{
			name:         "unknown",
			in:           12345,
			defaultAgent: "alpha",
			wantSubject:  "",
			wantMsgID:    "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			subj, msgID := ResolveJetStreamJobCoords(tc.in, NewDiscordRouting(tc.bots, tc.defaultAgent))
			assert.Equal(t, tc.wantSubject, subj, "ResolveJetStreamJobCoords() subject")
			assert.Equal(t, tc.wantMsgID, msgID, "ResolveJetStreamJobCoords() msgID")
		})
	}
}

func TestDiscordAgentNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		agent              string
		wantSanitized      string
		wantIngressSubject string
		wantIxSubject      string
		wantIngressDurable string
		wantIxDurable      string
	}{
		{
			name:               "plain lowercase agent",
			agent:              "alpha",
			wantSanitized:      "alpha",
			wantIngressSubject: "aerial.jobs.synapse.discord_ingress.alpha",
			wantIxSubject:      "aerial.jobs.synapse.discord_interaction.alpha",
			wantIngressDurable: "synapse-discord-ingress-alpha",
			wantIxDurable:      "synapse-discord-interaction-alpha",
		},
		{
			name:               "trimmed and lowercased",
			agent:              "  Beta-2_x ",
			wantSanitized:      "beta-2_x",
			wantIngressSubject: "aerial.jobs.synapse.discord_ingress.beta-2_x",
			wantIxSubject:      "aerial.jobs.synapse.discord_interaction.beta-2_x",
			wantIngressDurable: "synapse-discord-ingress-beta-2_x",
			wantIxDurable:      "synapse-discord-interaction-beta-2_x",
		},
		{
			name:               "subject metacharacters and whitespace replaced",
			agent:              "a.b*c>d e/f",
			wantSanitized:      "a_b_c_d_e_f",
			wantIngressSubject: "aerial.jobs.synapse.discord_ingress.a_b_c_d_e_f",
			wantIxSubject:      "aerial.jobs.synapse.discord_interaction.a_b_c_d_e_f",
			wantIngressDurable: "synapse-discord-ingress-a_b_c_d_e_f",
			wantIxDurable:      "synapse-discord-interaction-a_b_c_d_e_f",
		},
		{
			name:               "blank agent uses unknown token",
			agent:              "   ",
			wantSanitized:      "",
			wantIngressSubject: "aerial.jobs.synapse.discord_ingress.unknown",
			wantIxSubject:      "aerial.jobs.synapse.discord_interaction.unknown",
			wantIngressDurable: "synapse-discord-ingress-unknown",
			wantIxDurable:      "synapse-discord-interaction-unknown",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := []string{
				SanitizeDiscordAgent(tc.agent),
				DiscordIngressSubject(tc.agent),
				DiscordInteractionSubject(tc.agent),
				DiscordIngressDurable(tc.agent),
				DiscordInteractionDurable(tc.agent),
			}
			want := []string{tc.wantSanitized, tc.wantIngressSubject, tc.wantIxSubject, tc.wantIngressDurable, tc.wantIxDurable}
			assert.Equal(t, want, got, "names(%q)", tc.agent)
		})
	}
}

func TestNewDiscordRouting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		bots         []string
		defaultAgent string
		resolve      string
		wantAgents   []string
		wantResolved string
	}{
		{
			name:         "sorted dedup with default owner included",
			bots:         []string{"gamma", "Alpha", "alpha", "  "},
			defaultAgent: "beta",
			resolve:      "GAMMA",
			wantAgents:   []string{"alpha", "beta", "gamma"},
			wantResolved: "gamma",
		},
		{
			name:         "no bots routes to default owner",
			defaultAgent: "alpha",
			resolve:      "",
			wantAgents:   []string{"alpha"},
			wantResolved: "alpha",
		},
		{
			name:         "unconfigured agent resolves to default owner",
			bots:         []string{"alpha", "beta"},
			defaultAgent: "beta",
			resolve:      "delta",
			wantAgents:   []string{"alpha", "beta"},
			wantResolved: "beta",
		},
		{
			name:         "sanitized agent resolves to its own token",
			bots:         []string{"ops.bot"},
			defaultAgent: "alpha",
			resolve:      "Ops.Bot",
			wantAgents:   []string{"alpha", "ops_bot"},
			wantResolved: "ops_bot",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := NewDiscordRouting(tc.bots, tc.defaultAgent)
			assert.Equal(t, tc.wantAgents, r.Agents(), "Agents()")
			assert.Equal(t, tc.wantResolved, r.Resolve(tc.resolve), "Resolve(%q)", tc.resolve)
		})
	}
}

func TestSetGitHubCredentialConfigured(t *testing.T) {
	tests := []struct {
		name       string
		credential string
		wantApp    float64
		wantPAT    float64
	}{
		{name: "app", credential: "app", wantApp: 1, wantPAT: 0},
		{name: "pat", credential: "pat", wantApp: 0, wantPAT: 1},
		{name: "upper PAT", credential: " PAT ", wantApp: 0, wantPAT: 1},
		{name: "unset is app", credential: "", wantApp: 1, wantPAT: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			SetGitHubCredentialConfigured(tc.credential)
			assert.Equal(t, tc.wantApp, testutil.ToFloat64(GitHubCredentialConfigured.WithLabelValues("app")), "app")
			assert.Equal(t, tc.wantPAT, testutil.ToFloat64(GitHubCredentialConfigured.WithLabelValues("pat")), "pat")
		})
	}
}

func TestGitHubAuthMetrics(t *testing.T) {
	tests := []struct {
		name          string
		source        string
		remaining     float64
		mintResult    string
		wantRequests  float64
		wantRemaining float64
		wantMints     float64
	}{
		{name: "metrics-test-app", source: "metrics-test-app", remaining: 4999, mintResult: "metrics-test-ok", wantRequests: 1, wantRemaining: 4999, wantMints: 1},
		{name: "metrics-test-pat", source: "metrics-test-pat", remaining: 12, mintResult: "metrics-test-error", wantRequests: 1, wantRemaining: 12, wantMints: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := GitHubAuthMetrics{}
			m.IncRequest(tc.source)
			m.SetRateLimitRemaining(tc.source, tc.remaining)
			m.IncTokenMint(tc.mintResult)
			assert.Equal(t, tc.wantRequests, testutil.ToFloat64(GitHubRequestsBySource.WithLabelValues(tc.source)), "requests")
			assert.Equal(t, tc.wantRemaining, testutil.ToFloat64(GitHubRateLimitRemaining.WithLabelValues(tc.source)), "remaining")
			assert.Equal(t, tc.wantMints, testutil.ToFloat64(GitHubTokenMints.WithLabelValues(tc.mintResult)), "mints")
		})
	}
}

func TestRecordRestateSend(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		handler     string
		status      string
		wantHandler string
		wantStatus  string
	}{
		{name: "labels are recorded", handler: "HandleOpened", status: "sent", wantHandler: "HandleOpened", wantStatus: "sent"},
		{name: "terminal outcome is recorded", handler: "Register", status: "terminal", wantHandler: "Register", wantStatus: "terminal"},
		{name: "blank labels fall back to unknown", handler: "", status: "", wantHandler: "unknown", wantStatus: "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			counter := RestateSendsTotal.WithLabelValues(tc.wantHandler, tc.wantStatus)
			before := testutil.ToFloat64(counter)
			RecordRestateSend(tc.handler, tc.status)
			got, want := testutil.ToFloat64(counter), before+1
			assert.Equal(t, want, got, "restate sends")
		})
	}
}

func TestBucketGitHubIngressEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		event string
		want  string
	}{
		{name: "ping is kept", event: "ping", want: "ping"},
		{name: "pull_request is kept", event: "pull_request", want: "pull_request"},
		{name: "pull_request_review is kept", event: "pull_request_review", want: "pull_request_review"},
		{name: "check_run is kept", event: "check_run", want: "check_run"},
		{name: "workflow_run is kept", event: "workflow_run", want: "workflow_run"},
		{name: "push is kept", event: "push", want: "push"},
		{name: "blank buckets to unknown", event: "", want: "unknown"},
		{name: "unhandled event buckets to unknown", event: "issues", want: "unknown"},
		{name: "attacker-controlled value buckets to unknown", event: "pull_request\x00evil-label-injection", want: "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, BucketGitHubIngressEvent(tc.event), "BucketGitHubIngressEvent(%q)", tc.event)
		})
	}
}

func TestRecordGitHubIngress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		event       string
		outcome     string
		wantEvent   string
		wantOutcome string
	}{
		{name: "accepted is recorded", event: "pull_request", outcome: GitHubIngressAccepted, wantEvent: "pull_request", wantOutcome: "accepted"},
		{name: "signature rejection is recorded", event: "push", outcome: GitHubIngressSignatureRejected, wantEvent: "push", wantOutcome: "signature_rejected"},
		{name: "missing header is recorded", event: "", outcome: GitHubIngressMissingEventHeader, wantEvent: "unknown", wantOutcome: "missing_event_header"},
		{name: "body read failure is recorded", event: "ping", outcome: GitHubIngressBodyReadFailed, wantEvent: "ping", wantOutcome: "body_read_failed"},
		{name: "bus unavailable is recorded", event: "check_run", outcome: GitHubIngressBusUnavailable, wantEvent: "check_run", wantOutcome: "bus_unavailable"},
		{name: "publish failure is recorded", event: "workflow_run", outcome: GitHubIngressPublishFailed, wantEvent: "workflow_run", wantOutcome: "publish_failed"},
		{name: "unhandled event buckets to unknown", event: "issues", outcome: GitHubIngressAccepted, wantEvent: "unknown", wantOutcome: "accepted"},
		{name: "blank outcome falls back to unknown", event: "ping", outcome: "", wantEvent: "ping", wantOutcome: "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			counter := GitHubIngressTotal.WithLabelValues(tc.wantEvent, tc.wantOutcome)
			before := testutil.ToFloat64(counter)
			RecordGitHubIngress(tc.event, tc.outcome)
			got, want := testutil.ToFloat64(counter), before+1
			assert.Equal(t, want, got, "github ingress")
		})
	}
}

func TestRoboRevOverridesTotal(t *testing.T) {
	t.Parallel()

	const repo = "azylman/metrics-test-repo"
	RoboRevOverridesTotal.WithLabelValues(repo).Inc()

	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err, "DefaultGatherer.Gather()")
	var found bool
	for _, mf := range families {
		if mf.GetName() != "aerial_roborev_overrides_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, lp := range m.GetLabel() {
				if lp.GetName() == "repo" && lp.GetValue() == repo {
					found = true
				}
			}
		}
	}
	assert.True(t, found, "aerial_roborev_overrides_total{repo=%q} must be registered on DefaultGatherer", repo)
}
