package tool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/eul-ai/eul/agent"
)

const writeToolName = "write"

var writeToolDefinition = agent.ToolDefinition{
	Name:        writeToolName,
	Description: "Create or overwrite a file, creating parent directories.",
	Parameters: strictObject(
		field("path", "string", "Relative or absolute file path."),
		field("content", "string", "Complete file content."),
	),
}

type writeArguments struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

func NewWrite(cwd string) agent.Tool {
	return spec[writeArguments]{
		definition: writeToolDefinition,
		present:    presentWrite,
		run:        newWorkspace(cwd).write,
	}
}

func presentWrite(args writeArguments) agent.ToolPresentation {
	presentation := agent.ToolPresentation{Arguments: displayToolArgument(args.Path)}
	if args.Content != nil {
		presentation.Outcome = lineCount(*args.Content)
	}
	return presentation
}

func lineCount(content string) string {
	count := strings.Count(content, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		count++
	}
	if count == 1 {
		return "1 line"
	}
	return fmt.Sprintf("%d lines", count)
}

func (w workspace) write(ctx context.Context, args writeArguments, _ agent.ToolRun) (agent.ToolResult, error) {
	if args.Content == nil {
		return agent.ToolResult{}, errors.New("content is required and must be a string")
	}

	path, err := w.resolve(args.Path)
	if err != nil {
		return agent.ToolResult{}, err
	}

	fileMutation.Lock()
	defer fileMutation.Unlock()

	info, statErr := os.Stat(path)
	if statErr == nil && !info.Mode().IsRegular() {
		return agent.ToolResult{}, fmt.Errorf("%s is not a regular file", w.display(path))
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		return agent.ToolResult{}, statErr
	}
	if os.IsNotExist(statErr) {
		linkInfo, linkErr := os.Lstat(path)
		if linkErr == nil && linkInfo.Mode()&os.ModeSymlink != 0 {
			return agent.ToolResult{}, fmt.Errorf("%s is a dangling symlink", w.display(path))
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return agent.ToolResult{}, err
	}

	if err := ctx.Err(); err != nil {
		return agent.ToolResult{}, err
	}

	if err := os.WriteFile(path, []byte(*args.Content), 0o666); err != nil {
		return agent.ToolResult{}, err
	}

	return successResult(fmt.Sprintf("wrote %d bytes to %s", len(*args.Content), escapeOutputName(w.display(path)))), nil
}
