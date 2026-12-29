package terminal

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/session"
)

func (terminal *testTerminal) runJobs(status background.Status) {
	terminal.t.Helper()
	terminal.receive(session.Update{Kind: session.UpdateBackground, Background: status})
}

func (terminal *testTerminal) jobRows() []string {
	layout := terminal.frame().layout
	return terminal.labeledRowsAt(layout.jobRow+1, max(0, layout.jobHeight-1))
}

func TestRunningSubagentsShowAboveInput(t *testing.T) {
	started := time.Now().Add(-(time.Minute + 5*time.Second))
	terminal := newTestTerminal(t, 140, 10, nil)
	terminal.runJobs(background.Status{Active: []background.JobStatus{
		{
			ID: "subagent-1", Description: "inspect layout", Details: "balanced, low thinking",
			State: background.StateRunning, Started: started, Usage: agent.Usage{InputTokens: 1_200, OutputTokens: 34},
		},
		{ID: "subagent-2", Description: "review progress", State: background.StateCanceling, Started: started},
	}})

	rows := terminal.jobRows()
	if len(rows) != 2 {
		t.Fatalf("rows = %q", rows)
	}
	for _, want := range []string{"subagent-1", "inspect layout", "balanced, low thinking", "1m5s", "1.2k", "34"} {
		if !strings.Contains(rows[0], want) {
			t.Fatalf("running row %q omits %q", rows[0], want)
		}
	}
	for _, want := range []string{"subagent-2", "review progress", string(background.StateCanceling), "1m5s"} {
		if !strings.Contains(rows[1], want) {
			t.Fatalf("canceling row %q omits %q", rows[1], want)
		}
	}
	if layout := terminal.frame().layout; layout.jobRow != layout.conversationHeight+1 || layout.messageRow != layout.jobRow+layout.jobHeight {
		t.Fatalf("layout = %+v", layout)
	}
	if strings.Contains(terminal.status(), "subagent-1") {
		t.Fatalf("status = %q", terminal.status())
	}
}

func TestNarrowJobRowKeepsElapsedTime(t *testing.T) {
	terminal := newTestTerminal(t, 50, 12, nil)
	terminal.runJobs(background.Status{Active: []background.JobStatus{{
		ID: "subagent-1", Description: strings.Repeat("inspect ", 10), Details: "balanced, low thinking",
		State: background.StateRunning, Started: time.Now().Add(-65 * time.Second),
	}}})
	if rows := terminal.jobRows(); !strings.HasPrefix(rows[0], "subagent-1 inspect") || !strings.HasSuffix(rows[0], "…  1m5s") {
		t.Fatalf("rows = %q", rows)
	}
}

func TestFinishedJobsShowInTheConversationOnly(t *testing.T) {
	terminal := newTestTerminal(t, 80, 12, nil)
	terminal.session.transcript.Apply(agent.Event{
		Kind:         agent.EventToolEnd,
		Call:         agent.ToolCall{ID: "command-1", Name: "command-1"},
		Presentation: agent.ToolPresentation{Arguments: "go test ./..."},
	})
	terminal.runJobs(background.Status{PendingCompletions: []background.Completion{{ID: "command-1", Status: background.StateComplete}}})
	if rows := terminal.jobRows(); len(rows) != 0 {
		t.Fatalf("job rows = %q", rows)
	}
	terminal.requireScreen("command-1", "go test ./...")
}

func TestSubagentPanelIsCappedOnSmallTerminals(t *testing.T) {
	terminal := newTestTerminal(t, 40, 9, nil)
	active := make([]background.JobStatus, 4)
	for index := range active {
		active[index] = background.JobStatus{ID: "subagent-" + strconv.Itoa(index+1), State: background.StateRunning}
	}
	terminal.runJobs(background.Status{Active: active})
	if layout := terminal.frame().layout; layout.jobHeight != 3 || layout.conversationHeight != 2 || layout.inputHeight != 1 || layout.statusRow != 9 {
		t.Fatalf("layout = %+v", layout)
	}
	if rows := terminal.jobRows(); !strings.Contains(rows[0], "subagent-1") || !strings.Contains(rows[1], "3 more") {
		t.Fatalf("rows = %q", rows)
	}
}

func TestFullJobPanelLeavesRoomForPicker(t *testing.T) {
	terminal := newTestTerminal(t, 60, 9, &fakeSession{summaries: []session.Summary{{ID: "stored", Description: "earlier work"}}})
	active := make([]background.JobStatus, background.MaxSubagents+background.MaxCommands)
	for index := range active {
		active[index] = background.JobStatus{ID: "command-" + strconv.Itoa(index+1), State: background.StateRunning}
	}
	terminal.runJobs(background.Status{Active: active})
	terminal.submit("/resume")
	if rows := terminal.pickerRows(); len(rows) == 0 {
		t.Fatalf("layout = %+v", terminal.frame().layout)
	}
}
