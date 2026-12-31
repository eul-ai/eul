package tool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/atomicfile"
	"github.com/eul-ai/eul/sandbox"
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

func NewWrite(cwd string, policy sandbox.Policy) agent.Tool {
	editor := fileEditor{workspace: newWorkspace(cwd), policy: policy}
	return spec[writeArguments]{
		definition: writeToolDefinition,
		present:    presentWrite,
		run:        editor.write,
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

func (e fileEditor) write(ctx context.Context, args writeArguments, _ agent.ToolRun) (agent.ToolResult, error) {
	if args.Content == nil {
		return agent.ToolResult{}, errors.New("content is required and must be a string")
	}

	path, err := e.workspace.resolve(args.Path)
	if err != nil {
		return agent.ToolResult{}, err
	}
	info, err := os.Stat(path)
	switch {
	case err == nil && !info.Mode().IsRegular():
		return agent.ToolResult{}, fmt.Errorf("%s is not a regular file", e.workspace.display(path))
	case err != nil && !os.IsNotExist(err):
		return agent.ToolResult{}, err
	}
	folder, name, err := e.policy.OpenFolder(ctx, path)
	if err != nil {
		return agent.ToolResult{}, err
	}
	defer folder.Close()

	fileMutation.Lock()
	defer fileMutation.Unlock()

	if err := ctx.Err(); err != nil {
		return agent.ToolResult{}, err
	}
	if err := writeFile(folder, name, []byte(*args.Content)); err != nil {
		return agent.ToolResult{}, err
	}
	return successResult(fmt.Sprintf("wrote %d bytes to %s", len(*args.Content), escapeOutputName(e.workspace.display(path)))), nil
}

// writeFile replaces an existing file instead of changing it in place, because
// the file may have hard links outside the folder.
func writeFile(folder *os.Root, name string, content []byte) error {
	info, err := folder.Stat(name)
	switch {
	case err == nil:
		return atomicfile.WriteIn(folder, name, content, info.Mode())
	case !os.IsNotExist(err):
		return err
	}

	if err := folder.MkdirAll(filepath.Dir(name), 0o777); err != nil {
		return err
	}
	return folder.WriteFile(name, content, 0o666)
}
