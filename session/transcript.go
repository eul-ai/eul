package session

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/clip"
)

const (
	maxErrorBytes       = 500
	maxDescriptionBytes = 120
)

type EntryKind string

const (
	EntryUser        EntryKind = "user"
	EntryAssistant   EntryKind = "assistant"
	EntryReasoning   EntryKind = "reasoning"
	EntryToolPending EntryKind = "tool_pending"
	EntryTool        EntryKind = "tool"
	EntryToolError   EntryKind = "tool_error"
	EntryContext     EntryKind = "context"
	EntryError       EntryKind = "error"
	EntryInfo        EntryKind = "info"
	EntryNotice      EntryKind = "notice"
)

type Entry struct {
	Kind          EntryKind              `json:"kind"`
	Text          string                 `json:"text,omitempty"`
	Content       agent.Content          `json:"content,omitempty"`
	Call          agent.ToolCall         `json:"call,omitzero"`
	Tool          agent.ToolPresentation `json:"tool,omitzero"`
	ReviewElapsed time.Duration          `json:"review_elapsed,omitempty"`
	AutoApproved  bool                   `json:"auto_approved,omitempty"`
}

type Transcript struct {
	entries      []Entry
	synced       int
	stream       strings.Builder
	streamKind   EntryKind
	streamIndex  int
	executedTool bool
}

func restoreTranscript(entries []Entry) Transcript {
	entries = slices.Clone(entries)
	for index := range entries {
		if entries[index].Kind == EntryToolPending {
			entries[index].Kind = EntryToolError
			entries[index].Tool.Outcome = "interrupted"
		}
	}
	return Transcript{entries: entries}
}

// Sync brings a copy of the entries up to date with the transcript. It
// copies only the entries changed since the previous call, so it serves a
// single copy.
func (t *Transcript) Sync(entries []Entry) ([]Entry, bool) {
	if t.synced == len(t.entries) {
		return entries, false
	}
	entries = append(entries[:t.synced], t.entries[t.synced:]...)
	t.synced = len(t.entries)
	return entries, true
}

func (t *Transcript) changed(index int) {
	t.synced = min(t.synced, index)
}

func (t *Transcript) persisted() []Entry {
	return slices.DeleteFunc(slices.Clone(t.entries), func(entry Entry) bool {
		return entry.Kind == EntryNotice
	})
}

func (t *Transcript) Apply(event agent.Event) {
	switch event.Kind {
	case agent.EventAssistantReasoning:
		t.appendStream(EntryReasoning, event.Text)
	case agent.EventAssistantText:
		t.appendStream(EntryAssistant, event.Text)
	case agent.EventCompactionEnd:
		t.Append(EntryContext, "Context compacted")
	case agent.EventGoalContinuation:
		t.Append(EntryInfo, "Goal continuing")
	case agent.EventToolStart:
		t.startTool(event.Call, event.Presentation)
	case agent.EventToolUpdate:
		t.updateTool(event.Call, event.Presentation)
	case agent.EventToolExecute:
		t.executedTool = true
		t.executeTool(event.Call, event.Presentation)
	case agent.EventToolEnd:
		t.finishTool(event.Call, event.Presentation, event.Result)
	}
}

func (t *Transcript) Append(kind EntryKind, text string) {
	t.stream.Reset()
	t.entries = append(t.entries, Entry{Kind: kind, Text: text})
}

func (t *Transcript) AppendUser(content agent.Content) {
	t.stream.Reset()
	parts := make(agent.Content, len(content))
	for index, part := range content {
		parts[index] = agent.ContentPart{Kind: part.Kind, Text: part.Text}
	}
	t.entries = append(t.entries, Entry{Kind: EntryUser, Text: parts.Text(), Content: parts})
}

func (t *Transcript) FinishTurn(interrupted bool, err error) {
	t.stream.Reset()
	executedTool := t.executedTool
	t.executedTool = false

	switch {
	case interrupted:
		t.finishPendingTools("canceled")
		if executedTool {
			t.Append(EntryInfo, "Interrupted; tool side effects may remain")
			return
		}
		t.Append(EntryInfo, "Interrupted")
	case err != nil:
		t.finishPendingTools("failed")
		t.Append(EntryError, clip.SingleLine(err.Error(), maxErrorBytes))
		if executedTool {
			t.Append(EntryInfo, "Tool turn interrupted; tool side effects may remain")
		}
	}
}

