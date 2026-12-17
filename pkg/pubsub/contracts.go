package pubsub

import (
	"context"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/strutil"
)

const (
	unknownSubjectToken = "unknown"
	defaultAgent        = "aerial"
)

// Stream names across the cluster.
const (
	StreamAerialEvents      = "AERIAL_EVENTS"
	StreamAerialJobs        = "AERIAL_JOBS"
	StreamAerialCoalesced   = "AERIAL_COALESCED"
	StreamAerialTranscripts = "AERIAL_TRANSCRIPTS"
)

// Subject prefixes and well-known subjects.
const (
	SubjectAerialDispatchPrefix       = "aerial.dispatch."
	SubjectAerialTurnPrefix           = "aerial.turn."
	SubjectAerialPRPrefix             = "aerial.pr."
	SubjectAerialCoalescedPrefix      = "aerial.coalesced."
	SubjectAerialCoalescedCardsPrefix = "aerial.coalesced.cards."
	SubjectAerialTranscriptsPrefix    = "aerial.transcripts."
	SubjectTranscriptsStepsPrefix     = "aerial.transcripts.steps."
	SubjectVoiceStreamPrefix          = "voice.stream."
	SubjectGitSyncRefreshPrefix       = "aerial.gitsync.refresh."
	SubjectProsperaReportJob          = "aerial.jobs.prospera.report"
	SubjectProsperaVoicemailJob       = "aerial.jobs.prospera.voicemail"
	SubjectProsperaSMSJob             = "aerial.jobs.prospera.sms"
	SubjectHaroOneShotJob             = "aerial.jobs.haro.oneshot"
)

// Well-known headers.
const (
	HeaderMsgID = "Nats-Msg-Id"
)

// SpanSubject normalizes dynamic per-session/per-agent subjects to bounded wildcard patterns
// for span names while leaving static subjects unchanged.
func SpanSubject(subject string) string {
	if strings.HasPrefix(subject, SubjectTranscriptsStepsPrefix) {
		return "aerial.transcripts.steps.*"
	}
	if strings.HasPrefix(subject, SubjectVoiceStreamPrefix) {
		return "voice.stream.*"
	}
	if strings.HasPrefix(subject, SubjectGitSyncRefreshPrefix) {
		return "aerial.gitsync.refresh.*"
	}
	if rest, ok := strings.CutPrefix(subject, SubjectAerialCoalescedPrefix); ok {
		if topic, _, cutOk := strings.Cut(rest, "."); cutOk && topic != "" {
			return SubjectAerialCoalescedPrefix + topic + ".*"
		} else if rest != "" {
			return SubjectAerialCoalescedPrefix + "*"
		}
	}
	if rest, ok := strings.CutPrefix(subject, SubjectAerialPRPrefix); ok {
		if action, _, cutOk := strings.Cut(rest, "."); cutOk && action != "" {
			return SubjectAerialPRPrefix + action + ".*"
		}
	}
	return subject
}

// Bus defines the core event bus and work-queue contract across Aerial.
type Bus interface {
	Publish(ctx context.Context, subject string, msgID string, data any) error
	Subscribe(ctx context.Context, subject string, durable string, handler Handler) (Subscription, error)
	ConsumeQueue(ctx context.Context, subject string, queue string, handler Handler) (Subscription, error)
	EnsureCoreStreams(ctx context.Context) error
	Close() error
}

// HeaderPublisher is an optional interface implemented by buses supporting custom header forwarding.
type HeaderPublisher interface {
	PublishWithHeader(ctx context.Context, subject string, msgID string, data any, header nats.Header) error
}

// SubscribeOptions configures optional durable consumer settings for SubscribeWithOptions.
// Zero values leave JetStream defaults unchanged.
type SubscribeOptions struct {
	// MaxAckPending caps the number of unacknowledged messages allowed in-flight
	// globally across all replicas sharing the durable consumer.
	// 0 means JetStream default; >0 enforces an explicit cap.
	MaxAckPending int
}

// OptionSubscriber is an optional interface implemented by buses supporting per-subscription consumer options.
type OptionSubscriber interface {
	SubscribeWithOptions(ctx context.Context, subject string, durable string, handler Handler, opts SubscribeOptions) (Subscription, error)
}

// ConsumerStatsProvider is an optional interface implemented by buses that support querying consumer queue depth.
type ConsumerStatsProvider interface {
	ConsumerStats(ctx context.Context, stream, consumer string) (pending int64, inFlight int64, err error)
}

// Subscription represents an active subscription that can be terminated.
type Subscription interface {
	Unsubscribe() error
}

// Message wraps a delivered event or job message.
type Message interface {
	Data() []byte
	Subject() string
	Header() nats.Header
	NumDelivered() uint64
	Ack() error
	NakWithDelay(delay time.Duration) error
	Term() error
	InProgress() error
}

// Handler is invoked when a message is received on a subscription or queue.
type Handler func(ctx context.Context, msg Message) error

// EnsureCoreStreams ensures the four core streams exist with their specified topologies.
func EnsureCoreStreams(ctx context.Context, bus Bus) error {
	if bus == nil {
		return oops.In(errDomain).New("pubsub: bus is nil")
	}
	return bus.EnsureCoreStreams(ctx)
}

