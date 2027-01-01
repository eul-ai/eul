package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/filesearch"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/skill"
	"github.com/eul-ai/eul/terminal/keys"
)

func TestTurnShowsEventsInOrder(t *testing.T) {
	terminal := newTestTerminal(t, 120, 24, &fakeSession{info: session.Info{Model: backend.ModelMetadata{ContextWindow: 100}}})
	terminal.submit("hello")
	if !slices.Equal(contentTexts(terminal.session.sent), []string{"hello"}) {
		t.Fatalf("sent = %+v", terminal.session.sent)
	}
	terminal.requireInput("")
	terminal.requireActivity("thinking")

	terminal.events(
		agent.Event{Kind: agent.EventAssistantText, Text: "answer"},
		agent.Event{Kind: agent.EventContextUsage, Usage: agent.Usage{TotalTokens: 42}},
	)
	terminal.receive(terminal.session.settle(nil))
	terminal.requireReady()
	terminal.requireStatus("42%")
	if hello, answer := strings.Index(terminal.screen(), "hello"), strings.Index(terminal.screen(), "answer"); hello < 0 || answer < hello {
		t.Fatalf("screen = %s", terminal.screen())
	}
}

func TestPromptsAreRemembered(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	for _, prompt := range []string{" /help ", "first prompt", "second prompt", "second prompt", "/unknown"} {
		terminal.submit(prompt)
	}
	if want := []string{" /help ", "first prompt", "second prompt"}; !slices.Equal(terminal.session.remembered, want) {
		t.Fatalf("remembered = %q, want %q", terminal.session.remembered, want)
	}
}

func TestPromptStaysWhenTurnCannotStart(t *testing.T) {
	startErr := errors.New("save failed")
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("before ")
	terminal.pasteImage([]byte("png"))
	terminal.session.startErr = startErr

	if _, err := terminal.key(keys.Event{Code: keys.Enter}); !errors.Is(err, startErr) {
		t.Fatalf("error = %v", err)
	}
	terminal.requireInput("before ")
	terminal.requireScreen("before " + imageAttachmentLabel)
	if len(terminal.session.remembered) != 0 {
		t.Fatalf("remembered = %q", terminal.session.remembered)
	}
}

func TestOperationsShowTheirActivity(t *testing.T) {
	for _, test := range []struct {
		input    string
		activity string
		sent     []string
	}{
		{input: "ordinary prompt", activity: "thinking", sent: []string{"ordinary prompt"}},
		{input: "/goal finish goal", activity: "thinking", sent: []string{"finish goal"}},
		{input: "/skill:review check tests", activity: "thinking", sent: []string{"/skill:review check tests"}},
		{input: "/compact", activity: "compacting"},
	} {
		t.Run(test.input, func(t *testing.T) {
			terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Skills: []skill.Skill{{Name: "review"}}}})
			terminal.submit(test.input)
			terminal.requireActivity(test.activity)
			if sent := contentTexts(terminal.session.sent); !slices.Equal(sent, test.sent) {
				t.Fatalf("sent = %q", sent)
			}

			startErr := errors.New("save failed")
			failing := newTestTerminal(t, 80, 24, &fakeSession{startErr: startErr})
			failing.typeText(test.input)
			if _, err := failing.key(keys.Event{Code: keys.Enter}); !errors.Is(err, startErr) {
				t.Fatalf("start error = %v", err)
			}
			failing.render()
			failing.requireReady()
		})
	}
}

func TestCompactionResetsContext(t *testing.T) {
	terminal := newTestTerminal(t, 120, 24, &fakeSession{info: session.Info{ContextTokens: 90, Model: backend.ModelMetadata{ContextWindow: 100}}})
	terminal.append(session.EntryAssistant, "existing conversation")
	terminal.submit("/compact")
	terminal.requireStatus("90%")
	if terminal.session.compactions != 1 {
		t.Fatalf("compactions = %d", terminal.session.compactions)
	}

	terminal.events(
		agent.Event{Kind: agent.EventCompactionStart},
		agent.Event{Kind: agent.EventCompactionEnd, Usage: agent.Usage{TotalTokens: 100}},
	)
	terminal.receive(terminal.session.settle(nil))
	terminal.requireReady()
	terminal.requireStatus("0%")
	terminal.requireScreen("existing conversation", "Context compacted")
}

