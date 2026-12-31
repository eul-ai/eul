package app

import (
	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/background"
	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/tool"
)

type toolAccess uint8

const (
	fullToolAccess toolAccess = iota
	subagentToolAccess
)

func buildToolset(
	cwd string,
	access toolAccess,
	policy sandbox.Policy,
	jobs *background.Manager,
	additional ...agent.Tool,
) []agent.Tool {
	tools := []agent.Tool{tool.NewRead(cwd), tool.NewBash(cwd, policy, jobs)}
	if access == fullToolAccess {
		tools = append(tools, tool.NewWrite(cwd, policy), tool.NewEdit(cwd, policy))
	}
	return append(tools, additional...)
}
