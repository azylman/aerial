package runner

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func (s *BufferingTurnSink) AccumulatedText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.builder.String()
}

func TestThrowawayTurnSink(t *testing.T) {
	s := NewThrowawayTurnSink()
	s.OnTurnStarted()
	s.OnThinking()
	s.OnToolCall(ToolCall{Name: "bash", Command: "ls"})
	s.OnToolCompleted(ToolCall{Name: "bash"}, "native", time.Millisecond, "ok")
	s.OnSkillActivated("sk", "src")
	s.OnTextDelta("txt")
	s.OnResult(&TurnResult{Response: "res"})
	s.OnResult(&TurnResult{Response: "dup"})
	s.OnError(errors.New("ign"))
	if res, err := s.ResultContext(context.Background()); err != nil || res != "res" {
		t.Fatalf("Result = (%q, %v)", res, err)
	}

	sNil := NewThrowawayTurnSink()
	sNil.OnResult(nil)
	if res, err := sNil.ResultContext(context.Background()); err != nil || res != "" {
		t.Fatalf("nil TurnResult = (%q, %v)", res, err)
	}

	sErr, expErr := NewThrowawayTurnSink(), errors.New("boom")
	sErr.OnError(expErr)
	sErr.OnError(errors.New("dup"))
	sErr.OnResult(&TurnResult{Response: "ign"})
	if _, err := sErr.ResultContext(context.Background()); !errors.Is(err, expErr) {
		t.Fatalf("expected error %v, got %v", expErr, err)
	}

	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewThrowawayTurnSink().ResultContext(ctxCancel); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Canceled, got %v", err)
	}
	ctxTimeout, cancelT := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancelT()
	if _, err := NewThrowawayTurnSink().ResultContext(ctxTimeout); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}

	// Exercise ctxErr checks when both ctx.Done() and resCh/errCh are concurrently available
	for range 50 {
		resCh := make(chan string, 1)
		resCh <- "ready"
		if _, err := selectContext(ctxCancel, resCh, nil, ""); err == nil {
			t.Fatal("expected error on canceled context")
		}

		errCh := make(chan error, 1)
		errCh <- errors.New("ready")
		if _, err := selectContext(ctxCancel, nil, errCh, ""); err == nil {
			t.Fatal("expected error on canceled context")
		}
	}
}