func TestNewSessionKeepsCurrentConversation(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.session.goal = &agent.GoalState{Objective: "goal"}
	terminal.append(session.EntryAssistant, "keep me")
	terminal.typeText("/new")

	exit, err := terminal.key(keys.Event{Code: keys.Enter})
	if err != nil || !exit || terminal.controller.outcome != (RunOutcome{Action: RunNewSession}) {
		t.Fatalf("exit=%t outcome=%+v error=%v", exit, terminal.controller.outcome, err)
	}
	if _, ok := terminal.session.Goal(); !ok {
		t.Fatal("current goal was cleared")
	}
	terminal.requireScreen("keep me")
}

func TestGoalIsShownSetAndCleared(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.submit("/goal")
	if len(terminal.session.sent) != 0 || terminal.session.saves != 1 {
		t.Fatalf("sent=%+v saves=%d", terminal.session.sent, terminal.session.saves)
	}

	terminal.submit("/goal  finish migration  ")
	if goal, ok := terminal.session.Goal(); !ok || goal.Objective != "finish migration" {
		t.Fatalf("goal=%+v exists=%t", goal, ok)
	}
	if sent := contentTexts(terminal.session.sent); !slices.Equal(sent, []string{"finish migration"}) {
		t.Fatalf("sent = %q", sent)
	}
	terminal.receive(terminal.session.settle(nil))

	terminal.submit("/goal")
	terminal.requireScreen("Goal: finish migration")
	terminal.submit("/goal clear")
	if _, ok := terminal.session.Goal(); ok {
		t.Fatal("goal was not cleared")
	}
}

func TestCommandsWhileRunning(t *testing.T) {
	terminal := newTestTerminal(t, 80, 40, &fakeSession{info: session.Info{Model: backend.ModelMetadata{FastMode: true}}})
	terminal.startTurn()

	terminal.submit("/help")
	terminal.requireScreen("/compact")
	terminal.submit("/goal finish migration")
	if goal, ok := terminal.session.Goal(); !ok || goal.Objective != "finish migration" {
		t.Fatalf("goal=%+v exists=%t", goal, ok)
	}
	terminal.submit("/goal")
	terminal.requireScreen("Goal: finish migration")
	terminal.submit("/goal clear")
	if _, ok := terminal.session.Goal(); ok {
		t.Fatal("goal was not cleared")
	}
	terminal.submit("/fast")
	if !terminal.session.Settings().FastMode {
		t.Fatal("fast mode was not enabled")
	}
	terminal.press(keys.ShiftTab)
	if level := terminal.session.Settings().ThinkingLevel; level != agent.ThinkingHigh {
		t.Fatalf("thinking level = %q", level)
	}
	terminal.requireActivity("thinking")

	terminal.submit("/new")
	terminal.requireInput("/new")
	terminal.requireMessage("")
	terminal.requireActivity("thinking")
	if len(terminal.session.sent) != 1 || len(terminal.session.queue) != 0 || terminal.session.saves != 0 {
		t.Fatalf("sent=%+v queue=%+v saves=%d", terminal.session.sent, terminal.session.queue, terminal.session.saves)
	}
}

func TestFailedGoalDoesNotStartTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{goalErr: errors.New("invalid goal")})
	terminal.submit("/goal goal")
	terminal.requireMessage("invalid goal")
	if len(terminal.session.sent) != 0 {
		t.Fatalf("sent = %+v", terminal.session.sent)
	}
}

