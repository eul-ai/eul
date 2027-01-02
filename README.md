# Eul

Eul is a focused coding agent for the terminal. It can explore a codebase, edit
files, run commands, and work through multi-step tasks in a conversation.

Eul is deliberately minimal, with *some* batteries included. It is implemented
using only the Go standard library, with zero external dependencies.

Eul is intended for trusted local use on macOS and Linux. Conversations are
persisted locally, and commands run on your machine in a sandbox.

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

## Remote MCP tools

To give the main agent access to a server, create `mcp.json` in Eul’s global
configuration directory. This is `$EUL_HOME` if set. Otherwise, use
`$XDG_CONFIG_HOME/eul` (default `~/.config/eul`) on Linux or
`~/Library/Application Support/eul` on macOS:

```json
{
  "servers": {
    "sansec": { "url": "https://mcp.sans.ec/mcp" }
  }
}
```

**In auto mode, this trusts all current and future tools on that server across
all projects.** Calls send their arguments directly to the server. Add
`"review": true` alongside `url` to have Eul review each call instead. Manual
mode asks you before every call. `--no-sandbox` skips review and prompts.

Eul lists tools without approval when opening or resuming a session. The agent
sees them as `server__tool`. Only Streamable HTTP endpoints supporting MCP
`2026-07-28` without authentication are supported. Eul saves files embedded in
tool results in a private temporary directory. They survive session close but
may be removed by the OS.

## Safety

Local tools can read all your files. They need approval to change files outside
your project and the temp folders or to access the network.

By default, a model approves requests that fit what you or `AGENTS.md` asked for,
and you decide on the rest. Use `/auto` to decide on all of them yourself.

OpenRouter and supported Codex models can search the web and read public pages.
These tools run on the provider’s servers without a local approval prompt.
Queries and URLs may go to third-party services and incur additional charges.

On Linux, the sandbox needs kernel 6.12 or later. `--no-sandbox` turns it and all
prompts off.