func TestIsSubstantiveResponse(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"", false},
		{"   \t\n  ", false},
		{"[Tool Call Requested]: ha_call_service", false},
		{"   [Tool Call Requested]: bash   ", false},
		{"<turn>unclosed content", false},
		{"<turn>content</turn>", true},
		{"Hello, I am Aerial.", true},
		{"```go\nfmt.Println(1)\n```", true},
		{"Turn is aborted because model did not make any tool calls or return any response text", false},
		{"prefix Turn is aborted because model did not make any tool calls or return any response text suffix", false},
	} {
		if got := IsSubstantiveResponse(tc.in); got != tc.want {
			t.Errorf("IsSubstantiveResponse(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestBufferingTurnSink_LifecycleAndHooks(t *testing.T) {
	var started, thinking bool
	var toolName, cmdName, completedTool, mcp, status, skill, source string
	var dur time.Duration
	var completedRes *TurnResult

	sink := NewBufferingTurnSink(BufferingTurnSinkConfig{
		OnTurnStarted:    func() { started = true },
		OnThinking:       func() { thinking = true },
		OnToolCall:       func(tn, cn string) { toolName, cmdName = tn, cn },
		OnToolCompleted:  func(tn, ms string, d time.Duration, st string) { completedTool, mcp, dur, status = tn, ms, d, st },
		OnSkillActivated: func(sk, src string) { skill, source = sk, src },
		OnComplete:       func(res *TurnResult) { completedRes = res },
	})
	sink.OnTurnStarted()
	sink.OnThinking()
	sink.OnToolCall(ToolCall{Name: "bash", Command: "echo test"})
	sink.OnToolCompleted(ToolCall{Name: "bash"}, "native", 50*time.Millisecond, "ok")
	sink.OnSkillActivated("self-improvement", "discord")
	sink.OnTextDelta("Hello ")
	sink.OnTextDelta("world!")
	if !started || !thinking || toolName != "bash" || cmdName != "echo test" || completedTool != "bash" || mcp != "native" || dur != 50*time.Millisecond || status != "ok" || skill != "self-improvement" || source != "discord" {
		t.Fatalf("hook callbacks missing or mismatched")
	}
	if sink.AccumulatedText() != "Hello world!" {
		t.Errorf("accumulated = %q", sink.AccumulatedText())
	}
	sink.MarkEmitted()
	if !sink.EmittedAny() {
		t.Errorf("MarkEmitted failed")
	}
	sink.OnResult(&TurnResult{Response: "Explicit response"})
	res, err := sink.Wait(context.Background())
	if err != nil || res.Response != "Hello world!" || completedRes == nil || completedRes.Response != "Hello world!" {
		t.Fatalf("Wait or OnComplete mismatch: (%v, %v)", res, err)
	}
	nilSink := NewBufferingTurnSink(BufferingTurnSinkConfig{})
	nilSink.OnToolCompleted(ToolCall{Name: "bash"}, "native", 10*time.Millisecond, "ok")
	nilSink.OnSkillActivated("self-improvement", "discord")
}

func TestBufferingTurnSink_OnResultPrecedence(t *testing.T) {
	for _, tc := range []struct {
		deltas   []string
		incoming *TurnResult
		wantResp string
	}{
		{[]string{"Clean terminal output."}, &TurnResult{Response: "Concatenated multi-step noise"}, "Clean terminal output."},
		{nil, &TurnResult{Response: "Non-streaming fallback response"}, "Non-streaming fallback response"},
		{[]string{"   \n\t  "}, &TurnResult{Response: "Fallback for whitespace buffer"}, "Fallback for whitespace buffer"},
		{[]string{"Delta text"}, nil, "Delta text"},
		{nil, &TurnResult{Response: ""}, ""},
		{[]string{"Streamed delta message."}, &TurnResult{Response: ""}, "Streamed delta message."},
		{[]string{"Streamed delta for nil result."}, nil, "Streamed delta for nil result."},
	} {
		sink := NewBufferingTurnSink(BufferingTurnSinkConfig{})
		for _, d := range tc.deltas {
			sink.OnTextDelta(d)
		}
		sink.OnResult(tc.incoming)
		res, err := sink.Wait(context.Background())
		if err != nil || res == nil || res.Response != tc.wantResp {
			t.Errorf("OnResultPrecedence = (%v, %v), want %q", res, err, tc.wantResp)
		}
	}
}

// purgeEvent is one sink callback in a scripted purge scenario: a text delta, a tool call, a
// tool completion (name + status) or a step start.
type purgeEvent struct {
	kind, text, status string
	step               int
}

func purgeDelta(text string) purgeEvent { return purgeEvent{kind: "delta", text: text} }
func purgeToolCall() purgeEvent         { return purgeEvent{kind: "toolCall", text: "run_command"} }
func purgeToolDone(name, status string) purgeEvent {
	return purgeEvent{kind: "toolDone", text: name, status: status}
}
func purgeStep(idx int) purgeEvent { return purgeEvent{kind: "step", step: idx} }

func TestBufferingTurnSink_PurgesBufferOnReset(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		events    []purgeEvent
		res       string // "" asserts AccumulatedText instead of the waited result
		want      string
		wantHooks []int // non-nil installs an OnStepStarted hook
	}{
		{name: "tool call purges pre-tool commentary", events: []purgeEvent{purgeDelta("Pre-tool commentary."), purgeToolCall()}, res: "Pre-tool commentary."},
		{name: "tool completion purges stray delta", events: []purgeEvent{purgeDelta("Stray delta."), purgeToolDone("run_command", "DONE")}},
		{name: "post-tool deltas replace noisy result", events: []purgeEvent{
			purgeDelta("Let me run tests..."), purgeToolCall(), purgeDelta("chunk..."), purgeToolDone("run_command", "DONE"), purgeDelta("All tests passed! "), purgeDelta("Ready."),
		}, res: "Noise. All tests passed! Ready.", want: "All tests passed! Ready."},
		{name: "no deltas keeps result", events: []purgeEvent{purgeToolCall(), purgeToolDone("run_command", "DONE")}, res: "Completed task output.", want: "Completed task output."},
		{name: "aborted subagent keeps final deliverable", events: []purgeEvent{
			purgeDelta("Spawning subagent..."), purgeToolCall(), purgeDelta("Final deliverable preserved."), purgeToolDone("invoke_subagent", "aborted"),
		}, res: "Spawning subagent... Final deliverable preserved.", want: "Final deliverable preserved."},
		{name: "aborted tool keeps streamed response", events: []purgeEvent{purgeDelta("Streamed final response."), purgeToolDone("invoke_subagent", "aborted")}, res: "Streamed final response.", want: "Streamed final response."},
		{name: "step starts purge earlier steps", events: []purgeEvent{
			purgeStep(348), purgeDelta("wait..."), purgeStep(349), purgeDelta("check..."), purgeStep(352), purgeDelta("Clean! "), purgeDelta("Ready."),
		}, res: "wait... check... Clean! Ready.", want: "Clean! Ready.", wantHooks: []int{348, 349, 352}},
		{name: "empty final step purges commentary", events: []purgeEvent{purgeStep(1), purgeDelta("Waiting commentary."), purgeStep(2)}, res: "Waiting commentary."},
		{name: "single step keeps direct response", events: []purgeEvent{purgeStep(1), purgeDelta("Clean direct response.")}, res: "Clean direct response.", want: "Clean direct response."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var hooks []int
			cfg := BufferingTurnSinkConfig{}
			if tc.wantHooks != nil {
				cfg.OnStepStarted = func(idx int) { hooks = append(hooks, idx) }
			}
			sink := NewBufferingTurnSink(cfg)
			for _, ev := range tc.events {
				switch ev.kind {
				case "delta":
					sink.OnTextDelta(ev.text)
				case "toolCall":
					sink.OnToolCall(ToolCall{Name: ev.text, Command: "bash"})
				case "toolDone":
					sink.OnToolCompleted(ToolCall{Name: ev.text}, "native", 100*time.Millisecond, ev.status)
				case "step":
					sink.OnStepStarted(ev.step)
				}
			}
			if tc.res == "" {
				if got := sink.AccumulatedText(); got != tc.want {
					t.Errorf("accum = %q, want %q", got, tc.want)
				}
			} else {
				sink.OnResult(&TurnResult{Response: tc.res})
				if res, err := sink.Wait(context.Background()); err != nil || res.Response != tc.want {
					t.Errorf("response = (%v, %v), want %q", res, err, tc.want)
				}
			}
			if !reflect.DeepEqual(hooks, tc.wantHooks) {
				t.Errorf("hooks = %v, want %v", hooks, tc.wantHooks)
			}
		})
	}
}