func TestUnknownCommandIsReported(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.submit("/unknown")
	terminal.requireScreen("Unknown command /unknown")
	terminal.requireInput("")
	if len(terminal.session.sent) != 0 || !slices.Equal(terminal.session.remembered, []string{"/unknown"}) {
		t.Fatalf("sent=%+v remembered=%q", terminal.session.sent, terminal.session.remembered)
	}
}

func TestExitCommandSavesDraft(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("/exit")
	exit, err := terminal.key(keys.Event{Code: keys.Enter})
	if err != nil || !exit || terminal.session.saves != 1 {
		t.Fatalf("exit=%t error=%v saves=%d", exit, err, terminal.session.saves)
	}
}

func TestControlDExitsOnlyWithoutInput(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("draft")
	terminal.press(keys.CtrlD, keys.CtrlC)
	if exit, err := terminal.key(keys.Event{Code: keys.CtrlD}); err != nil || !exit {
		t.Fatalf("exit=%t error=%v", exit, err)
	}
}

func TestControlCClearsInputBeforeInterrupting(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.typeText("draft")
	terminal.press(keys.CtrlC)
	terminal.requireInput("")

	if exit, err := terminal.key(keys.Event{Code: keys.CtrlC}); exit || !errors.Is(err, ErrInterrupted) {
		t.Fatalf("exit=%t error=%v", exit, err)
	}
	if terminal.session.saves != 1 {
		t.Fatalf("saves = %d", terminal.session.saves)
	}
}

func TestEOFWhileRunningExitsAfterTurn(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.startTurn()
	terminal.press(keys.EOF)
	if !terminal.session.interrupted || terminal.session.saves != 0 {
		t.Fatalf("interrupted=%t saves=%d", terminal.session.interrupted, terminal.session.saves)
	}

	exit, err := terminal.controller.handleUpdate(context.Background(), terminal.session.settle(context.Canceled))
	if err != nil || !exit || terminal.session.saves != 0 {
		t.Fatalf("exit=%t error=%v saves=%d", exit, err, terminal.session.saves)
	}
}

func TestInterruptKeysCancelTurnOnce(t *testing.T) {
	for _, code := range []keys.Code{keys.Escape, keys.CtrlC} {
		terminal := newTestTerminal(t, 120, 24, &fakeSession{info: session.Info{Model: backend.ModelMetadata{ContextWindow: 1000}}})
		terminal.startTurn()
		terminal.events(
			agent.Event{Kind: agent.EventContextUsage, Usage: agent.Usage{TotalTokens: 450}},
			agent.Event{Kind: agent.EventToolExecute, Call: agent.ToolCall{ID: "call-1", Name: "write"}},
		)
		terminal.requireActivity("write")

		terminal.session.calls = make(chan string, 2)
		terminal.press(code, code)
		if len(terminal.session.calls) != 1 || !terminal.session.interrupted {
			t.Fatalf("interrupts=%d interrupted=%t", len(terminal.session.calls), terminal.session.interrupted)
		}
		terminal.events(agent.Event{Kind: agent.EventAssistantText, Text: "late text"})
		terminal.requireActivity("canceling")

		terminal.receive(terminal.session.settle(context.Canceled))
		terminal.requireReady()
		terminal.requireStatus("45%")
		terminal.requireScreen("work", "late text")
	}
}

func TestQueuedPromptsReturnToEditor(t *testing.T) {
	queue := func(t *testing.T) *testTerminal {
		terminal := newTestTerminal(t, 80, 24, nil)
		terminal.startTurn()
		terminal.submit("accepted")
		terminal.submit("deferred")
		terminal.requireOrder("queued", "accepted", "queued", "deferred")
		if queued := contentTexts(terminal.session.queue); !slices.Equal(queued, []string{"accepted", "deferred"}) || len(terminal.session.sent) != 1 {
			t.Fatalf("queue=%q sent=%+v", queued, terminal.session.sent)
		}
		terminal.typeText("draft")
		return terminal
	}
	requireRestored := func(t *testing.T, terminal *testTerminal) {
		terminal.requireInput("accepted\n\ndeferred\n\ndraft")
		if len(terminal.session.queue) != 0 || strings.Contains(terminal.screen(), "queued") {
			t.Fatalf("queue=%+v screen=%s", terminal.session.queue, terminal.screen())
		}
	}

	t.Run("on request", func(t *testing.T) {
		terminal := queue(t)
		terminal.press(keys.AltUp)
		requireRestored(t, terminal)
	})
	t.Run("when canceled", func(t *testing.T) {
		terminal := queue(t)
		terminal.press(keys.Escape)
		requireRestored(t, terminal)
		terminal.requireActivity("canceling")
	})
	t.Run("when the turn fails", func(t *testing.T) {
		terminal := queue(t)
		terminal.receive(terminal.session.settle(errors.New("turn failed")))
		requireRestored(t, terminal)
		terminal.requireScreen("turn failed")
	})
}

