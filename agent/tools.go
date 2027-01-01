package agent

import (
	"context"
	"encoding/json"
	"slices"
	"time"
)

type ToolDefinition struct {
	Name        string
	Description string
	// Parameters is the JSON Schema of the arguments.
	Parameters json.RawMessage
}

type ToolDiffLineKind uint8

// Values are persisted in terminal checkpoints and must remain stable.
const (
	ToolDiffLineContext ToolDiffLineKind = 0
	ToolDiffLineAdded   ToolDiffLineKind = 1
	ToolDiffLineRemoved ToolDiffLineKind = 2
	ToolDiffLineOmitted ToolDiffLineKind = 3
)

type ToolDiffLine struct {
	Kind    ToolDiffLineKind `json:"kind"`
	OldLine int              `json:"old_line"`
	NewLine int              `json:"new_line"`
	Text    string           `json:"text"`
}

type ToolPresentation struct {
	// Label says what the call does in the words of the model, if it gave any.
	Label     string         `json:"label,omitempty"`
	Arguments string         `json:"arguments"`
	Lines     []string       `json:"lines"`
	Diff      []ToolDiffLine `json:"diff"`
	Outcome   string         `json:"outcome"`
	TailLines int            `json:"tail_lines"`
	Elapsed   time.Duration  `json:"elapsed"`
}

func (presentation ToolPresentation) Equal(other ToolPresentation) bool {
	return presentation.Label == other.Label &&
		presentation.Arguments == other.Arguments &&
		presentation.Outcome == other.Outcome &&
		presentation.TailLines == other.TailLines &&
		presentation.Elapsed == other.Elapsed &&
		slices.Equal(presentation.Lines, other.Lines) &&
		slices.Equal(presentation.Diff, other.Diff)
}

type ToolResult struct {
	CallID       string
	Tool         string
	Output       string
	IsError      bool
	Presentation *ToolPresentation
}

// ToolRun is one execution of a tool.
type ToolRun struct {
	Arguments json.RawMessage
	// Update shows the progress of the run. It may be called concurrently until
	// Execute returns.
	Update func(ToolPresentation)
	// Steered is closed when the user sends input that waits for the run to end.
	Steered <-chan struct{}
}

type callIDKey struct{}

// CallID returns the ID of the tool call that ctx was passed to.
func CallID(ctx context.Context) string {
	id, _ := ctx.Value(callIDKey{}).(string)
	return id
}

// Tool is a tool the model can call. Execute may be called concurrently for
// calls from the same provider response. An error from Execute is reported to
// the model as an error result, unless the context is done, which ends the turn.
type Tool interface {
	Definition() ToolDefinition
	Presentation(rawArguments string) ToolPresentation
	Execute(context.Context, ToolRun) (ToolResult, error)
}
