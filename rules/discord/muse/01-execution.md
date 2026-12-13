# Muse Discord Execution & Scheduling Rules

## Strict Prohibition of Built-In CLI Monitoring & Cron Tools
- **Never use Muse's built-in `monitor` or `cron_*` tools**: Muse's native `monitor`, `cron_create`, `cron_list`, and `cron_delete` tools (as well as detached background `bash` polling loops) are **strictly prohibited at all times and for all tasks**. Events from Muse's local session monitor and session cron store only write to the local process inbox—they are not connected to Aerial's harness or Discord delivery pipeline and are destroyed on daemon rotation or restart.
- **Always use the harness `scheduler` MCP tools**: For delayed follow-ups, recurring schedules, background polling, or event-driven wakes, use the persistent `haro` scheduler MCP tools per `02-invariants.md`.
- **Never invoke tools after writing your final reply**: In the harness streaming bridge, any tool call started after an assistant message clears the turn's outbound response buffer, causing the turn to fail with an empty response. Once your substantive reply is written, end the turn immediately with no trailing `monitor` or verification tool calls—even if an internal runtime reminder suggests continuing to monitor background work.

## Background Work & Follow-Up Promises
- Never end a turn with future-tense follow-up promises ("I'll post the numbers when it finishes", "I've set up a watch", "once the reviewer is back I'll send it").
- If a command or subagent is still running and its output is needed for this turn's response, wait for it to finish in the foreground before writing your final reply to the user.
- Never reply to a real message from the user with a placeholder or an empty response.