func TestBufferingTurnSink_ErrorAndDeltaRescue(t *testing.T) {
	errRes, errHard, errAbort := errors.New("API error: 429 RESOURCE_EXHAUSTED"), errors.New("hard failure"), errors.New("aborted before response")
	for _, tc := range []struct {
		disableRescue bool
		delta         string
		inErr         error
		wantResp      string
		wantErr       error
		wantTokens    int
	}{
		{false, "Recoverable substantive text before daemon crash.", errRes, "Recoverable substantive text before daemon crash.", nil, 0},
		{true, "Some text", errHard, "", errHard, 0},
		{false, "[Tool Call Requested]: uncompleted tool", errAbort, "", errAbort, 0},
		{false, "Text streamed before the daemon was killed.", &TurnError{Err: errHard, Usage: AgyUsage{InputTokens: 30, OutputTokens: 5, TotalTokens: 35}}, "Text streamed before the daemon was killed.", nil, 35},
	} {
		var hookErr error
		var completedRes *TurnResult
		sink := NewBufferingTurnSink(BufferingTurnSinkConfig{
			DisableDeltaRescue: tc.disableRescue,
			OnError:            func(err error) { hookErr = err },
			OnComplete:         func(res *TurnResult) { completedRes = res },
		})
		sink.OnTextDelta(tc.delta)
		sink.OnError(tc.inErr)
		res, err := sink.Wait(context.Background())
		if tc.wantErr != nil {
			if res != nil || !errors.Is(err, tc.wantErr) || (tc.disableRescue && !errors.Is(hookErr, tc.wantErr)) {
				t.Errorf("expected error %v, got res=%v, err=%v, hookErr=%v", tc.wantErr, res, err, hookErr)
			}
		} else if err != nil || res == nil || res.Response != tc.wantResp || res.Usage.TotalTokens != tc.wantTokens || completedRes == nil || completedRes.Response != tc.wantResp {
			t.Errorf("expected rescued response %q, got res=%v, err=%v, completed=%v", tc.wantResp, res, err, completedRes)
		}
	}
}

func TestBufferingTurnSink_WaitContextCancelled(t *testing.T) {
	t.Parallel()
	ctxCancel, cancel := context.WithCancel(context.Background())
	cancel()
	ctxTimeout, cancelT := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancelT()
	if _, err := NewBufferingTurnSink(BufferingTurnSinkConfig{}).Wait(ctxCancel); !errors.Is(err, context.Canceled) {
		t.Errorf("expected Canceled, got %v", err)
	}
	if _, err := NewBufferingTurnSink(BufferingTurnSinkConfig{}).Wait(ctxTimeout); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected DeadlineExceeded, got %v", err)
	}
}

