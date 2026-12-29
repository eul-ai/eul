package tool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// bashProcess is a started command. It runs until it ends or is killed,
// independently of the tool call that started it. err is set before done is
// closed.
type bashProcess struct {
	command *exec.Cmd
	capture *tailCapture
	started time.Time
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
}

func (b bashTool) start(source string, network bool, capture *tailCapture) (*bashProcess, error) {
	ctx, cancel := context.WithCancel(context.Background())
	command := newBashProcess(ctx, source, network)
	command.Cancel = func() error {
		err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	command.Dir = b.workspace.cwd
	command.Env = os.Environ()
	command.WaitDelay = bashWaitDelay
	command.Stdout = capture
	command.Stderr = capture

	started := time.Now()
	if err := command.Start(); err != nil {
		cancel()
		shell := "network-isolated shell"
		if network {
			shell = "shell"
		}
		return nil, fmt.Errorf("failed to start %s: %w; exit status: unavailable", shell, err)
	}

	process := &bashProcess{command: command, capture: capture, started: started, cancel: cancel, done: make(chan struct{})}
	go func() {
		process.err = command.Wait()
		cancel()
		close(process.done)
	}()
	return process, nil
}

func (process *bashProcess) ended() bool {
	select {
	case <-process.done:
		return true
	default:
		return false
	}
}

func (process *bashProcess) kill() {
	process.cancel()
	<-process.done
}

// finish waits until the process ends, killing it when ctx is canceled.
func (process *bashProcess) finish(ctx context.Context) (string, error) {
	select {
	case <-process.done:
	case <-ctx.Done():
	}

	killed := ""
	if !process.ended() {
		process.kill()
		killed = context.Cause(ctx).Error()
	}
	status, failed := process.status(killed)
	_, text := process.capture.withStatus(status)
	if failed {
		return text, errors.New(status)
	}
	return text, nil
}

// status describes how the process ended and whether it failed. killed is the
// reason it was killed, if it was.
func (process *bashProcess) status(killed string) (string, bool) {
	status := fmt.Sprintf("exit status: %d", process.command.ProcessState.ExitCode())
	switch {
	case killed != "":
		return status + "; " + killed, true
	case errors.Is(process.err, exec.ErrWaitDelay):
		return fmt.Sprintf("%s; output pipes remained open past %s", status, bashWaitDelay), true
	default:
		return status, process.err != nil
	}
}

// withStatus returns the captured output, and the same output followed by
// status for the model.
func (c *tailCapture) withStatus(status string) (output, text string) {
	output, truncated := c.String()
	if output != "" && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	notice := ""
	if truncated {
		notice = "earlier command output truncated"
	}
	return output, bound(output+"["+status+"]", notice, true)
}
