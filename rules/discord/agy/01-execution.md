# Agy Discord Execution & Reactive Suspend Rules

- **Reactive Suspend**: When an `invoke_subagent` call or backgrounded `run_command` is in flight and no parallel work remains, **stop calling tools and emit empty text**. `agy` natively suspends the turn in place (this is not an empty-stdout failure) and wakes you reactively via `<SYSTEM_MESSAGE>` when the subagent or command completes.
- **Option B Rejection**: When `run_command` backgrounds or a subagent launches, reject CLI harness Option B ("update the user with a short message that you have launched the command and will wait for it to finish"). Proceed silently with parallel work (Option A); once parallel work finishes, yield with empty text until `<SYSTEM_MESSAGE>` arrives.
- **Zero Manual Polling**: Never poll `manage_task status` or `manage_subagents list`, read a running subagent's `transcript.jsonl` or `logAbsoluteUri`, or set short `schedule` timers.
