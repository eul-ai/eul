package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
)

type toolOutcome struct {
	result agent.Input
	err    error
}

func callToolAsync(caller *toolCaller, opened *testSession, name, arguments string) <-chan toolOutcome {
	done := make(chan toolOutcome, 1)
	go func() {
		result, err := caller.call(opened, name, arguments)
		done <- toolOutcome{result: result, err: err}
	}()
	return done
}

func awaitPermission(t *testing.T, conversation *session.Session) *session.PermissionRequest {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if requests := conversation.Permissions(); len(requests) > 0 {
			return requests[0]
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("session did not receive a permission request")
	return nil
}

func TestAgentSessionAsksForNetworkApproval(t *testing.T) {
	caller := &toolCaller{}
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, caller.runtime()), session.Settings{Model: "model", WorkingDirectory: cwd})
	defer opened.Close()

	done := callToolAsync(caller, opened, "bash", `{"command":"printf approved","wait":null,"network":true}`)
	if request := awaitPermission(t, opened.Session); request.Subject != "printf approved" {
		t.Fatalf("request = %+v", request)
	}
	opened.ResolvePermission(session.PermissionAllowOnce)
	select {
	case completed := <-done:
		if completed.err != nil || completed.result.IsError || !strings.Contains(completed.result.PlainText(), "approved") {
			t.Fatalf("result = %+v, error = %v", completed.result, completed.err)
		}
	case <-time.After(time.Second):
		t.Fatal("approved bash command did not finish")
	}
}

func TestAgentSessionAsksForSubagentNetworkApproval(t *testing.T) {
	caller := &toolCaller{subagent: networkBashSubagentProvider("subagent approved", nil)}
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, caller.runtime()), session.Settings{Model: "model", WorkingDirectory: cwd})
	defer opened.Close()

	result, err := caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect network","prompt":"inspect network"}]}`)
	if err != nil || result.IsError {
		t.Fatalf("launch result = %+v, error = %v", result, err)
	}

	if request := awaitPermission(t, opened.Session); request.Subject != "printf subagent" {
		t.Fatalf("request = %+v", request)
	}
	if status := opened.waitJobs(t, func(status background.Status) bool { return len(status.Active) == 1 }); len(status.PendingCompletions) != 0 {
		t.Fatalf("subagent did not wait for permission: %+v", status)
	}
	opened.ResolvePermission(session.PermissionAllowOnce)

	waitForSubagentCompletions(t, opened, 1)
	completion := opened.jobs.PendingCompletions[0]
	if completion.Status != background.StateComplete || completion.Result != "subagent approved" {
		t.Fatalf("completion = %+v", completion)
	}
}

func TestAgentSessionSharesNetworkSessionApprovalWithSubagents(t *testing.T) {
	subagentCompleted := make(chan struct{})
	caller := &toolCaller{subagent: networkBashSubagentProvider("subagent approved", subagentCompleted)}
	cwd := t.TempDir()
	opened := startTestSession(t, testLauncher(t, cwd, caller.runtime()), session.Settings{Model: "model", WorkingDirectory: cwd})
	defer opened.Close()

	parentDone := callToolAsync(caller, opened, "bash", `{"command":"printf parent","wait":null,"network":true}`)
	awaitPermission(t, opened.Session)
	opened.ResolvePermission(session.PermissionAllowSession)
	select {
	case completed := <-parentDone:
		if completed.err != nil || completed.result.IsError {
			t.Fatalf("parent result = %+v, error = %v", completed.result, completed.err)
		}
	case <-time.After(time.Second):
		t.Fatal("parent Bash did not finish")
	}

	result, err := caller.call(opened, "launch_subagents", `{"tasks":[{"description":"inspect network","prompt":"inspect network"}]}`)
	if err != nil || result.IsError {
		t.Fatalf("launch result = %+v, error = %v", result, err)
	}

	select {
	case <-subagentCompleted:
	case <-time.After(2 * time.Second):
		t.Fatal("subagent Bash did not inherit session approval")
	}
	if requests := opened.Permissions(); len(requests) != 0 {
		t.Fatalf("subagent requested permission after session approval: %+v", requests)
	}
}

func TestUnsandboxedSessionRunsNetworkCommandsWithoutAsking(t *testing.T) {
	caller := &toolCaller{}
	cwd := t.TempDir()
	launcher := testLauncher(t, cwd, caller.runtime())
	launcher.noSandbox = true
	opened := startTestSession(t, launcher, session.Settings{Model: "model", WorkingDirectory: cwd})
	defer opened.Close()

	result, err := caller.call(opened, "bash", `{"command":"printf open","wait":null,"network":true}`)
	if err != nil || result.IsError || !strings.Contains(result.PlainText(), "open") || len(opened.Permissions()) != 0 {
		t.Fatalf("result = %+v, error = %v, permissions = %d", result, err, len(opened.Permissions()))
	}
}

