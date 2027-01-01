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

## Safety

Tools can read all your files, but only change your project and the temp folders,
and they have no network access. Anything else needs approval.

By default, a model approves requests that fit what you or `AGENTS.md` asked for,
and you decide on the rest. Use `/auto` to decide on all of them yourself.

On Linux, the sandbox needs kernel 6.12 or later. `--no-sandbox` turns it and all
prompts off.