func TestFastModeToggles(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Model: backend.ModelMetadata{FastMode: true}}})
	for index, want := range []bool{true, false} {
		terminal.submit("/fast")
		if fast := terminal.session.Settings().FastMode; fast != want || terminal.session.saves != index+1 {
			t.Fatalf("fast mode = %t, want %t, saves = %d", fast, want, terminal.session.saves)
		}
	}
}

func TestAutoModeToggles(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{info: session.Info{Sandboxed: true}})
	terminal.submit("/auto")
	if !terminal.session.AutoMode() {
		t.Fatal("auto mode is off")
	}
	terminal.requireStatus("auto")

	terminal.session.autoModeErr = errors.New("cannot save")
	terminal.submit("/auto")
	if !terminal.session.AutoMode() {
		t.Fatal("auto mode was turned off")
	}
	terminal.requireMessage("cannot save")

	terminal.session.autoModeErr = nil
	terminal.submit("/auto")
	if terminal.session.AutoMode() || strings.Contains(terminal.status(), "auto") {
		t.Fatalf("auto mode = %t, status = %q", terminal.session.AutoMode(), terminal.status())
	}
}

func TestThinkingLevelCyclesSupportedLevels(t *testing.T) {
	levels := agent.ThinkingLevelMap{agent.ThinkingOff: "", agent.ThinkingLow: "", agent.ThinkingHigh: ""}
	terminal := newTestTerminal(t, 80, 24, &fakeSession{
		settings: session.Settings{ThinkingLevel: agent.ThinkingHigh},
		info:     session.Info{Model: backend.ModelMetadata{ThinkingLevels: levels}},
	})
	for index, want := range []agent.ThinkingLevel{agent.ThinkingOff, agent.ThinkingLow, agent.ThinkingHigh} {
		terminal.press(keys.ShiftTab)
		if level := terminal.session.Settings().ThinkingLevel; level != want || terminal.session.saves != index+1 {
			t.Fatalf("thinking level = %q, want %q, saves = %d", level, want, terminal.session.saves)
		}
		terminal.requireStatus(string(want))
	}
}

func TestThinkingLevelStaysWhenUpdateFails(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, &fakeSession{thinkingErr: errors.New("update failed")})
	terminal.press(keys.ShiftTab)
	terminal.requireMessage("update failed")
	if level := terminal.session.Settings().ThinkingLevel; level != agent.DefaultThinkingLevel {
		t.Fatalf("thinking level = %q", level)
	}
}

func TestSubagentStatusIsSanitized(t *testing.T) {
	terminal := newTestTerminal(t, 120, 24, nil)
	terminal.receive(session.Update{Kind: session.UpdateBackground, Background: background.Status{
		Active: []background.JobStatus{{ID: "sub\n1", Description: "inspect\nignored", State: background.StateRunning}},
	}})
	terminal.requireScreen("sub 1", "inspect ignored")

	terminal.receive(session.Update{Kind: session.UpdateBackground})
	if strings.Contains(terminal.screen(), "sub 1") {
		t.Fatalf("screen = %s", terminal.screen())
	}
}

