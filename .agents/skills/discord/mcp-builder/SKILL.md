---
name: mcp-builder
description: Use when designing, building, refactoring, or auditing Model Context Protocol (MCP) servers, tool schemas, pagination contracts, or progressive-disclosure agent skills across Aerial and sidecar repositories.
---

# MCP Server & Progressive-Disclosure Skill Design

Adapted from `anthropics/skills` (`mcp-builder` & `skill-creator`).

## 1. Streamable HTTP & Tool Naming Standards

- **Transport**: Use **Streamable HTTP** (stateless JSON over HTTP) for all cluster MCP microservices (`mcp/*-mcp`, `aerial-sidecars`); reserve `stdio` strictly for local CLI subprocesses (never write logs to `stdout` in `stdio` mode).
- **Service-Prefixed Action Naming**: Name tools in `snake_case` with `{service}_{action}_{resource}` (e.g., `github_create_issue`, `protect_list_events`) so tools remain unambiguous when loaded alongside 10+ MCP servers.
- **Tool Annotations**: Populate MCP tool annotations accurately (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`) so callers distinguish read probes from state-mutating operations.

## 2. Schema, Pagination & Error Ergonomics

- **Strict Input & Output Schemas**: Validate every input parameter (bounds, enums, path traversal guards) and provide `outputSchema` / `structuredContent` where supported. Include concrete examples in field descriptions.
- **Bounded Context & Pagination**:
  - Never dump unbounded lists into agent context. Respect `limit` (default `20–50`) and `offset` / cursor parameters.
  - Return pagination metadata (`total_count`, `has_more`, `next_offset` / `next_cursor`) and optional `fields` projection arrays for directory/list endpoints.
- **Actionable Tool-Level Errors**: Return operational errors inside the tool result (`isError: true`) rather than crashing the JSON-RPC transport, and include a concrete remediation hint in the message (e.g., `"Filter by channel_id or pass limit <= 50"`).

## 3. Aerial Go MCP Server Standards (`go-sdk/mcp` & `server.ServeMCPStream`)

For all Aerial Go MCP microservices built with `github.com/modelcontextprotocol/go-sdk/mcp` and `pkg/mcpkit/server.ServeMCPStream`:

1. **Strongly Typed Request Structs & Recursive Schema Annotations**:
   - Always bind `mcp.AddTool` handlers to strongly typed Go structs (e.g. `type CreateTaskArgs struct { ... }`) rather than generic `map[string]any`.
   - Recursively annotate every struct field and nested struct field with `jsonschema` tags (`description`, `required`, `enum`, `minimum`, `maximum`, etc.) to define clear JSON Schema contracts for language models.

2. **Omit `omitempty` on Required Fields**:
   - Do **NOT** specify `omitempty` in `json` or `jsonschema` tags on required fields; `go-sdk/mcp` uses field presence without `omitempty` to populate the tool's JSON Schema `required` properties array.
   - Strictly reserve `omitempty` for optional parameters or backwards-compatible alias fields.

3. **Sibling Disambiguation & Guardrail Disclosure**:
   - Write sibling-disambiguating tool descriptions that explicitly state both **when to use this tool** and **when to prefer a sibling tool** (e.g., distinguishing recurring schedules vs. one-time timers vs. silent background polling).
   - Fully disclose all runtime guardrails, admission rules, and truncation limits in parameter descriptions (e.g., maximum string length, allowed range, max items, or query filter constraints).

4. **In-Band Error Results Over HTTP 200 OK**:
   - Return parameter validation failures, missing preconditions, and domain execution errors inside a `CallToolResult` with `isError: true` over an HTTP 200 OK response.
   - Do **NOT** fail with HTTP 400/500 transport errors for domain or parameter validation failures. Delivering `isError: true` inside JSON-RPC tool results allows the model to inspect error details and self-correct its parameters.

## 4. Progressive Disclosure & Skill Trigger Tuning (`skill-creator`)

- **Three-Level Context Budget**:
  1. **YAML Frontmatter (`name` + `description`)**: Always in context (~100 words). Start `description` with `"Use when..."` and list concrete trigger symptoms, file types, and user phrases so the agent never under-triggers.
  2. **`SKILL.md` Body**: Keep under `< 500` lines; state positive recipes and invariants directly.
  3. **Bundled `references/` & `scripts/`**: Offload deep domain references (`references/*.md`) and deterministic CLI helpers (`scripts/*`) so they only enter context when explicitly needed. Invoke bundled scripts via their interpreter (`python3`, `bash`, `go run`) as black-box tools rather than reading script source into context.
