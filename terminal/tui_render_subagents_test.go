package terminal

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/subagent"
)

func (terminal *testTerminal) runSubagents(status subagent.Status) {
	terminal.t.Helper()
	terminal.receive(session.Update{Kind: session.UpdateSubagents, Subagents: status})
}

func (terminal *testTerminal) subagentRows() []string {
	return terminal.rowsAt(terminal.frame().layout.subagentRow, terminal.frame().layout.subagentHeight)
}

func TestRunningSubagentsShowAboveInput(t *testing.T) {
	started := time.Now().Add(-(time.Minute + 5*time.Second))
	terminal := newTestTerminal(t, 140, 10, nil)
	terminal.runSubagents(subagent.Status{Active: []subagent.JobStatus{
		{
			ID: "subagent-1", Description: "inspect layout", ModelProfile: "balanced", ThinkingLevel: agent.ThinkingLow,
			State: subagent.StateRunning, Started: started, Usage: agent.Usage{InputTokens: 1_200, OutputTokens: 34},
		},
		{ID: "subagent-2", Description: "review progress", State: subagent.StateCanceling, Started: started},
	}})

	rows := terminal.subagentRows()
	if len(rows) != 2 {
		t.Fatalf("rows = %q", rows)
	}
	for _, want := range []string{"subagent-1", "inspect layout", string(subagent.StateRunning), "balanced", string(agent.ThinkingLow), "1m5s", "1.2k", "34"} {
		if !strings.Contains(rows[0], want) {
			t.Fatalf("running row %q omits %q", rows[0], want)
		}
	}
	for _, want := range []string{"subagent-2", "review progress", string(subagent.StateCanceling), "1m5s"} {
		if !strings.Contains(rows[1], want) {
			t.Fatalf("canceling row %q omits %q", rows[1], want)
		}
	}
	if layout := terminal.frame().layout; layout.subagentRow != layout.conversationHeight+1 || layout.topRuleRow != layout.subagentRow+layout.subagentHeight {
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
	terminal.runSubagents(subagent.Status{
		Active: []subagent.JobStatus{
			{ID: "running", State: subagent.StateRunning, Started: started},
			{ID: "canceling", State: subagent.StateCanceling, Started: started},
		},
		PendingCompletions: []subagent.Completion{
			{SubagentID: "completed", Status: subagent.StateComplete, Started: started, Finished: finished},
			{SubagentID: "failed", Status: subagent.StateFailed, Started: started, Finished: finished},
		},
	})

	colors := []terminalColor{currentTheme.accent, currentTheme.orange, currentTheme.green, currentTheme.error}
	states := []subagent.State{subagent.StateRunning, subagent.StateCanceling, subagent.StateComplete, subagent.StateFailed}
	for index, color := range colors {
		row := encodeRow(terminal.frame().rows[terminal.frame().layout.subagentRow-1+index])
		if !strings.Contains(row, ansiForeground(color)+string(states[index])) {
			t.Fatalf("%s row = %q", states[index], row)
		}
	}
	if rows := terminal.subagentRows(); !strings.Contains(rows[2], "(5s)") || !strings.Contains(rows[0], "(1m0s)") {
		t.Fatalf("rows = %q", rows)
	}
}

func TestSubagentPanelIsCappedOnSmallTerminals(t *testing.T) {
	terminal := newTestTerminal(t, 40, 8, nil)
	active := make([]subagent.JobStatus, 4)
	for index := range active {
		active[index] = subagent.JobStatus{ID: "subagent-" + strconv.Itoa(index+1), State: subagent.StateRunning}
	}
	terminal.runSubagents(subagent.Status{Active: active})
	if layout := terminal.frame().layout; layout.subagentHeight != 3 || layout.conversationHeight != 1 || layout.inputHeight != 1 || layout.statusRow != 8 {
		t.Fatalf("layout = %+v", layout)
	}
}
