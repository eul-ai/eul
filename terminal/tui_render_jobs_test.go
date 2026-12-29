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
	return terminal.rowsAt(terminal.frame().layout.jobRow, terminal.frame().layout.jobHeight)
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
	for _, want := range []string{"subagent-1", "inspect layout", string(background.StateRunning), "balanced, low thinking", "1m5s", "1.2k", "34"} {
		if !strings.Contains(rows[0], want) {
			t.Fatalf("running row %q omits %q", rows[0], want)
		}
	}
	for _, want := range []string{"subagent-2", "review progress", string(background.StateCanceling), "1m5s"} {
		if !strings.Contains(rows[1], want) {
			t.Fatalf("canceling row %q omits %q", rows[1], want)
		}
	}
	if layout := terminal.frame().layout; layout.jobRow != layout.conversationHeight+1 || layout.topRuleRow != layout.jobRow+layout.jobHeight {
		t.Fatalf("layout = %+v", layout)
	}
	if strings.Contains(terminal.status(), "subagent-1") {
		t.Fatalf("status = %q", terminal.status())
	}
}

func TestSubagentStatesHaveColorsAndCompletedOnesStopCounting(t *testing.T) {
	started := time.Now().Add(-time.Minute)
	finished := started.Add(5 * time.Second)
	terminal := newTestTerminal(t, 80, 12, nil)
	terminal.runJobs(background.Status{
		Active: []background.JobStatus{
			{ID: "running", State: background.StateRunning, Started: started},
			{ID: "canceling", State: background.StateCanceling, Started: started},
		},
		PendingCompletions: []background.Completion{
			{ID: "completed", Status: background.StateComplete, Started: started, Finished: finished},
			{ID: "failed", Status: background.StateFailed, Started: started, Finished: finished},
		},
	})

	colors := []terminalColor{currentTheme.accent, currentTheme.orange, currentTheme.green, currentTheme.error}
	states := []background.State{background.StateRunning, background.StateCanceling, background.StateComplete, background.StateFailed}
	for index, color := range colors {
		row := encodeRow(terminal.frame().rows[terminal.frame().layout.jobRow-1+index])
		if !strings.Contains(row, ansiForeground(color)+string(states[index])) {
			t.Fatalf("%s row = %q", states[index], row)
		}
	}
	if rows := terminal.jobRows(); !strings.Contains(rows[2], "(5s)") || !strings.Contains(rows[0], "(1m0s)") {
		t.Fatalf("rows = %q", rows)
	}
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
	if rows := terminal.jobRows(); !strings.Contains(rows[1], "subagent-2") || !strings.Contains(rows[2], "2 more") {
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
