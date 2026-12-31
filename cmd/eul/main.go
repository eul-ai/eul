package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/eul-ai/eul/app"
	"github.com/eul-ai/eul/backend"
	"github.com/eul-ai/eul/backend/apikey"
	"github.com/eul-ai/eul/backend/codex"
	"github.com/eul-ai/eul/backend/opencodego"
	"github.com/eul-ai/eul/keychain"
	"github.com/eul-ai/eul/sandbox"
	"github.com/eul-ai/eul/terminal"
)

const (
	exitSuccess     = 0
	exitFailure     = 1
	exitUsage       = 2
	exitInterrupted = 130
)

type appRuntime struct {
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	interrupts <-chan os.Signal
	backends   backend.Registry
	keychain   app.Keychain
	openURL    func(string) error
}

func main() {
	sandbox.RunHelper()

	interrupts := make(chan os.Signal, 2)
	signal.Notify(interrupts, os.Interrupt)

	code := run(os.Args[1:], appRuntime{
		stdin:      os.Stdin,
		stdout:     os.Stdout,
		stderr:     os.Stderr,
		interrupts: interrupts,
		backends:   backend.Registry{codex.New(), opencodego.New(), apikey.OpenRouter(), apikey.Abliteration()},
		keychain:   keychain.Keychain{},
		openURL:    openBrowser,
	})

	signal.Stop(interrupts)
	if code != exitSuccess {
		os.Exit(code)
	}
}

func run(arguments []string, runtime appRuntime) int {
	command := ""
	if len(arguments) > 0 {
		command = arguments[0]
	}

	switch command {
	case "login":
		return runLogin(arguments[1:], runtime)
	case "logout":
		return runLogout(arguments[1:], runtime)
	default:
		return runSession(arguments, runtime)
	}
}

func runSession(arguments []string, runtime appRuntime) int {
	parsed, err := parseAgentArguments(arguments, runtime.stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return exitSuccess
	case err != nil:
		return exitUsage
	}

	home, err := resolveEULHome()
	if err != nil {
		writeCLIError(runtime.stderr, "%v", err)
		return exitFailure
	}
	ctx := context.Background()
	runErr := app.Run(ctx, parsed, app.Dependencies{
		Input:      runtime.stdin,
		Output:     runtime.stdout,
		Home:       home,
		Interrupts: runtime.interrupts,
		Backends:   runtime.backends,
		Keychain:   runtime.keychain,
		OpenURL:    runtime.openURL,
	})
	return finishRun(runErr, runtime.stderr)
}

func finishRun(runErr error, errorOutput io.Writer) int {
	if runErr == nil {
		return exitSuccess
	}
	if errors.Is(runErr, terminal.ErrInterrupted) || errors.Is(runErr, context.Canceled) {
		return exitInterrupted
	}

	writeCLIError(errorOutput, "%v", runErr)
	return exitFailure
}

func writeCLIError(output io.Writer, format string, arguments ...any) {
	fmt.Fprintf(output, "error: "+format+"\n", arguments...)
}
