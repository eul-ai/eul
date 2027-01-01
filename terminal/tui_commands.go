package terminal

import (
	"slices"
	"strings"
	"unicode"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/skill"
)

const skillCommand = "/skill:"

type slashCommand struct {
	name        string
	usage       string
	description string
	duringRun   bool
	run         func(c *tuiController, arg string) (exit bool, err error)
}

var slashCommands = []slashCommand{
	{name: "/help", usage: "/help", description: "show this help", duringRun: true, run: (*tuiController).showHelp},
	{name: "/resume", usage: "/resume", description: "resume a saved session", run: (*tuiController).openResume},
	{name: "/new", usage: "/new", description: "start a new session", run: (*tuiController).startNewSession},
	{name: "/compact", usage: "/compact", description: "compact the conversation context", run: (*tuiController).compact},
	{name: "/config", usage: "/config", description: "choose the provider, API key and model for a new session", run: (*tuiController).openSetup},
	{name: "/fast", usage: "/fast", description: "toggle fast inference mode", duringRun: true, run: (*tuiController).toggleFastMode},
	{name: "/auto", usage: "/auto", description: "toggle auto mode, which asks only when a review does not allow access", duringRun: true, run: (*tuiController).toggleAutoMode},
	{name: "/exit", usage: "/exit", description: "exit eul", run: (*tuiController).exit},
	{name: "/goal", usage: "/goal [objective|clear]", description: "show, set or clear the active goal", duringRun: true, run: (*tuiController).goal},
	{name: skillCommand, usage: "/skill:<name>", description: "load a skill", run: (*tuiController).loadSkill},
}

func (command slashCommand) acceptsArgument() bool {
	return command.usage != command.name
}

func availableCommands(info session.Info) []slashCommand {
	return slices.DeleteFunc(slices.Clone(slashCommands), func(command slashCommand) bool {
		return command.name == "/fast" && !info.Model.FastMode || command.name == "/auto" && !info.Sandboxed
	})
}

func commandCompletions(commands []slashCommand, skills []skill.Skill) []commandCompletion {
	completions := make([]commandCompletion, 0, len(commands)+len(skills))
	for _, command := range commands {
		if command.name != skillCommand {
			completions = append(completions, commandCompletion{
				text:               command.name,
				description:        command.description,
				availableDuringRun: command.duringRun,
			})
			continue
		}
		for _, skill := range skills {
			if !invokableSkillName(skill.Name) {
				continue
			}
			completions = append(completions, commandCompletion{
				text:        skillCommand + skill.Name,
				description: clip.SingleLine(skill.Description, 200),
			})
		}
	}
	return completions
}

func invokableSkillName(name string) bool {
	return name != "" && strings.IndexFunc(name, func(character rune) bool {
		return unicode.IsSpace(character) || unicode.IsControl(character)
	}) < 0
}

func commandHelpText(commands []slashCommand) string {
	const usageWidth = 24

	var help strings.Builder
	help.WriteString("Commands:")
	for _, command := range commands {
		help.WriteString("\n  ")
		help.WriteString(command.usage)
		help.WriteString(strings.Repeat(" ", max(1, usageWidth-len(command.usage))))
		help.WriteString(command.description)
	}
	return help.String()
}

func findCommand(commands []slashCommand, input string) (slashCommand, string, bool) {
	name, arg := input, ""
	if index := strings.IndexFunc(input, unicode.IsSpace); index >= 0 {
		name, arg = input[:index], strings.TrimSpace(input[index:])
	}
	for _, command := range commands {
		switch {
		case command.name == skillCommand && strings.HasPrefix(input, skillCommand):
			return command, input, true
		case command.name == name && (arg == "" || command.acceptsArgument()):
			return command, arg, true
		}
	}
	return slashCommand{}, "", false
}

func (c *tuiController) showHelp(string) (bool, error) {
	c.model.appendEntry(session.EntryInfo, commandHelpText(c.model.commands))
	return false, nil
}

func (c *tuiController) openResume(string) (bool, error) {
	summaries, err := c.model.session.Sessions()
	if err != nil {
		setInputError(c.model, err)
		return false, nil
	}
	c.model.clearInputPickers()
	c.model.resumePicker.open(summaries)
	return false, nil
}

func (c *tuiController) startNewSession(string) (bool, error) {
	c.outcome = RunOutcome{Action: RunNewSession}
	return true, nil
}

func (c *tuiController) openSetup(string) (bool, error) {
	setup, err := c.loadSetup()
	if err != nil {
		setInputError(c.model, err)
		return false, nil
	}
	c.setup = newSetupScreen(setup, nil)
	c.model.selection = textSelection{}
	return false, nil
}

func (c *tuiController) compact(string) (bool, error) {
	if err := c.model.session.Compact(); err != nil {
		return false, err
	}
	c.model.beginTurn(activityCompacting)
	return false, nil
}

func (c *tuiController) toggleFastMode(string) (bool, error) {
	enabled := !c.model.session.Settings().FastMode
	c.model.session.SetFastMode(enabled)
	state := "off"
	if enabled {
		state = "on"
	}
	c.model.appendEntry(session.EntryInfo, "Fast mode "+state)
	return false, nil
}

func (c *tuiController) toggleAutoMode(string) (bool, error) {
	enabled := !c.model.session.AutoMode()
	if err := c.model.session.SetAutoMode(enabled); err != nil {
		setInputError(c.model, err)
		return false, nil
	}
	state := "off"
	if enabled {
		state = "on"
	}
	c.model.appendEntry(session.EntryInfo, "Auto mode "+state)
	return false, nil
}

func (c *tuiController) exit(string) (bool, error) {
	return true, nil
}

func (c *tuiController) goal(objective string) (bool, error) {
	switch objective {
	case "":
		c.showGoal()
		return false, nil
	case "clear":
		c.clearGoal()
		return false, nil
	}

	if err := c.model.session.SetGoal(objective); err != nil {
		setInputError(c.model, err)
		return false, nil
	}
	if c.model.running {
		c.model.appendEntry(session.EntryInfo, "Goal set: "+objective)
		return false, nil
	}
	return false, c.send(agent.TextContent(objective))
}

func (c *tuiController) showGoal() {
	goal, ok := c.model.session.Goal()
	switch {
	case !ok:
		c.model.appendEntry(session.EntryInfo, "No goal is set")
	case goal.Status == agent.GoalComplete:
		c.model.appendEntry(session.EntryInfo, "Goal complete: "+goal.Objective)
	case goal.Status == agent.GoalBlocked:
		c.model.appendEntry(session.EntryInfo, "Goal blocked: "+goal.Objective)
	default:
		c.model.appendEntry(session.EntryInfo, "Goal: "+goal.Objective)
	}
}

func (c *tuiController) clearGoal() {
	_, hadGoal := c.model.session.Goal()
	c.model.session.ClearGoal()
	if hadGoal {
		c.model.appendEntry(session.EntryInfo, "Goal cleared")
		return
	}
	c.model.appendEntry(session.EntryInfo, "No goal is set")
}

func (c *tuiController) loadSkill(prompt string) (bool, error) {
	return false, c.send(agent.TextContent(prompt))
}
