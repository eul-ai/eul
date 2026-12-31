package tool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/sandbox"
)

const editToolName = "edit"

var editToolDefinition = agent.ToolDefinition{
	Name:        editToolName,
	Description: "Edit a file by replacing one or all exact text matches.",
	Parameters: strictObject(
		field("path", "string", "Relative or absolute file path."),
		field("old_text", "string", "Exact nonempty text to replace."),
		field("new_text", "string", "Replacement text; empty deletes matches."),
		field("all", "boolean", "Replace all matches; false requires exactly one."),
	),
}

// fileEditor changes files, asking first for those outside the sandbox.
type fileEditor struct {
	workspace workspace
	policy    sandbox.Policy
}

type editArguments struct {
	Path    string  `json:"path"`
	OldText *string `json:"old_text"`
	NewText *string `json:"new_text"`
	All     bool    `json:"all"`
}

func NewEdit(cwd string, policy sandbox.Policy) agent.Tool {
	editor := fileEditor{workspace: newWorkspace(cwd), policy: policy}
	return spec[editArguments]{
		definition: editToolDefinition,
		present: func(args editArguments) agent.ToolPresentation {
			return editPresentation(args.Path)
		},
		run: editor.edit,
	}
}

func editPresentation(path string) agent.ToolPresentation {
	return agent.ToolPresentation{Arguments: displayToolArgument(path)}
}

func (e fileEditor) edit(ctx context.Context, args editArguments, _ agent.ToolRun) (agent.ToolResult, error) {
	if args.OldText == nil || *args.OldText == "" {
		return agent.ToolResult{}, errors.New("old_text is required and must be nonempty")
	}
	if args.NewText == nil {
		return agent.ToolResult{}, errors.New("new_text is required and must be a string")
	}

	requestedPath, err := e.workspace.resolve(args.Path)
	if err != nil {
		return agent.ToolResult{}, err
	}
	if _, err := os.Stat(requestedPath); err != nil {
		return agent.ToolResult{}, err
	}
	folder, name, err := e.policy.OpenFolder(ctx, requestedPath)
	if err != nil {
		return agent.ToolResult{}, err
	}
	defer folder.Close()

	fileMutation.Lock()
	defer fileMutation.Unlock()

	snapshot, err := loadText(folder, name)
	if err != nil {
		return agent.ToolResult{}, fmt.Errorf("%s: %w", e.workspace.display(requestedPath), err)
	}
	original := snapshot.data

	oldBytes := []byte(*args.OldText)
	newBytes := []byte(*args.NewText)
	starts := matchStarts(original, oldBytes)
	if len(starts) == 0 {
		return agent.ToolResult{}, fmt.Errorf("old_text was not found in %s", e.workspace.display(requestedPath))
	}
	if len(starts) > 1 && !args.All {
		return agent.ToolResult{}, fmt.Errorf("old_text occurs %d times in %s; expected exactly once when all is false", len(starts), e.workspace.display(requestedPath))
	}
	if *args.OldText == *args.NewText {
		return successResult(fmt.Sprintf("no changes needed in %s", escapeOutputName(e.workspace.display(requestedPath)))), nil
	}

	replacement := bytes.ReplaceAll(original, oldBytes, newBytes)
	if err := ctx.Err(); err != nil {
		return agent.ToolResult{}, err
	}
	if err := replaceText(folder, name, replacement, snapshot.mode); err != nil {
		return agent.ToolResult{}, err
	}
	presentation := editPresentation(args.Path)
	presentation.Diff = buildFileDiff(original, replacement, starts, len(oldBytes), len(newBytes))
	return presentedResult(fmt.Sprintf("replaced text in %s", escapeOutputName(e.workspace.display(requestedPath))), presentation), nil
}

func matchStarts(data, pattern []byte) []int {
	var starts []int
	for offset := 0; ; {
		index := bytes.Index(data[offset:], pattern)
		if index < 0 {
			return starts
		}
		starts = append(starts, offset+index)
		offset += index + len(pattern)
	}
}