// DispatchOutcomeEvent represents an execution completion event emitted on aerial.dispatch.<status>.
type DispatchOutcomeEvent struct {
	DispatchID     string    `json:"dispatch_id"`
	Source         string    `json:"source"`
	SessionID      string    `json:"session_id,omitempty"`
	TargetID       string    `json:"target_id,omitempty"`
	VanadisChunkID string    `json:"vanadis_chunk_id,omitempty"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	StartedAt      time.Time `json:"started_at"`
	CompletedAt    time.Time `json:"completed_at"`
	DurationMs     int64     `json:"duration_ms"`
}

// ExternalEvent represents an external incoming trigger emitted on aerial.events.<source>.<event_type>.
type ExternalEvent struct {
	EventID       string    `json:"event_id,omitempty"`
	Source        string    `json:"source"`
	EventType     string    `json:"event_type"`
	Targets       []string  `json:"targets"`
	Title         string    `json:"title,omitempty"`
	ContextHeader string    `json:"context_header,omitempty"`
	OccurredAt    time.Time `json:"occurred_at"`
}

// TranscriptsIndexedEvent represents transcript step-batch indexing completion
// on aerial.turn.transcripts_indexed. The indexer publishes one event per ingested
// batch; a duplicate Final batch re-publish is expected and safe.
type TranscriptsIndexedEvent struct {
	Agent        string    `json:"agent,omitempty"`
	Stack        string    `json:"stack"`
	SessionID    string    `json:"session_id"`
	ThreadID     string    `json:"thread_id,omitempty"`
	FileMtime    time.Time `json:"file_mtime"`
	FirstStep    int       `json:"first_step"`
	LastStep     int       `json:"last_step"`
	StepsIndexed int       `json:"steps_indexed"`
	Final        bool      `json:"final"`
	IndexedAt    time.Time `json:"indexed_at"`
}

// EffectiveAgent returns the active agent identifier, falling back to Stack or "aerial".
func (e TranscriptsIndexedEvent) EffectiveAgent() string {
	return strutil.FirstNonEmpty(e.Agent, e.Stack, defaultAgent)
}

// HaroOneShotJobArgs contains arguments for durable one-shot scheduled execution jobs.
type HaroOneShotJobArgs struct {
	ID       string    `json:"id,omitempty"`
	ThreadID string    `json:"thread_id"`
	Prompt   string    `json:"prompt"`
	Effort   string    `json:"effort,omitempty"`
	RunAt    time.Time `json:"run_at"`
}

func isCoreSubject(subject string) bool {
	trimmed := strings.TrimSpace(subject)
	return strings.HasPrefix(trimmed, SubjectVoiceStreamPrefix) || strings.HasPrefix(trimmed, SubjectGitSyncRefreshPrefix)
}

// SanitizeSubjectToken makes an untrusted value safe as one NATS subject
// token: it trims surrounding space and maps every rune outside
// [A-Za-z0-9_-] to '_'. A result that is empty or only underscores becomes
// "unknown".
func SanitizeSubjectToken(token string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, strings.TrimSpace(token))
	if strings.Trim(clean, "_") == "" {
		return "unknown"
	}
	return clean
}

func cleanSubjectToken(token string) string {
	t := strings.TrimSpace(token)
	if t == "" {
		return unknownSubjectToken
	}
	for _, old := range []string{"*", ">", " "} {
		t = strings.ReplaceAll(t, old, "-")
	}
	for strings.Contains(t, "--") {
		t = strings.ReplaceAll(t, "--", "-")
	}
	if t = strings.Trim(t, ".-"); t == "" {
		return unknownSubjectToken
	}
	return t
}

// SanitizeToken normalizes an untrusted value into a hyphen-delimited NATS subject token.
// Empty or symbol-only inputs become "unknown".
func SanitizeToken(token string) string {
	t := strings.ReplaceAll(cleanSubjectToken(token), ".", "-")
	var b strings.Builder
	b.Grow(len(t))
	for i := range len(t) {
		if c := t[i]; (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	res := b.String()
	for strings.Contains(res, "--") {
		res = strings.ReplaceAll(res, "--", "-")
	}
	if res = strings.Trim(res, "-_"); res == "" {
		return unknownSubjectToken
	}
	return res
}

// SubjectTranscriptsStepsForAgent returns the step-batch subject for a specific agent and session.
func SubjectTranscriptsStepsForAgent(agent, sessionID string) string {
	cleanAgent := SanitizeToken(agent)
	if cleanAgent == unknownSubjectToken {
		cleanAgent = defaultAgent
	}
	return SubjectTranscriptsStepsPrefix + cleanAgent + "." + SanitizeToken(sessionID)
}

// ParseTranscriptsStepsSubject extracts the agent and session ID from an aerial transcripts steps subject.
// It handles only the 5-token "aerial.transcripts.steps.<agent>.<session_id>" form produced by
// SubjectTranscriptsStepsForAgent; anything else returns ok=false.
func ParseTranscriptsStepsSubject(subject string) (agent, sessionID string, ok bool) {
	tokens := strings.Split(subject, ".")
	if len(tokens) != 5 || tokens[0] != "aerial" || tokens[1] != "transcripts" || tokens[2] != "steps" {
		return "", "", false
	}
	if tokens[3] == "" || tokens[4] == "" {
		return "", "", false
	}
	return tokens[3], tokens[4], true
}

// NakBackoff returns the redelivery delay for a message that failed on its
// numDelivered-th delivery: 1s for the first delivery, then doubling
// (1s<<(numDelivered-1)), clamped to maxDelay.
func NakBackoff(numDelivered uint64, maxDelay time.Duration) time.Duration {
	delay := time.Second
	if numDelivered > 1 {
		delay = time.Second << min(numDelivered-1, 30)
	}
	return min(delay, maxDelay)
}
