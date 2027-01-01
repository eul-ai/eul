package session

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
)

func TestRestoreTranscriptInterruptsPendingTools(t *testing.T) {
	transcript := restoreTranscript([]Entry{{Kind: EntryToolPending, Call: agent.ToolCall{ID: "call", Name: "edit"}}})
	if len(transcript.entries) != 1 || transcript.entries[0].Kind != EntryToolError || transcript.entries[0].Tool.Outcome != "interrupted" {
		t.Fatalf("restored entries = %+v", transcript.entries)
	}
}

func TestRestoredTranscriptStartsNewStream(t *testing.T) {
	var transcript Transcript
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: "first"})
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: " second"})
	persisted := transcript.persisted()
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: " third"})
	if persisted[0].Text != "first second" || transcript.entries[0].Text != "first second third" {
		t.Fatalf("persisted = %q, live = %q", persisted[0].Text, transcript.entries[0].Text)
	}

	restored := restoreTranscript(persisted)
	restored.Apply(agent.Event{Kind: agent.EventAssistantText, Text: "new"})
	if len(restored.entries) != 2 || restored.entries[0].Text != "first second" || restored.entries[1].Text != "new" {
		t.Fatalf("restored entries = %+v", restored.entries)
	}
}

func TestBlankAnswerIsNotShown(t *testing.T) {
	var transcript Transcript
	transcript.Apply(agent.Event{Kind: agent.EventAssistantReasoning, Text: "first"})
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: "\n\n"})
	transcript.Apply(agent.Event{Kind: agent.EventAssistantReasoning, Text: "\n\nsecond"})
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	if len(transcript.entries) != 2 || transcript.entries[0].Text != "first\n\nsecond" || transcript.entries[1].Text != "answer" {
		t.Fatalf("entries = %+v", transcript.entries)
	}
}

func TestFinishedJobDoesNotSplitStreamedAnswer(t *testing.T) {
	var transcript Transcript
	started := time.Now()
	completion := background.Completion{ID: "command-1", Description: "go test ./...\nignored", Status: background.StateFailed, Started: started, Finished: started.Add(5 * time.Second)}

	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: "first"})
	copied, _ := transcript.Sync(nil)
	transcript.addFinishedJob(completion)
	transcript.addFinishedJob(completion)
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: " second"})

	copied, _ = transcript.Sync(copied)
	if len(copied) != 2 || copied[0].Text != "first second" {
		t.Fatalf("entries = %+v", copied)
	}
	job := copied[1]
	if job.Kind != EntryToolError || job.Call.Name != "command-1" || strings.Contains(job.Tool.Arguments, "\n") || job.Tool.Outcome != "failed" || job.Tool.Elapsed != 5*time.Second {
		t.Fatalf("job entry = %+v", job)
	}
}

func TestEntriesKeepArgumentsOfExecutedCalls(t *testing.T) {
	var transcript Transcript
	partial := agent.ToolCall{ID: "call", Name: "write", Arguments: json.RawMessage(`{"path":"scr`)}
	complete := agent.ToolCall{ID: "call", Name: "write", Arguments: json.RawMessage(`{"path":"script","content":"echo"}`)}
	invalid := agent.ToolCall{ID: "invalid", Name: "write", Arguments: json.RawMessage(`{`)}

	transcript.Apply(agent.Event{Kind: agent.EventToolStart, Call: partial})
	if _, err := json.Marshal(transcript.persisted()); err != nil {
		t.Fatal(err)
	}
	transcript.Apply(agent.Event{Kind: agent.EventToolExecute, Call: complete})
	transcript.Apply(agent.Event{Kind: agent.EventToolExecute, Call: invalid})
	transcript.Apply(agent.Event{Kind: agent.EventToolEnd, Call: complete})
	encoded, err := json.Marshal(transcript.persisted())
	if err != nil {
		t.Fatal(err)
	}

	var restored []Entry
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored) != 2 || string(restored[0].Call.Arguments) != string(complete.Arguments) || restored[1].Call.Arguments != nil {
		t.Fatalf("entries = %+v", restored)
	}
}

