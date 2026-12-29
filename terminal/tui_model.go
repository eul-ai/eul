package terminal

import (
	"context"
	"slices"
	"strconv"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/subagent"
)

type activityKind uint8

const (
	activityReady activityKind = iota
	activityThinking
	activityResponding
	activityRetrying
	activityCompacting
	activityTool
	activityCanceling
	activityError
)

type activity struct {
	kind   activityKind
	detail string
}

func (a activity) animated() bool {
	switch a.kind {
	case activityReady, activityError:
		return false
	default:
		return true
	}
}

type tuiModel struct {
	session Session
	width   int
	height  int

	conversation  conversationView
	selection     textSelection
	editor        editor
	commands      []slashCommand
	commandPicker commandPicker
	filePicker    filePicker
	resumePicker  resumePicker
	permission    permissionPrompt

	running     bool
	interrupted bool
	activity    activity
	spinner     int

	model          string
	sessionID      string
	thinkingLevels []agent.ThinkingLevel
	contextWindow  int64
	contextTokens  int64
	providerUsage  backend.AccountUsage
	subagentStatus subagent.Status
}

func newTUIModel(width, height int, session Session, files fileSearcher) *tuiModel {
	info := session.Info()
	settings := session.Settings()
	thinkingLevels := info.Model.ThinkingLevels.SupportedLevels()
	if len(thinkingLevels) == 0 {
		thinkingLevels = agent.ThinkingLevels()
	}
	commands := availableCommands(info.Model.FastMode)

	model := &tuiModel{
		session:        session,
		width:          width,
		height:         height,
		conversation:   conversationView{following: true},
		editor:         newEditor(info.Draft, info.History),
		commands:       commands,
		commandPicker:  commandPicker{completions: commandCompletions(commands, info.Skills)},
		filePicker:     filePicker{searcher: files},
		model:          clip.SingleLine(settings.Models.Main, 120),
		sessionID:      clip.SingleLine(info.ID, 120),
		thinkingLevels: thinkingLevels,
		contextWindow:  info.Model.ContextWindow,
		contextTokens:  info.ContextTokens,
	}
	model.syncConversation()
	return model
}

func (m *tuiModel) syncConversation() {
	if entries, changed := m.session.Sync(m.conversation.entries); changed {
		m.conversation.setEntries(entries)
	}
}

func (m *tuiModel) appendEntry(kind session.EntryKind, text string) {
	m.session.Append(kind, text)
	m.syncConversation()
}

func (m *tuiModel) syncQueue() {
	m.conversation.setQueued(m.session.Queued())
}

func (m *tuiModel) applyAgentEvent(event agent.Event) {
	m.syncConversation()

	switch event.Kind {
	case agent.EventSteering:
		m.syncQueue()
		m.setActiveActivity(activity{kind: activityThinking})
	case agent.EventAssistantReasoning:
		m.setActiveActivity(activity{kind: activityThinking})
	case agent.EventAssistantText:
		m.setActiveActivity(activity{kind: activityResponding})
	case agent.EventCompactionStart:
		m.setActiveActivity(activity{kind: activityCompacting})
	case agent.EventCompactionEnd:
		m.contextTokens = 0
		m.setActiveActivity(activity{kind: activityThinking})
	case agent.EventContextUsage:
		m.contextTokens = event.Usage.TotalTokens
	case agent.EventGenerationRetry:
		m.setActiveActivity(activity{kind: activityRetrying, detail: "attempt " + strconv.Itoa(event.Attempt)})
	case agent.EventGoalContinuation:
		m.setActiveActivity(activity{kind: activityThinking})
	case agent.EventToolStart, agent.EventToolExecute:
		m.setActiveActivity(toolActivity(event.Call.Name))
	case agent.EventToolEnd:
		m.setActiveActivity(m.pendingToolActivity())
	}
}

func toolActivity(name string) activity {
	return activity{kind: activityTool, detail: clip.SingleLine(name, maxToolPresentationSummaryBytes)}
}

func (m *tuiModel) pendingToolActivity() activity {
	for _, entry := range slices.Backward(m.conversation.entries) {
		if entry.Kind == session.EntryToolPending {
			return toolActivity(entry.ToolName)
		}
	}
	return activity{kind: activityThinking}
}

func (m *tuiModel) setActiveActivity(next activity) {
	if m.activity.kind != activityCanceling {
		m.activity = next
	}
}

// restoreQueued puts prompts taken from the session's queue back into the
// editor, ahead of the current input.
func (m *tuiModel) restoreQueued(messages []agent.Content) {
	m.syncQueue()
	if len(messages) == 0 {
		return
	}

	m.editor.prepend(messages)
	m.clearInputPickers()
}

func (m *tuiModel) nextThinkingLevel() agent.ThinkingLevel {
	index := slices.Index(m.thinkingLevels, m.session.Settings().ThinkingLevel)
	return m.thinkingLevels[(index+1)%len(m.thinkingLevels)]
}

// followEditor updates the pickers after a change to the input.
func (m *tuiModel) followEditor(ctx context.Context, change editorChange) {
	switch change {
	case editorMoved, editorEdited:
		reopen := change == editorEdited
		m.commandPicker.refresh(&m.editor, m.running, reopen)
		m.filePicker.refresh(ctx, &m.editor, reopen)
	case editorReplaced:
		m.clearInputPickers()
	}
}

func (m *tuiModel) clearInput() {
	m.editor.clear()
	m.clearInputPickers()
}

func (m *tuiModel) clearInputPickers() {
	m.commandPicker.clear()
	m.filePicker.clear()
	m.resumePicker.clear()
}

func (m *tuiModel) visiblePicker() picker {
	switch {
	case m.permission.active() || maximumPickerHeight(m.height) == 0:
		return nil
	case m.resumePicker.active:
		return &m.resumePicker
	case m.commandPicker.active:
		return &m.commandPicker
	case m.filePicker.active:
		return &m.filePicker
	default:
		return nil
	}
}

func (m *tuiModel) beginTurn(kind activityKind) {
	m.running = true
	m.interrupted = false
	m.activity = activity{kind: kind}
	m.commandPicker.refreshAvailability(&m.editor, m.running)
	m.syncConversation()
}

// finishTurn follows the session, which may already run a turn sent after
// the one that settled.
func (m *tuiModel) finishTurn(runErr error) {
	m.running = m.session.Running()
	m.interrupted = false
	m.commandPicker.refreshAvailability(&m.editor, m.running)
	m.syncConversation()

	switch {
	case m.running:
		m.activity = activity{kind: activityThinking}
	case runErr != nil:
		m.activity = activity{kind: activityError, detail: clip.SingleLine(runErr.Error(), 500)}
	default:
		m.activity = activity{kind: activityReady}
	}
}
