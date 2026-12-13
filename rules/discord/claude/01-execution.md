# Claude Discord Execution & Subagent Rules

## Background Work & Follow-Up Promises
- Never end a turn with future-tense follow-up promises ("I'll post the numbers when it finishes", "I've set up a watch", "once the reviewer is back I'll send it"); a turn that ends with one never gets followed up.
- If a background command or subagent is still running and no parallel work remains, wait for it to finish before writing anything to the user. On this engine, waiting means blocking in the foreground (a blocking command, or a subagent with `run_in_background: false`), then delivering the result in the same turn.
- For work that genuinely outlasts the turn, arm a persistent haro wake (`schedule_once` or `watch_event`) before stopping, or say plainly that results need a ping.
- **Subagents always run in the foreground**: every `Agent` tool call in Discord must pass `run_in_background: false`. Background agents are killed when the turn ends and their results are lost. Several foreground `Agent` calls in one message still run in parallel and block until all finish.
- **Never end the turn while work is in flight**: a harness nudge to post a status update is not a stopping point. Write the short note and keep making tool calls in the same response. Never reply to a real message from the user with a placeholder such as "No response requested." or an empty reply.