func TestProviderUsageIsShown(t *testing.T) {
	limitRemaining := 87.66
	terminal := newTestTerminal(t, 120, 24, nil)
	terminal.useAccount(providerUsageMessage{usage: backend.AccountUsage{LimitRemainingUSD: &limitRemaining}})
	terminal.requireStatus("$87.66")

	terminal.useAccount(providerUsageMessage{err: errors.New("usage failed")})
	terminal.requireStatus("$87.66")
}

func TestUsageRefreshesWhileRunning(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.tickUsageClock()
	if terminal.controller.usageLoading {
		t.Fatal("idle usage refresh was requested")
	}

	terminal.startTurn()
	terminal.tickUsageClock()
	if !terminal.controller.usageLoading {
		t.Fatal("usage refresh was not requested")
	}
	terminal.controller.usageLoads.Wait()
}

func TestClocksOnlyRedrawWhatMoves(t *testing.T) {
	for _, test := range []struct {
		name    string
		prepare func(*testTerminal)
		clock   func(*testTerminal)
		redraws bool
	}{
		{name: "spinner while idle", clock: (*testTerminal).tickSpinner},
		{name: "spinner while running", prepare: (*testTerminal).startTurn, clock: (*testTerminal).tickSpinner, redraws: true},
		{
			name: "spinner while waiting for permission",
			prepare: func(terminal *testTerminal) {
				terminal.startTurn()
				terminal.requestNetwork("git push")
			},
			clock: (*testTerminal).tickSpinner,
		},
		{
			name: "spinner with a running subagent",
			prepare: func(terminal *testTerminal) {
				terminal.receive(session.Update{Kind: session.UpdateBackground, Background: background.Status{Active: []background.JobStatus{{State: background.StateRunning}}}})
			},
			clock: (*testTerminal).tickSpinner, redraws: true,
		},
		{
			name: "spinner with a completed subagent",
			prepare: func(terminal *testTerminal) {
				terminal.receive(session.Update{Kind: session.UpdateBackground, Background: background.Status{PendingCompletions: []background.Completion{{Status: background.StateComplete}}}})
			},
			clock: (*testTerminal).tickSpinner,
		},
		{name: "usage clock without a reset", clock: (*testTerminal).tickUsageClock},
		{
			name: "usage clock with a reset",
			prepare: func(terminal *testTerminal) {
				terminal.useAccount(providerUsageMessage{usage: backend.AccountUsage{Windows: []backend.UsageWindow{{ResetsAt: time.Unix(1, 0)}}}})
			},
			clock: (*testTerminal).tickUsageClock, redraws: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			terminal := newTestTerminal(t, 80, 24, nil)
			if test.prepare != nil {
				test.prepare(terminal)
			}
			test.clock(terminal)
			if terminal.controller.dirty != test.redraws {
				t.Fatalf("redraws = %t, want %t", terminal.controller.dirty, test.redraws)
			}
		})
	}
}

func TestStaleFileSearchDoesNotRedraw(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.output.Reset()
	terminal.findFiles(filesearch.Result{ID: 1, Matches: testFileSearchMatches("ignored")})
	if terminal.output.Len() != 0 {
		t.Fatalf("output = %q", terminal.output.String())
	}
}

func TestControlLRedrawsTheWholeScreen(t *testing.T) {
	terminal := newTestTerminal(t, 80, 24, nil)
	terminal.output.Reset()
	terminal.press(keys.CtrlL)
	if !strings.Contains(terminal.output.String(), ansiClearScreen) {
		t.Fatalf("output = %q", terminal.output.String())
	}
}

func TestFailedRenderIsRetried(t *testing.T) {
	model, _ := newTestModel(20, 8, nil)
	controller := newTUIController(model, failingWriter{})
	if err := controller.render(); !errors.Is(err, errOutput) {
		t.Fatalf("render error = %v", err)
	}
	if controller.renderer.frame.width != 0 || !controller.dirty {
		t.Fatalf("committed frame=%+v dirty=%t", controller.renderer.frame, controller.dirty)
	}
}