func networkBashSubagentProvider(result string, completed chan<- struct{}) providerFunction {
	calls := 0
	return providerFunction(func(_ context.Context, request agent.Request, _ agent.TextSink) (agent.Response, error) {
		calls++
		switch calls {
		case 1:
			return agent.Response{ToolCalls: []agent.ToolCall{{
				ID:        "subagent-bash",
				Name:      "bash",
				Arguments: json.RawMessage(`{"command":"printf subagent","wait":null,"network":true}`),
			}}}, nil
		case 2:
			if len(request.Inputs) != 1 || request.Inputs[0].Kind != agent.InputToolResult || request.Inputs[0].Tool != "bash" || request.Inputs[0].IsError {
				return agent.Response{}, fmt.Errorf("subagent Bash result = %+v", request.Inputs)
			}
			if completed != nil {
				close(completed)
			}
			return agent.Response{Text: result}, nil
		default:
			return agent.Response{}, fmt.Errorf("unexpected subagent provider call %d", calls)
		}
	})
}

func TestAutoModeReviewsAccessWithReviewerOrSessionModel(t *testing.T) {
	for _, test := range []struct{ reviewer, want string }{{want: "model"}, {reviewer: "review-model", want: "review-model"}} {
		t.Run(test.want, func(t *testing.T) {
			var reviewed agent.Request
			caller := &toolCaller{review: func(request agent.Request) agent.Response {
				reviewed = request
				return agent.Response{ToolCalls: []agent.ToolCall{{Name: "decide", Arguments: json.RawMessage(`{"allow":true,"reason":"asked for"}`)}}}
			}}
			runtime := caller.runtime()
			runtime.ReviewerModel = test.reviewer
			cwd := t.TempDir()
			opened := startTestSession(t, testLauncher(t, cwd, runtime), session.Settings{Model: "model", ThinkingLevel: agent.ThinkingHigh, WorkingDirectory: cwd})
			defer opened.Close()

			result, err := caller.call(opened, "bash", `{"command":"printf approved","wait":null,"network":true}`)
			if err != nil || result.IsError || !strings.Contains(result.PlainText(), "approved") {
				t.Fatalf("result = %+v, error = %v", result, err)
			}
			if reviewed.Model != test.want || reviewed.ThinkingLevel != agent.ThinkingLow || !strings.Contains(reviewed.Inputs[0].PlainText(), "printf approved") {
				t.Fatalf("review = %+v", reviewed)
			}
			entries, _ := opened.Sync(nil)
			if !slices.ContainsFunc(entries, func(entry session.Entry) bool { return entry.Call.Name == "bash" && entry.AutoApproved }) {
				t.Fatalf("entries = %+v", entries)
			}
		})
	}
}

func TestAutoModeIsOnUntilTurnedOffForAllSessions(t *testing.T) {
	cwd := t.TempDir()
	launcher := testLauncher(t, cwd, testBackendRuntime(emptyProvider()))
	if err := launcher.savePreferences(backend.Backend{ID: "test"}, "main-model", nil); err != nil {
		t.Fatal(err)
	}
	launcher.runtimes = make(map[string]*backend.Runtime)
	settings := session.Settings{Model: "model", WorkingDirectory: cwd}
	first := startTestSession(t, launcher, settings)
	defer first.Close()
	if !first.AutoMode() || !first.Info().Sandboxed {
		t.Fatalf("auto mode = %t, sandboxed = %t", first.AutoMode(), first.Info().Sandboxed)
	}
	if err := first.SetAutoMode(false); err != nil {
		t.Fatal(err)
	}

	second := startTestSession(t, launcher, settings)
	defer second.Close()
	if saved, err := loadPreferences(launcher.home); err != nil || second.AutoMode() || saved.Models["test"] != "main-model" {
		t.Fatalf("auto mode = %t, saved = %+v, error = %v", second.AutoMode(), saved, err)
	}

	launcher.noSandbox = true
	unrestricted := startTestSession(t, launcher, settings)
	defer unrestricted.Close()
	if unrestricted.AutoMode() || unrestricted.Info().Sandboxed {
		t.Fatal("auto mode is available without the sandbox")
	}
}
