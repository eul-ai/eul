# Eul

Eul is a focused coding agent for the terminal. It can explore a codebase, edit
files, run commands, and work through multi-step tasks in a conversation.

Eul is deliberately minimal, with *some* batteries included. It is implemented
using only the Go standard library, with zero external dependencies.

Eul is intended for trusted local use on macOS and Linux. Conversations are
persisted locally, and tools run on your machine in a sandbox.

## Features

- Full-screen terminal interface with streaming responses and tool activity
- File reading, writing, and targeted editing with visible diffs
- Shell command execution with streamed output
- Sandbox for commands and file changes
- Auto mode, which only asks for approval when a model is unsure
- File search and references from the prompt
- Image attachments in prompts
- Steering while the agent is working
- Autonomous goals for longer-running tasks
- Parallel research with subagents
- Project instructions from `AGENTS.md`
- Global and project-specific Agent Skills
- Automatic context compaction
- Resumable sessions

## Supported providers

- OpenAI Codex
- OpenRouter
- OpenCode Go
- Abliteration

## Getting started

With Go 1.26 or later:

```sh
go install github.com/eul-ai/eul/cmd/eul@latest
```

Then run `eul` in your project. It asks for a provider and a model the first time,
and `/config` changes them later.

## Safety and limitations

- Tools can change files in your project and the temp folders. They need approval
  to change other files, use the network, or run without the sandbox.
- In auto mode, which is on by default, a model approves what follows from your
  messages or `AGENTS.md`, and Eul asks you about the rest. The model can make
  mistakes. Use `/auto` to turn it off and decide everything yourself.
- Tools can read every file your account can, including credentials.
- On Linux, the sandbox needs kernel 6.12 or later. Use `--no-sandbox` to turn it
  and all prompts off.
- Saved sessions can contain prompts, source code, and tool output. They are
  protected with local filesystem permissions but are not encrypted at rest.
- Canceling a turn does not undo tool side effects that already occurred.
