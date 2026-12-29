package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/subagent"
)

func TestModelSetSelectsSubagentProfiles(t *testing.T) {
	models := backend.Models{
		Main:     "main-model",
		Balanced: "balanced-model",
		Fast:     "fast-model",
	}
	for _, test := range []struct {
		profile subagent.Profile
		want    string
	}{
		{profile: subagent.ProfileFast, want: "fast-model"},
		{profile: subagent.ProfileBalanced, want: "balanced-model"},
		{profile: subagent.ProfileMain, want: "main-model"},
	} {
		if got := modelForProfile(models, test.profile); got != test.want {
			t.Fatalf("profile %q selected %q, want %q", test.profile, got, test.want)
		}
	}
}

func TestNewAgentSessionRejectsUnsupportedModel(t *testing.T) {
	_, err := testLauncher(t, t.TempDir(), testBackendRuntime(emptyProvider())).start(context.Background(), session.Settings{
		Models:           backend.Models{Main: "unknown", Fast: "model", Balanced: "model"},
		WorkingDirectory: t.TempDir(),
	}, "")
	var unsupported *backend.ModelNotSupportedError
	if !errors.As(err, &unsupported) || unsupported.Model != "unknown" {
		t.Fatalf("error = %v", err)
	}
}

func TestSessionsSharingRuntimeMeterOnlyTheirOwnCost(t *testing.T) {
	runtime := testBackendRuntime(providerFunction(func(context.Context, agent.Request, agent.TextSink) (agent.Response, error) {
		return agent.Response{CostUSD: 0.25}, nil
	}))
	runtime.ReportsCost = true
	runtime.Usage = func(context.Context) (backend.AccountUsage, error) {
		return backend.AccountUsage{}, nil
	}

	firstProvider, firstUsage := meterSession(runtime)
	_, secondUsage := meterSession(runtime)
	for range 2 {
		if _, err := firstProvider.Generate(context.Background(), agent.Request{}, agent.StreamObserver{}); err != nil {
			t.Fatal(err)
		}
	}

	for _, test := range []struct {
		usage func(context.Context) (backend.AccountUsage, error)
		want  float64
	}{
		{usage: firstUsage, want: 0.5},
		{usage: secondUsage, want: 0},
	} {
		usage, err := test.usage(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if usage.SessionUsageUSD == nil || *usage.SessionUsageUSD != test.want {
			t.Fatalf("session usage = %v, want %v", usage.SessionUsageUSD, test.want)
		}
	}
}

func TestNewAgentSessionWiresRuntimeUsage(t *testing.T) {
	usageCalls := 0
	monthlyUsage := 12.34
	limitRemaining := 87.66
	backendRuntime := &backend.Runtime{
		Provider: emptyProvider(),
		Catalog: map[string]backend.ModelMetadata{"model": {
			ContextWindow:  123_000,
			ThinkingLevels: agent.ThinkingLevelMap{agent.ThinkingOff: "", agent.ThinkingHigh: ""},
			FastMode:       true,
		}},
		Usage: func(context.Context) (backend.AccountUsage, error) {
			usageCalls++
			return backend.AccountUsage{
				Windows:           []backend.UsageWindow{{UsedPercent: 25}},
				MonthlyUsageUSD:   &monthlyUsage,
				LimitRemainingUSD: &limitRemaining,
			}, nil
		},
	}
	cwd := t.TempDir()
	writeConfigTestSkill(t, filepath.Join(cwd, ".agents", "skills", "review", "SKILL.md"), "review", "Review code")
	brokenSkill := filepath.Join(cwd, ".agents", "skills", "broken", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(brokenSkill), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brokenSkill, []byte("invalid"), 0o644); err != nil {
		t.Fatal(err)
	}
	wired := startTestSession(t, testLauncher(t, cwd, backendRuntime), session.Settings{Models: backend.Models{Main: "model", Fast: "model", Balanced: "model"}, ThinkingLevel: agent.ThinkingMedium, WorkingDirectory: cwd})
	defer wired.Close()
	usage, err := wired.Usage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if usageCalls != 1 || len(usage.Windows) != 1 || usage.MonthlyUsageUSD == nil || *usage.MonthlyUsageUSD != monthlyUsage || usage.LimitRemainingUSD == nil || *usage.LimitRemainingUSD != limitRemaining || usage.SessionUsageUSD != nil {
		t.Fatalf("usage calls=%d result=%+v", usageCalls, usage)
	}
	if wired.Settings().WorkingDirectory != cwd {
		t.Fatalf("terminal working directory = %q, want %q", wired.Settings().WorkingDirectory, cwd)
	}
	if wired.Info().Model.ContextWindow != 123_000 || wired.Settings().ThinkingLevel != agent.ThinkingHigh || !wired.Info().Model.FastMode {
		t.Fatalf("info = %+v, settings = %+v", wired.Info(), wired.Settings())
	}
	if len(wired.Info().Skills) != 1 || wired.Info().Skills[0].Name != "review" {
		t.Fatalf("terminal skills = %+v", wired.Info().Skills)
	}
	if !transcriptHas(wired, session.EntryNotice, filepath.ToSlash(brokenSkill)) {
		t.Fatal("skill warning was not shown")
	}
}

func TestNewAgentSessionWiresSubagentInstructionsExplicitly(t *testing.T) {
	subagentStarted := make(chan struct{})
	releaseSubagent := make(chan struct{})
	caller := &toolCaller{subagent: func(context.Context, agent.Request, agent.TextSink) (agent.Response, error) {
		close(subagentStarted)
		<-releaseSubagent
		return agent.Response{Text: "subagent result"}, nil
	}}
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, caller.runtime()), session.Settings{Models: backend.Models{Main: "model"}, WorkingDirectory: cwd})
	defer func() {
		close(releaseSubagent)
		if err := opened.Close(); err != nil {
			t.Error(err)
		}
	}()

	result, err := caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect scheduler","prompt":"subagent prompt"}]}`)
	if err != nil || result.IsError {
		t.Fatalf("launch result = %+v, error = %v", result, err)
	}
	select {
	case <-subagentStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for subagent request")
	}
	status := opened.waitSubagents(t, func(status background.Status) bool { return len(status.Active) == 1 })
	if err := opened.run("inspect parent"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(caller.request.Instructions, status.Active[0].ID) || !strings.Contains(caller.request.Instructions, status.Active[0].Description) {
		t.Fatalf("instructions omit active subagent data: %q", caller.request.Instructions)
	}
}

