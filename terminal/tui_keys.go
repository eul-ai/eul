package terminal

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/eul-ai/eul/agent"
	"github.com/eul-ai/eul/clip"
	"github.com/eul-ai/eul/session"
	"github.com/eul-ai/eul/terminal/keys"
)

func (c *tuiController) handleKey(ctx context.Context, key keys.Event) (bool, error) {
	if key.Code == keys.MouseInput {
		c.mouse = key.Mouse
		if key.Mouse.Kind == keys.MouseMove {
			return false, c.updatePointer()
		}
	}

	c.dirty = true
	defer c.shareDraft()

	exit, err := c.dispatchKey(ctx, key)
	if err != nil {
		return false, err
	}
	c.cancelRemovedImages()

	switch {
	case !exit:
		return false, nil
	case !c.model.running:
		return true, ctx.Err()
	case !c.exitAfterTurn:
		c.exitAfterTurn = true
		c.cancelTurn()
	}
	return false, nil
}

func (c *tuiController) dispatchKey(ctx context.Context, key keys.Event) (bool, error) {
	model := c.model
	if c.setup != nil && key.Code != keys.EOF && !key.Fatal {
		return c.handleSetupKey(ctx, key), nil
	}
	if model.permission.active() {
		return c.handlePermissionKey(key)
	}
	if key.Code == keys.MouseInput {
		return false, c.handleMouse(key.Mouse)
	}
	switch sessionID, handled := c.handlePickerKey(ctx, key); {
	case sessionID != "":
		return c.resume(sessionID)
	case handled:
		return false, nil
	}

	switch key.Code {
	case keys.Failure:
		return false, c.handleInputFailure(key)
	case keys.EOF:
		return c.exit("")
	case keys.CtrlD:
		if !model.running && len(model.editor.items) == 0 {
			return c.exit("")
		}
	case keys.CtrlC:
		if !model.running && len(model.editor.items) > 0 {
			model.clearInput()
			return false, nil
		}
		return false, c.interrupt()
	case keys.Escape:
		switch {
		case model.filePicker.active:
			model.filePicker.clear()
		case model.running:
			return false, c.interrupt()
		}
	case keys.Enter:
		return c.submit()
	case keys.ShiftTab:
		return false, c.cycleThinkingLevel()
	case keys.AltUp:
		c.restoreQueued(model.session.TakeQueued())
	case keys.CtrlL:
		c.forceRedraw = true
	case keys.CtrlV:
		c.pasteImage(ctx)
	case keys.PageUp:
		model.conversation.scrollPages(-1)
	case keys.PageDown:
		model.conversation.scrollPages(1)
	case keys.AltDown:
		model.conversation.scrollToBottom()
	default:
		change, err := model.editor.handleKey(key)
		if err != nil {
			setInputError(model, err)
		}
		model.followEditor(ctx, change)
	}
	return false, nil
}

// handlePickerKey reports whether the visible picker used key, and the ID of the
// session to resume once one is chosen.
func (c *tuiController) handlePickerKey(ctx context.Context, key keys.Event) (sessionID string, handled bool) {
	var err error
	switch picker := c.model.visiblePicker().(type) {
	case *resumePicker:
		sessionID, handled = picker.handleKey(key)
	case *commandPicker:
		handled, err = picker.handleKey(key, &c.model.editor)
	case *filePicker:
		handled, err = picker.handleKey(ctx, key, &c.model.editor)
	}
	if err != nil {
		setInputError(c.model, err)
	}
	return sessionID, handled
}

func (c *tuiController) handleSetupKey(ctx context.Context, key keys.Event) bool {
	switch c.setup.handleKey(ctx, key) {
	case setupCanceled:
		c.setup = nil
	case setupSaved:
		c.setup = nil
		c.outcome = RunOutcome{Action: RunConfigured}
		return true
	}
	return false
}

func (c *tuiController) handleInputFailure(key keys.Event) error {
	switch {
	case !key.Fatal && !c.model.running:
		setInputError(c.model, key.Err)
		return nil
	case !key.Fatal:
		return nil
	}

	if err := c.saveWhenIdle(); err != nil {
		return err
	}
	return fmt.Errorf("terminal: read input: %w", key.Err)
}

func (c *tuiController) handleMouse(event keys.Mouse) error {
	text, link := selectWithMouse(c.model, event, c.renderer.frame)
	if link != "" && c.openURL != nil {
		if err := c.openURL(link); err != nil {
			setInputError(c.model, fmt.Errorf("open link: %w", err))
		}
	}

	if text == "" {
		return nil
	}
	return writeOutput(c.output, "\x1b]52;c;%s\x07", base64.StdEncoding.EncodeToString([]byte(text)))
}

func (c *tuiController) handlePermissionKey(key keys.Event) (bool, error) {
	model := c.model
	switch {
	case key.Code == keys.EOF || key.Code == keys.CtrlD:
		return c.exit("")
	case key.Code == keys.CtrlC && model.running:
		return false, c.interrupt()
	}

	height := permissionHeight(model.height - model.jobHeight())
	if allow, decided := model.permission.handleKey(key, model.width, height); decided {
		model.session.ResolvePermission(allow)
		model.permission.follow(model.session.Permissions())
	}
	return false, nil
}

func (c *tuiController) submit() (bool, error) {
	content, ok := c.model.editor.prompt()
	if !ok {
		return false, nil
	}
	input := strings.TrimSpace(content.Text())
	if content.HasImage() || !strings.HasPrefix(input, "/") {
		if err := c.send(content); err != nil {
			return false, err
		}
		return false, c.finishSubmission(content)
	}

	command, arg, known := findCommand(c.model.commands, input)
	if c.model.running && !(known && command.duringRun) {
		setInputError(c.model, errors.New("commands cannot be queued while the agent is running"))
		return false, nil
	}
	if err := c.finishSubmission(content); err != nil {
		return false, err
	}
	if !known {
		c.model.appendEntry(session.EntryError, "Unknown command "+clip.SingleLine(input, 120))
		return false, nil
	}

	exit, err := command.run(c, arg)
	if err != nil {
		return false, err
	}
	return exit, c.saveWhenIdle()
}

func (c *tuiController) finishSubmission(content agent.Content) error {
	c.model.clearInput()
	prompt := content.Text()
	if !c.model.editor.remember(prompt) {
		return nil
	}
	if err := c.model.session.Remember(prompt); err != nil {
		return fmt.Errorf("save message history: %w", err)
	}
	return nil
}

func (c *tuiController) cycleThinkingLevel() error {
	if err := c.model.session.SetThinkingLevel(c.model.nextThinkingLevel()); err != nil {
		setInputError(c.model, err)
	}
	return c.saveWhenIdle()
}

func (c *tuiController) resume(sessionID string) (bool, error) {
	c.outcome = RunOutcome{Action: RunResumeSession, SessionID: sessionID}
	return true, c.saveWhenIdle()
}

func setInputError(model *tuiModel, err error) {
	detail := clip.SingleLine(err.Error(), 200)
	model.activity = activity{kind: activityError, detail: detail}
}
