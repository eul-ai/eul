package terminal

import (
	"context"
	"io"
	"slices"
	"sync"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/filesearch"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/subagent"
	"github.com/eul-ai/eul/terminal/clipboard"
)

type tuiController struct {
	model              *tuiModel
	renderer           *tuiRenderer
	output             io.Writer
	usageResults       chan providerUsageMessage
	usageLoading       bool
	usageLoads         sync.WaitGroup
	readClipboardImage func(context.Context) (agent.Image, error)
	clipboardImages    chan clipboardImage
	clipboardRequests  map[uint64]context.CancelFunc
	nextClipboardID    uint64
	exitAfterTurn      bool
	exitAfterTurnErr   error
	outcome            RunOutcome
	dirty              bool
	forceRedraw        bool
}

func newTUIController(model *tuiModel, output io.Writer) *tuiController {
	c := &tuiController{
		model:              model,
		renderer:           &tuiRenderer{},
		output:             output,
		usageResults:       make(chan providerUsageMessage, 1),
		readClipboardImage: clipboard.ReadImage,
		clipboardImages:    make(chan clipboardImage, maxAttachedImages),
		clipboardRequests:  make(map[uint64]context.CancelFunc),
		dirty:              true,
	}
	c.shareDraft()
	return c
}

func (c *tuiController) handleParentCanceled(parentErr error) (bool, error) {
	if !c.model.running {
		if err := c.saveDraft(); err != nil {
			return false, err
		}
		return true, parentErr
	}

	c.exitAfterTurn = true
	c.exitAfterTurnErr = parentErr
	c.cancelTurn()
	return false, nil
}

// interrupt cancels the running turn, or ends the program between turns.
func (c *tuiController) interrupt() error {
	switch {
	case !c.model.running:
		if err := c.saveDraft(); err != nil {
			return err
		}
		return ErrInterrupted
	case !c.model.interrupted:
		c.model.interrupted = true
		c.cancelTurn()
	}
	return nil
}

func (c *tuiController) cancelTurn() {
	c.restoreQueued(c.model.session.Interrupt())
	c.model.permission.follow(c.model.session.Permissions())
	c.model.activity = activity{kind: activityCanceling}
	c.dirty = true
}

func (c *tuiController) send(content agent.Content) error {
	started, err := c.model.session.Send(content)
	switch {
	case err != nil:
		return err
	case started:
		c.model.beginTurn(activityThinking)
	default:
		c.model.syncConversation()
		c.model.syncQueue()
	}
	return nil
}

func (c *tuiController) restoreQueued(messages []agent.Content) {
	c.model.restoreQueued(messages)
	c.shareDraft()
}

// shareDraft gives the session the input to include when it saves.
func (c *tuiController) shareDraft() {
	c.model.session.SetDraft(c.model.editor.draft())
}

func (c *tuiController) saveDraft() error {
	return c.model.session.SaveDraft(c.model.editor.draft())
}

// saveWhenIdle leaves saving to the turn while one is running.
func (c *tuiController) saveWhenIdle() error {
	if c.model.running {
		return nil
	}
	return c.saveDraft()
}

func (c *tuiController) resize(width, height int) {
	c.model.width = width
	c.model.height = height
	c.model.selection = textSelection{}
	c.dirty = true
}

func (c *tuiController) handleUpdate(ctx context.Context, update session.Update) (bool, error) {
	switch update.Kind {
	case session.UpdateEvent:
		c.model.applyAgentEvent(update.Event)
	case session.UpdateDelivered:
		c.model.syncConversation()
		c.model.syncQueue()
		c.model.setActiveActivity(activity{kind: activityThinking})
	case session.UpdateSubagents:
		c.model.subagentStatus = sanitizeSubagentStatus(update.Subagents)
	case session.UpdatePermissions:
		c.model.permission.follow(c.model.session.Permissions())
	case session.UpdateSettled:
		return c.handleSettled(ctx, update.Err)
	}

	c.dirty = true
	return false, nil
}

func (c *tuiController) handleSettled(ctx context.Context, runErr error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return true, err
	}
	if c.exitAfterTurn {
		return true, c.exitAfterTurnErr
	}

	c.restoreQueued(c.model.session.TakeQueued())
	c.model.finishTurn(runErr)
	c.requestUsage(ctx)
	c.dirty = true
	return false, nil
}

func (c *tuiController) requestUsage(ctx context.Context) {
	if c.usageLoading {
		return
	}

	c.usageLoading = true
	load, results := c.model.session.Usage, c.usageResults
	c.usageLoads.Go(func() {
		loadContext, cancel := context.WithTimeout(ctx, providerUsageTimeout)
		defer cancel()
		usage, err := load(loadContext)
		results <- providerUsageMessage{usage: usage, err: err}
	})
}

func (c *tuiController) handleProviderUsage(message providerUsageMessage) {
	c.usageLoading = false
	if message.err == nil {
		c.model.providerUsage = message.usage
	}
	c.dirty = true
}

func sanitizeSubagentStatus(status subagent.Status) subagent.Status {
	sanitized := subagent.Status{
		Active:             make([]subagent.JobStatus, 0, len(status.Active)),
		PendingCompletions: make([]subagent.Completion, 0, len(status.PendingCompletions)),
	}
	for _, job := range status.Active {
		job.ID = clip.SingleLine(job.ID, 120)
		job.Description = clip.SingleLine(job.Description, 120)
		sanitized.Active = append(sanitized.Active, job)
	}
	for _, completion := range status.PendingCompletions {
		completion.SubagentID = clip.SingleLine(completion.SubagentID, 120)
		completion.Description = clip.SingleLine(completion.Description, 120)
		sanitized.PendingCompletions = append(sanitized.PendingCompletions, completion)
	}
	return sanitized
}

func (c *tuiController) handleFileSearch(result filesearch.Result) {
	if c.model.filePicker.show(result) {
		c.dirty = true
	}
}

func (c *tuiController) handleSpinner() {
	if (!c.model.activity.animated() || c.model.permission.active()) && len(c.model.subagentStatus.Active) == 0 {
		return
	}
	c.model.spinner++
	c.dirty = true
}

func (c *tuiController) handleUsageClock(ctx context.Context) {
	if c.model.running {
		c.requestUsage(ctx)
	}
	if slices.ContainsFunc(c.model.providerUsage.Windows, func(window backend.UsageWindow) bool { return !window.ResetsAt.IsZero() }) {
		c.dirty = true
	}
}

func (c *tuiController) render() error {
	if !c.dirty {
		return nil
	}

	output, frame := c.renderer.renderPending(c.model, c.forceRedraw)
	if output != "" {
		if err := writeOutput(c.output, "%s", output); err != nil {
			return err
		}
	}
	c.renderer.commit(frame)
	c.dirty = false
	c.forceRedraw = false
	return nil
}