func TestToolOutcomes(t *testing.T) {
	described := &agent.ToolPresentation{Outcome: "exit status: 1"}
	for _, test := range []struct {
		name         string
		result       agent.ToolResult
		presentation agent.ToolPresentation
		want         string
	}{
		{name: "success", result: agent.ToolResult{Output: "output"}},
		{name: "described success", presentation: agent.ToolPresentation{Outcome: "2 lines"}, want: "2 lines"},
		{name: "error", result: agent.ToolResult{IsError: true, Output: "no such file\ndetails"}, presentation: agent.ToolPresentation{Outcome: "2 lines"}, want: "no such file"},
		{name: "described error", result: agent.ToolResult{IsError: true, Output: "output", Presentation: described}, presentation: *described, want: "exit status: 1"},
	} {
		if got := toolResultOutcome(test.result, test.presentation); got != test.want {
			t.Errorf("%s: outcome = %q, want %q", test.name, got, test.want)
		}
	}
}

func TestDescriptionUsesFirstPromptLine(t *testing.T) {
	var transcript Transcript
	transcript.Append(EntryInfo, "notice")
	transcript.AppendUser(agent.Content{{Kind: agent.ContentPartText, Text: "  First line of the prompt  \nsecond line"}})
	if description := description(transcript.entries); description != "First line of the prompt" {
		t.Fatalf("description = %q", description)
	}
}

func TestDescriptionSkipsLinesWithoutWords(t *testing.T) {
	for _, test := range []struct{ prompt, want string }{
		{prompt: "────────\n\n  error: no such file  \n────────", want: "error: no such file"},
		{prompt: "???\n!!!", want: "???"},
	} {
		var transcript Transcript
		transcript.AppendUser(agent.TextContent(test.prompt))
		if description := description(transcript.entries); description != test.want {
			t.Errorf("description = %q, want %q", description, test.want)
		}
	}
}

func TestDescriptionOfImageOnlyPrompt(t *testing.T) {
	var transcript Transcript
	transcript.AppendUser(agent.Content{{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png"}}})
	if description := description(transcript.entries); description == "" {
		t.Fatal("image-only prompt has no description")
	}
}

func TestUserEntriesKeepImagePositionsWithoutImageData(t *testing.T) {
	var transcript Transcript
	transcript.AppendUser(agent.Content{
		{Kind: agent.ContentPartText, Text: "before "},
		{Kind: agent.ContentPartImage, Image: &agent.Image{MediaType: "image/png", Data: []byte("png")}},
		{Kind: agent.ContentPartText, Text: " after"},
	})
	encoded, err := json.Marshal(transcript.persisted())
	if err != nil {
		t.Fatal(err)
	}
	var decoded []Entry
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}

	content := restoreTranscript(decoded).entries[0].Content
	if len(content) != 3 || content[0].Text != "before " || content[1].Kind != agent.ContentPartImage || content[1].Image != nil || content[2].Text != " after" {
		t.Fatalf("content = %+v", content)
	}
}

func TestSyncCopiesChangedEntries(t *testing.T) {
	var transcript Transcript
	transcript.Apply(agent.Event{Kind: agent.EventToolStart, Call: agent.ToolCall{ID: "call", Name: "read"}})
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: "answer"})
	copied, changed := transcript.Sync(nil)
	if !changed || len(copied) != 2 {
		t.Fatalf("first sync changed = %v, entries = %+v", changed, copied)
	}
	if _, changed := transcript.Sync(copied); changed {
		t.Fatal("unchanged transcript reported a change")
	}

	transcript.Apply(agent.Event{Kind: agent.EventToolEnd, Call: agent.ToolCall{ID: "call", Name: "read"}, Result: agent.ToolResult{Tool: "read"}})
	transcript.Apply(agent.Event{Kind: agent.EventAssistantText, Text: " continues"})
	copied, changed = transcript.Sync(copied)
	if !changed || len(copied) != 2 || copied[0].Kind != EntryTool || copied[1].Text != "answer continues" {
		t.Fatalf("second sync changed = %v, entries = %+v", changed, copied)
	}
}

func TestFinishTurnForgetsExecutedToolsOfPreviousTurn(t *testing.T) {
	var transcript Transcript
	transcript.Apply(agent.Event{Kind: agent.EventToolExecute, Call: agent.ToolCall{ID: "call", Name: "write"}})
	transcript.FinishTurn(true, nil)
	afterTool := transcript.entries[len(transcript.entries)-1]
	if transcript.entries[0].Kind != EntryToolError || afterTool.Kind != EntryInfo {
		t.Fatalf("entries = %+v", transcript.entries)
	}

	transcript.FinishTurn(true, nil)
	if withoutTool := transcript.entries[len(transcript.entries)-1]; withoutTool.Text == afterTool.Text {
		t.Fatalf("second turn repeated the tool notice: %q", withoutTool.Text)
	}
}
