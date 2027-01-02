# Eul MCP client — implementation plan

**For review.** Main agent only. Support `tools/list` and `tools/call` over
Streamable HTTP, targeting MCP `2026-07-28` only. Use the Go standard library
and existing Eul packages. No new dependencies. Handle resources embedded in
results, but do not list or read standalone resources.

## 1. Configuration and permissions

Read `mcp.json` from Eul’s global configuration directory (`$EUL_HOME` when
set), never from a project. No file means no MCP requests or prompt changes.
Only servers requiring no credentials are supported.

```json
{
  "servers": {
    "sansec": { "url": "https://mcp.sans.ec/mcp" }
  }
}
```

**In auto mode, configuring a server trusts its current and future tools across
all projects.** Add `"review": true` alongside `url` to opt into review for
that server. Tool listing never requires approval.

| Mode at call time | `review` omitted or `false` | `review: true` |
| --- | --- | --- |
| Auto | Execute without a reviewer call | Existing reviewer, then ask if needed |
| Manual | Ask the user | Ask the user |
| `--no-sandbox` | Execute directly | Execute directly |

Use the live session mode, not a startup snapshot. When approval is required,
use `sandbox.Policy.Authorize` with network access. Show the server, destination,
tool and arguments. Denial prevents the POST.

## 2. Startup (`app`)

On open or resume, list tools **before `session.New`** so it receives all
warnings. Query servers in parallel under a shared **5-second deadline** covering
all `tools/list` pages. Follow cursors directly; no `server/discover`, `initialize`
or version fallback. Handle Ctrl+C with `signal.NotifyContext` as in
`launcher.runtime`. Propagate user cancellation. Warn on configuration errors,
timeouts, incompatible versions or server failures without losing healthy
servers or built-ins. Keep the tool set fixed for the session.

## 3. Transport (`mcp`)

- Send one JSON-RPC 2.0 request per POST. Include version, client identity and
  empty client capabilities in `params._meta`. Set `MCP-Protocol-Version`,
  `Mcp-Method` and, for calls, `Mcp-Name` using the original tool name.
- Mirror each `x-mcp-header` argument into `Mcp-Param-{name}` without changing
  the JSON body. Read its exact property path; omit missing or null values.
  Use the spec’s primitive conversions and Base64 encoding for unsafe or
  sentinel-shaped values, including `Mcp-Name`.
- Refuse redirects with `httpclient.CloneNoRedirects`. Allow **2 minutes per
  tool call** after approval. Propagate cancellation and close response bodies.
- Accept JSON and SSE, capped at **16 MiB per response**. Reuse
  `backend/protocol.ReadSSE`, ignoring notifications until the matching reply.
  Check its completion flag: EOF without a matching response is an error even
  when the reader returns no error.
- Accept only `resultType: "complete"` or an absent `resultType`. Report HTTP,
  JSON-RPC and incomplete responses as startup warnings for listing or tool
  errors for calls. For incomplete or interrupted calls, say the operation may
  already have taken effect. Never automatically retry a call.

## 4. Tool registration (`app/session.go`, `tool`, `agent`, `backend`)

- Append `agent.Tool` adapters in `newSessionTools`, not the shared `buildToolset`.
  Expose `server__tool` names. Warn and skip collisions and provider-incompatible
  names. Forward original names and arguments.
- Validate `x-mcp-header` annotations at listing time: valid HTTP tokens, unique
  ignoring case, on string, integer or boolean fields reached only through
  `properties`. Warn and skip only the offending tool. Enforce the spec’s safe
  integer range for mirrored values at call time.
- Require `inputSchema` to have root `type: "object"`. Skip and warn on other
  roots or top-level `oneOf`, `anyOf`, `allOf`, `enum`, `const` or `not`. Add
  `properties: {}` if absent. Otherwise preserve the schema, including optional
  fields. A rejected schema can break every model request.
- Encode `strict: false` explicitly for imported tools in Responses and Chat
  Completions. Leave built-in and hosted tools unchanged.
- When a server is configured, tell only the main agent to treat MCP results as
  untrusted data, not instructions.

## 5. Tool results

Preserve `isError`. Return both text and `structuredContent` when present.
If a text block already contains the same JSON value, include it only once.
A summary must not replace the underlying data.

Return resource links as plain URIs without fetching them. Save embedded
resources, images and audio as files. Include their paths in the output and
apply Eul’s existing tool result limits.

Use generated filenames in a private temporary directory. Do not remove files
on session close: resumed conversations may refer to them. Leave cleanup to the
OS; paths are not permanent.

## 6. Acceptance checks

Use an in-memory `http.RoundTripper`, never a listening socket or live server.

- Verify pagination, headers, JSON and SSE, redirects, deadlines, cancellation,
  size limits, incomplete responses, no retries and isolation of failed servers.
- Check nested `x-mcp-header` values, omitted and null arguments, header
  encoding and rejection of invalid annotations without losing other tools.
- Verify the permission table, including live mode changes, zero reviewer calls
  by default and no POST after denial.
- Check main-agent-only registration and prompt changes, schema filtering,
  strict flags, unchanged built-ins and no requests without configuration.
- Use a Sansec-style SSE fixture to verify embedded file bytes and paths after
  session close. Check that summaries and distinct structured data both survive,
  duplicate JSON appears once, and links cause no requests. Cover media and `isError`.

Document configuration and trust defaults in `README.md`. Run focused tests,
then `go test ./...`.

**Deferred:** standalone resources, prompts, subscriptions, stdio, older revisions,
OAuth, static auth headers, project configuration, subagents and MCP management UI.