func TestNewAgentSessionRejectsUnsupportedFastMode(t *testing.T) {
	backendRuntime := &backend.Runtime{Provider: emptyProvider(), Catalog: map[string]backend.ModelMetadata{"model": {}}}
	opened, err := testLauncher(t, t.TempDir(), backendRuntime).start(context.Background(), session.Settings{
		Models:           backend.Models{Main: "model", Fast: "model", Balanced: "model"},
		FastMode:         true,
		WorkingDirectory: t.TempDir(),
	}, "")
	if opened != nil || err == nil {
		t.Fatalf("session=%v error=%v", opened, err)
	}
}

func TestNewAgentSessionUsesMetadataForEachModelProfile(t *testing.T) {
	caller := &toolCaller{subagent: func(context.Context, agent.Request, agent.TextSink) (agent.Response, error) {
		return agent.Response{Text: "done"}, nil
	}}
	backendRuntime := caller.runtime()
	backendRuntime.Catalog = map[string]backend.ModelMetadata{
		"main":     {ThinkingLevels: agent.ThinkingLevelMap{agent.ThinkingHigh: ""}},
		"fast":     {ThinkingLevels: agent.ThinkingLevelMap{agent.ThinkingOff: ""}},
		"balanced": {ThinkingLevels: agent.ThinkingLevelMap{agent.ThinkingHigh: ""}},
	}
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, backendRuntime), session.Settings{
		Models:           backend.Models{Main: "main", Fast: "fast", Balanced: "balanced"},
		ThinkingLevel:    agent.ThinkingHigh,
		WorkingDirectory: cwd,
	})

	result, err := caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect","prompt":"inspect","model_profile":"fast","thinking_level":"high"}]}`)
	if err != nil || !result.IsError {
		t.Fatalf("fast result = %+v, error = %v", result, err)
	}
	result, err = caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect","prompt":"inspect","model_profile":"balanced","thinking_level":"high"}]}`)
	if err != nil || result.IsError {
		t.Fatalf("balanced result = %+v, error = %v", result, err)
	}
	if err := opened.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNewAgentSessionSubagentDefaultsFollowMainSettings(t *testing.T) {
	requests := make(chan agent.Request, 2)
	caller := &toolCaller{subagent: func(_ context.Context, request agent.Request, _ agent.TextSink) (agent.Response, error) {
		requests <- request
		return agent.Response{Text: "done"}, nil
	}}
	backendRuntime := caller.runtime()
	backendRuntime.Catalog = testCatalog("main", "fast", "balanced")
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, backendRuntime), session.Settings{
		Models:           backend.Models{Main: "main", Fast: "fast", Balanced: "balanced"},
		ThinkingLevel:    agent.ThinkingHigh,
		WorkingDirectory: cwd,
	})
	defer opened.Close()

	launch := func() agent.Request {
		result, err := caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect","prompt":"inspect"}]}`)
		if err != nil || result.IsError {
			t.Fatalf("launch result = %+v, error = %v", result, err)
		}
		select {
		case request := <-requests:
			return request
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for subagent request")
			return agent.Request{}
		}
	}

	request := launch()
	if request.Model != "main" || request.ThinkingLevel != agent.ThinkingHigh {
		t.Fatalf("high request = %+v", request)
	}
	if err := opened.SetThinkingLevel(agent.ThinkingMinimal); err != nil {
		t.Fatal(err)
	}
	request = launch()
	if request.Model != "main" || request.ThinkingLevel != agent.ThinkingMinimal {
		t.Fatalf("minimal request = %+v", request)
	}
}

func TestNewAgentSessionWiresUpdateGoalToEngine(t *testing.T) {
	caller := &toolCaller{}
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, caller.runtime()), session.Settings{Models: backend.Models{Main: "model"}, WorkingDirectory: cwd})
	defer opened.Close()

	result, err := caller.call(opened, "update_goal", `{"status":"complete"}`)
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("inactive completion result = %+v", result)
	}
	if err := opened.SetGoal("finish"); err != nil {
		t.Fatal(err)
	}

	result, err = caller.call(opened, "update_goal", `{"status":"complete"}`)
	if err != nil {
		t.Fatal(err)
	}
	goal, ok := opened.Goal()
	if result.IsError || !ok || goal.Status != agent.GoalComplete {
		t.Fatalf("result=%+v goal=%+v exists=%v", result, goal, ok)
	}
}
