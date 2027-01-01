package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/filesearch"
	"github.com/eul-ai/eul/terminal/keys"
)

const (
	enableMouse             = "\x1b[?1003h\x1b[?1006h"
	disableMouse            = "\x1b[?1006l\x1b[?1003l" + resetPointer
	linkPointer             = "\x1b]22;pointer\x1b\\"
	resetPointer            = "\x1b]22;\x1b\\"
	enterScreen             = "\x1b[?1049h\x1b[?2004h\x1b[>1u" + enableMouse + "\x1b[2J\x1b[H"
	leaveScreen             = ansiEndSynchronizedOutput + disableMouse + "\x1b[<u\x1b[?2004l\x1b[?25h\x1b[?1049l"
	providerUsageTimeout    = 10 * time.Second
	renderDelay             = time.Second / 60
	spinnerInterval         = 80 * time.Millisecond
	selectionScrollInterval = 50 * time.Millisecond
)

type providerUsageMessage struct {
	usage backend.AccountUsage
	err   error
}

type Runner struct {
	output    io.Writer
	inputFD   int
	outputFD  int
	state     *terminalState
	keys      chan keys.Event
	stopped   chan struct{}
	closeOnce sync.Once
	closeErr  error
}

func NewRunner(input io.Reader, output io.Writer) (*Runner, error) {
	inputFD, inputOK := descriptor(input)
	outputFD, outputOK := descriptor(output)
	if !inputOK || !outputOK || !isTerminal(inputFD) || !isTerminal(outputFD) {
		return nil, errNotTerminal
	}
	if _, _, err := terminalSize(outputFD); err != nil {
		return nil, fmt.Errorf("terminal: get size: %w", err)
	}
	state, err := makeRaw(inputFD)
	if err != nil {
		return nil, fmt.Errorf("terminal: enter raw mode: %w", err)
	}
	if err := writeOutput(output, "%s", enterScreen); err != nil {
		leaveErr := writeOutput(output, "%s", leaveScreen)
		restoreErr := restoreTerminal(inputFD, state)
		return nil, errors.Join(err, leaveErr, wrapRestoreError(restoreErr))
	}

	runner := &Runner{
		output:   output,
		inputFD:  inputFD,
		outputFD: outputFD,
		state:    state,
		keys:     make(chan keys.Event, 64),
		stopped:  make(chan struct{}),
	}
	go keys.Read(input, runner.keys, runner.stopped)
	return runner, nil
}

func (runner *Runner) Run(ctx context.Context, options Options) (RunOutcome, error) {
	width, height, err := terminalSize(runner.outputFD)
	if err != nil {
		return RunOutcome{}, fmt.Errorf("terminal: get size: %w", err)
	}
	if err := setTerminalTitle(runner.output, options.Session.Info().Title, options.Session.Settings().WorkingDirectory); err != nil {
		return RunOutcome{}, err
	}
	return runner.run(ctx, options, width, height)
}

func setTerminalTitle(output io.Writer, sessionTitle, workingDirectory string) error {
	title := filepath.Base(workingDirectory)
	if sessionTitle != "" {
		title = sessionTitle + " - " + title
	}
	return writeOutput(output, "\x1b]2;ℯ - %s\x07", replaceControls(title))
}

func (runner *Runner) Close() error {
	if runner == nil {
		return nil
	}
	runner.closeOnce.Do(func() {
		close(runner.stopped)
		leaveErr := writeOutput(runner.output, "%s", leaveScreen)
		restoreErr := restoreTerminal(runner.inputFD, runner.state)
		runner.closeErr = errors.Join(leaveErr, wrapRestoreError(restoreErr))
	})
	return runner.closeErr
}

func wrapRestoreError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("terminal: restore: %w", err)
}