func (t *Transcript) appendStream(kind EntryKind, text string) {
	if text == "" {
		return
	}

	if t.stream.Len() > 0 && t.streamKind == kind {
		t.stream.WriteString(text)
		t.entries[t.streamIndex].Text = t.stream.String()
		t.changed(t.streamIndex)
		return
	}

	if strings.TrimSpace(text) == "" {
		return
	}
	t.stream.Reset()
	t.stream.WriteString(text)
	t.entries = append(t.entries, Entry{Kind: kind, Text: t.stream.String()})
	t.streamKind = kind
	t.streamIndex = len(t.entries) - 1
}

func (t *Transcript) startTool(call agent.ToolCall, presentation agent.ToolPresentation) {
	t.stream.Reset()
	t.entries = append(t.entries, Entry{
		Kind: EntryToolPending,
		Call: agent.ToolCall{ID: call.ID, Name: call.Name},
		Tool: presentation,
	})
}

func (t *Transcript) updateTool(call agent.ToolCall, presentation agent.ToolPresentation) {
	index := t.toolIndex(call.ID)
	if index < 0 {
		t.startTool(call, presentation)
		return
	}
	t.entries[index].Tool = presentation
	t.changed(index)
}

func (t *Transcript) executeTool(call agent.ToolCall, presentation agent.ToolPresentation) {
	t.updateTool(call, presentation)
	if json.Valid(call.Arguments) {
		t.entries[t.toolIndex(call.ID)].Call = call
	}
}

func (t *Transcript) recordReview(callID string, elapsed time.Duration, approved bool) {
	if index := t.toolIndex(callID); index >= 0 {
		entry := &t.entries[index]
		entry.ReviewElapsed += elapsed
		entry.AutoApproved = entry.AutoApproved || approved
		t.changed(index)
	}
}

func (t *Transcript) finishTool(call agent.ToolCall, presentation agent.ToolPresentation, result agent.ToolResult) {
	kind := EntryTool
	if result.IsError {
		kind = EntryToolError
	}
	index := t.toolIndex(call.ID)
	if index < 0 {
		t.startTool(call, presentation)
		index = len(t.entries) - 1
	}

	presentation.Outcome = toolResultOutcome(result, presentation)
	t.entries[index].Kind = kind
	t.entries[index].Tool = presentation
	t.changed(index)
}

// addFinishedJob keeps the current stream going, because jobs also finish while
// an answer arrives.
func (t *Transcript) addFinishedJob(completion background.Completion) {
	if t.toolIndex(completion.ID) >= 0 {
		return
	}

	kind := EntryToolError
	if completion.Status == background.StateComplete {
		kind = EntryTool
	}
	t.entries = append(t.entries, Entry{
		Kind: kind,
		Call: agent.ToolCall{ID: completion.ID, Name: completion.ID},
		Tool: agent.ToolPresentation{
			Arguments: clip.SingleLine(completion.Description, maxDescriptionBytes),
			Outcome:   string(completion.Status),
			Elapsed:   completion.Finished.Sub(completion.Started),
		},
	})
}

func (t *Transcript) toolIndex(callID string) int {
	for index := len(t.entries) - 1; index >= 0; index-- {
		switch t.entries[index].Kind {
		case EntryToolPending, EntryTool, EntryToolError:
			if t.entries[index].Call.ID == callID {
				return index
			}
		}
	}
	return -1
}

func (t *Transcript) finishPendingTools(outcome string) {
	for index := range t.entries {
		if t.entries[index].Kind != EntryToolPending {
			continue
		}
		t.entries[index].Kind = EntryToolError
		t.entries[index].Tool.Outcome = outcome
		t.changed(index)
	}
}

func description(entries []Entry) string {
	for _, entry := range entries {
		if entry.Kind != EntryUser {
			continue
		}
		prompt := strings.TrimSpace(entry.Text)
		if prompt == "" && entry.Content.HasImage() {
			return "Image attachment"
		}
		if prompt == "" {
			continue
		}
		lines := strings.Split(prompt, "\n")
		readable := max(0, slices.IndexFunc(lines, hasWord))
		return clip.SingleLine(lines[readable], maxDescriptionBytes)
	}
	return ""
}

func hasWord(line string) bool {
	return strings.ContainsFunc(line, func(character rune) bool {
		return unicode.IsLetter(character) || unicode.IsDigit(character)
	})
}

// toolResultOutcome is empty for a success that needs no remark. An error
// without a presentation of its own is described by its output.
func toolResultOutcome(result agent.ToolResult, presentation agent.ToolPresentation) string {
	if !result.IsError || result.Presentation != nil && presentation.Outcome != "" {
		return presentation.Outcome
	}
	detail, _, _ := strings.Cut(result.Output, "\n")
	if detail == "" {
		return "failed"
	}
	return detail
}
