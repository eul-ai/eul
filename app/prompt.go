package app

import (
	"html"
	"path/filepath"
	"strings"

	"github.com/eul-ai/eul/skill"
)

const (
	mainAgentInstructions  = "You are a coding agent. Use the available tools to inspect and modify code. Be concise and report results clearly."
	childAgentInstructions = "You are a research subagent of a coding agent. Use the available tools to investigate your task, but leave the project and system as you found them; the main agent makes any changes. Your final response is your report. Be concise and report findings clearly."
	toolInstructions       = "Independent tool calls may run concurrently; separate dependent calls."
)

func systemPrompt(agentInstructions string, config resolvedConfig) string {
	var prompt strings.Builder
	prompt.WriteString(agentInstructions + "\n\n" + toolInstructions + "\n")
	if config.projectInstructions != "" {
		prompt.WriteString("\n<project_instructions path=\"")
		prompt.WriteString(html.EscapeString(filepath.ToSlash(filepath.Join(config.WorkingDirectory, "AGENTS.md"))))
		prompt.WriteString("\">\n")
		prompt.WriteString(strings.TrimSuffix(config.projectInstructions, "\n"))
		prompt.WriteString("\n</project_instructions>\n")
	}
	if section := skill.PromptSection(config.skills); section != "" {
		prompt.WriteString("\n" + section + "\n")
	}
	prompt.WriteString("\nCurrent working directory: ")
	prompt.WriteString(filepath.ToSlash(config.WorkingDirectory))
	return prompt.String()
}