func (runner *Runner) run(ctx context.Context, options Options, width, height int) (RunOutcome, error) {
	fileSearch := filesearch.New(options.Session.Settings().WorkingDirectory)
	defer fileSearch.Close()

	resizes, stopResizes := watchResize()
	defer stopResizes()

	renderTimer := time.NewTimer(renderDelay)
	renderTimer.Stop()
	defer renderTimer.Stop()
	var renderClock <-chan time.Time

	spinnerTicker := time.NewTicker(spinnerInterval)
	defer spinnerTicker.Stop()
	selectionScrollTicker := time.NewTicker(selectionScrollInterval)
	defer selectionScrollTicker.Stop()
	usageTicker := time.NewTicker(time.Minute)
	defer usageTicker.Stop()

	controller := newTUIController(newTUIModel(width, height, options.Session, fileSearch), runner.output)
	controller.loadSetup = options.Setup
	controller.openURL = options.OpenURL
	defer controller.usageLoads.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	controller.requestUsage(ctx)
	if err := controller.render(); err != nil {
		return RunOutcome{}, err
	}
	if prompt := options.Session.Info().Prompt; prompt != "" {
		exit, err := submitInitialPrompt(ctx, controller, prompt)
		if err != nil {
			return RunOutcome{}, err
		}
		if exit {
			return controller.outcome, nil
		}
	}

	interrupts := options.Interrupts
	updates := options.Session.Updates()
	parentDone := ctx.Done()
	for {
		var exit bool
		var err error
		select {
		case <-parentDone:
			parentDone = nil
			exit, err = controller.handleParentCanceled(ctx.Err())
		case _, ok := <-interrupts:
			if !ok {
				interrupts = nil
				continue
			}
			err = controller.interrupt()
		case <-resizes:
			err = runner.resize(controller)
		case key := <-runner.keys:
			exit, err = controller.handleKey(ctx, key)
		case update := <-updates:
			exit, err = controller.handleUpdate(ctx, update)
		case update := <-controller.setupUpdates():
			update()
			controller.dirty = true
		case message := <-controller.usageResults:
			controller.handleProviderUsage(message)
		case image := <-controller.clipboardImages:
			controller.handleClipboardImage(image)
		case result := <-fileSearch.Results():
			controller.handleFileSearch(result)
		case <-spinnerTicker.C:
			controller.handleSpinner()
		case <-selectionScrollTicker.C:
			controller.handleSelectionScroll()
		case <-usageTicker.C:
			controller.handleUsageClock(ctx)
		case <-renderClock:
			renderClock = nil
			err = controller.render()
		}

		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return RunOutcome{}, ctxErr
			}
			return RunOutcome{}, err
		}
		if exit {
			if controller.pointing && controller.outcome.Action != RunExit {
				err = writeOutput(runner.output, resetPointer)
			}
			return controller.outcome, err
		}
		if controller.dirty && renderClock == nil {
			renderTimer.Reset(renderDelay)
			renderClock = renderTimer.C
		}
	}
}

// Setup shows the setup screen on its own, with the reason that it is needed if
// there is one. It returns ErrInterrupted when nothing was saved.
func (runner *Runner) Setup(ctx context.Context, setup Setup, reason error, interrupts <-chan os.Signal) error {
	width, height, err := terminalSize(runner.outputFD)
	if err != nil {
		return fmt.Errorf("terminal: get size: %w", err)
	}
	return runner.runSetup(ctx, newSetupScreen(setup, reason), interrupts, width, height)
}

func (runner *Runner) runSetup(ctx context.Context, screen *setupScreen, interrupts <-chan os.Signal, width, height int) error {
	defer screen.stop()
	resizes, stopResizes := watchResize()
	defer stopResizes()
	spinnerTicker := time.NewTicker(spinnerInterval)
	defer spinnerTicker.Stop()

	renderer := &tuiRenderer{}
	for {
		output, frame := renderer.renderPending(screen.frame(width, height), false)
		if output != "" {
			if err := writeOutput(runner.output, "%s", output); err != nil {
				return err
			}
		}
		renderer.commit(frame)

	wait:
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-interrupts:
			return ErrInterrupted
		case <-resizes:
			var err error
			if width, height, err = terminalSize(runner.outputFD); err != nil {
				return fmt.Errorf("terminal: get size: %w", err)
			}
		case key := <-runner.keys:
			if key.Code == keys.MouseInput && key.Mouse.Kind == keys.MouseMove {
				goto wait
			}
			if key.Fatal {
				return fmt.Errorf("terminal: read input: %w", key.Err)
			}
			switch screen.handleKey(ctx, key) {
			case setupCanceled:
				return ErrInterrupted
			case setupSaved:
				return nil
			}
		case update := <-screen.updates:
			update()
		case <-spinnerTicker.C:
			screen.spinner++
		}
	}
}

func (runner *Runner) resize(controller *tuiController) error {
	width, height, err := terminalSize(runner.outputFD)
	if err != nil {
		return fmt.Errorf("terminal: get size: %w", err)
	}
	controller.resize(width, height)
	return nil
}

// submitInitialPrompt sends the prompt the session was started with as its first
// message, exactly as if it had been typed and entered.
func submitInitialPrompt(ctx context.Context, controller *tuiController, prompt string) (bool, error) {
	if _, err := controller.model.editor.insertText(prompt); err != nil {
		return false, err
	}
	return controller.handleKey(ctx, keys.Event{Code: keys.Enter})
}