func TestBufferingTurnSink_OnStepText(t *testing.T) {
	t.Parallel()

	t.Run("commits trimmed accumulated text once on parent tool call before tool callbacks", func(t *testing.T) {
		t.Parallel()
		var order []string
		var stepTexts []string
		sink := NewBufferingTurnSink(BufferingTurnSinkConfig{
			OnStepText: func(accumulated string) {
				stepTexts = append(stepTexts, accumulated)
				order = append(order, "step:"+accumulated)
			},
			OnToolCall: func(name, _ string) {
				order = append(order, "tool:"+name)
			},
			OnToolCallEvent: func(call ToolCall) {
				order = append(order, "event:"+call.Name)
			},
		})
		sink.OnTextDelta("  Checking ")
		sink.OnTextDelta("logs.  ")
		if len(stepTexts) != 0 {
			t.Fatalf("streamed deltas must not fire OnStepText, got %#v", stepTexts)
		}
		sink.OnToolCall(ToolCall{Name: "read_file", Command: "app.log"})
		// Empty/whitespace-only buffer on subsequent tool call must not fire OnStepText.
		sink.OnTextDelta("   \n\t ")
		sink.OnToolCall(ToolCall{Name: "grep_search", Command: "error"})
		// Final response ending in OnResult must never fire OnStepText.
		sink.OnTextDelta("All good!")
		sink.OnResult(&TurnResult{Response: "All good!"})

		wantStep := []string{"Checking logs."}
		if !reflect.DeepEqual(stepTexts, wantStep) {
			t.Errorf("OnStepText calls = %#v, want %#v", stepTexts, wantStep)
		}
		wantOrder := []string{"step:Checking logs.", "tool:read_file", "event:read_file", "tool:grep_search", "event:grep_search"}
		if !reflect.DeepEqual(order, wantOrder) {
			t.Errorf("callback order = %#v, want %#v", order, wantOrder)
		}
	})

	t.Run("subagent tool calls do not flush or reset parent text", func(t *testing.T) {
		t.Parallel()
		var stepTexts []string
		sink := NewBufferingTurnSink(BufferingTurnSinkConfig{
			OnStepText: func(accumulated string) {
				stepTexts = append(stepTexts, accumulated)
			},
		})
		sink.OnTextDelta("Investigating ")
		sink.OnToolCall(ToolCall{Name: "read_file", ParentID: "subagent-1"})
		if len(stepTexts) != 0 {
			t.Fatalf("subagent tool call must not fire OnStepText, got %#v", stepTexts)
		}
		sink.OnTextDelta("cluster state.")
		sink.OnToolCall(ToolCall{Name: "run_command", Command: "kubectl get pods"})

		want := []string{"Investigating cluster state."}
		if !reflect.DeepEqual(stepTexts, want) {
			t.Errorf("OnStepText calls = %#v, want %#v", stepTexts, want)
		}
	})

	t.Run("preserves pending prose across OnStepStarted until parent OnToolCall", func(t *testing.T) {
		t.Parallel()
		var stepTexts []string
		sink := NewBufferingTurnSink(BufferingTurnSinkConfig{
			OnStepText: func(accumulated string) {
				stepTexts = append(stepTexts, accumulated)
			},
		})
		sink.OnTextDelta("Checking ")
		sink.OnTextDelta("cluster logs")
		sink.OnStepStarted(2)
		sink.OnToolCall(ToolCall{Name: "read_file", ParentID: "sub-1"})
		if len(stepTexts) != 0 {
			t.Fatalf("subagent tool call after step boundary must not fire OnStepText, got %#v", stepTexts)
		}
		sink.OnToolCall(ToolCall{Name: "run_command", Command: "kubectl logs"})
		sink.OnToolCompleted(ToolCall{Name: "run_command"}, "native", 10*time.Millisecond, "ok")
		sink.OnTextDelta("Final answer")
		sink.OnResult(&TurnResult{Response: "Final answer"})

		res, err := sink.Wait(context.Background())
		if err != nil {
			t.Fatalf("Wait error: %v", err)
		}
		if res.Response != "Final answer" {
			t.Errorf("final response = %q, want %q", res.Response, "Final answer")
		}
		want := []string{"Checking cluster logs"}
		if !reflect.DeepEqual(stepTexts, want) {
			t.Errorf("OnStepText calls = %#v, want %#v", stepTexts, want)
		}
	})
}

func replayPurgeEvents(sink *BufferingTurnSink, events []purgeEvent) {
	for _, ev := range events {
		switch ev.kind {
		case "delta":
			sink.OnTextDelta(ev.text)
		case "toolCall":
			sink.OnToolCall(ToolCall{Name: ev.text, Command: "bash"})
		case "toolDone":
			sink.OnToolCompleted(ToolCall{Name: ev.text}, "native", 10*time.Millisecond, ev.status)
		}
	}
}

func assertPurgedTurnError(t *testing.T, res *TurnResult, err error, wantErr string, wantTurnErr bool, wantUsage AgyUsage) {
	t.Helper()
	if res != nil {
		t.Fatalf("expected nil result on error, got %+v", res)
	}
	if err == nil || err.Error() != wantErr {
		t.Fatalf("err = %v, want %q", err, wantErr)
	}
	gotUsage, ok := UsageFromError(err)
	if ok != wantTurnErr || gotUsage != wantUsage {
		t.Errorf("UsageFromError = (%+v, %v), want (%+v, %v)", gotUsage, ok, wantUsage, wantTurnErr)
	}
}

func TestBufferingTurnSink_PurgedResultErrorPropagation(t *testing.T) {
	t.Parallel()
	usage := AgyUsage{InputTokens: 120, OutputTokens: 30, TotalTokens: 150}

	tests := []struct {
		name        string
		events      []purgeEvent
		result      *TurnResult
		wantResp    string
		wantErr     string
		wantUsage   AgyUsage
		wantTurnErr bool
	}{
		{
			name:   "purged buffer with ResultHadError fails with TurnError and preserves usage",
			events: []purgeEvent{purgeDelta("Checking status..."), purgeToolCall(), purgeToolDone("run_command", "DONE")},
			result: &TurnResult{
				Response:       "Checking status...",
				Stderr:         "404 model not found",
				Usage:          usage,
				ResultHadError: true,
			},
			wantErr:     "404 model not found",
			wantUsage:   usage,
			wantTurnErr: true,
		},
		{
			name:   "purged buffer with ResultHadError and empty stderr uses fallback error",
			events: []purgeEvent{purgeDelta("Checking status..."), purgeToolDone("run_command", "DONE")},
			result: &TurnResult{
				Response:       "Checking status...",
				Stderr:         "   ",
				ResultHadError: true,
			},
			wantErr: "daemon execution failed",
		},
		{
			name:   "purged buffer with ResultHadError false returns empty response and nil error",
			events: []purgeEvent{purgeDelta("Spawning subagent..."), purgeToolCall(), purgeToolDone("invoke_subagent", "DONE")},
			result: &TurnResult{
				Response:       "Spawning subagent...",
				ResultHadError: false,
			},
			wantResp: "",
		},
		{
			name: "post-tool text with ResultHadError still succeeds",
			events: []purgeEvent{
				purgeDelta("Checking status..."),
				purgeToolCall(),
				purgeToolDone("run_command", "DONE"),
				purgeDelta("Final answer after tool."),
			},
			result: &TurnResult{
				Response:       "Checking status... Final answer after tool.",
				Stderr:         "non-fatal warning",
				Usage:          usage,
				ResultHadError: true,
			},
			wantResp: "Final answer after tool.",
		},
		{
			name:   "non-purged substantive response with ResultHadError still succeeds",
			events: nil,
			result: &TurnResult{
				Response:       "Substantive direct response.",
				Stderr:         "non-fatal warning",
				Usage:          usage,
				ResultHadError: true,
			},
			wantResp: "Substantive direct response.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var hookErr error
			var completedRes *TurnResult
			sink := NewBufferingTurnSink(BufferingTurnSinkConfig{
				OnError:    func(err error) { hookErr = err },
				OnComplete: func(res *TurnResult) { completedRes = res },
			})
			replayPurgeEvents(sink, tc.events)
			sink.OnResult(tc.result)
			res, err := sink.Wait(context.Background())

			if tc.wantErr != "" {
				assertPurgedTurnError(t, res, err, tc.wantErr, tc.wantTurnErr, tc.wantUsage)
				if hookErr == nil || hookErr.Error() != tc.wantErr {
					t.Errorf("OnError hook = %v, want %q", hookErr, tc.wantErr)
				}
				if completedRes != nil {
					t.Errorf("expected OnComplete not to fire, got %+v", completedRes)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if hookErr != nil {
				t.Errorf("unexpected OnError hook: %v", hookErr)
			}
			if res == nil || res.Response != tc.wantResp {
				t.Fatalf("res = %+v, want response %q", res, tc.wantResp)
			}
			if completedRes == nil || completedRes.Response != tc.wantResp {
				t.Errorf("OnComplete = %+v, want response %q", completedRes, tc.wantResp)
			}
		})
	}
}
