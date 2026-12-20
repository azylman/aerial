package guard

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sshRewriteCase struct {
	name    string
	cmd     string
	wantCmd string
	wantSSH bool
}

func assertSSHRewriteCases(t *testing.T, tests []sshRewriteCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotCmd, gotSSH := rewriteSSHCommand(tc.cmd)
			assert.Equal(t, tc.wantCmd, gotCmd)
			assert.Equal(t, tc.wantSSH, gotSSH)
		})
	}
}

func TestRewriteSSHCommand_StdinGuard(t *testing.T) {
	t.Parallel()

	assertSSHRewriteCases(t, []sshRewriteCase{
		{"plain ssh remote command gets -n", "ssh host uptime", "ssh -n host uptime", true},
		{"absolute /usr/bin/ssh gets -n", "/usr/bin/ssh -F /data/ssh/config user@host 'ls -la'", "/usr/bin/ssh -n -F /data/ssh/config user@host 'ls -la'", true},
		{"env prefix before ssh gets -n", "SSH_AUTH_SOCK=/tmp/sock ssh -p 2222 host uname -a", "SSH_AUTH_SOCK=/tmp/sock ssh -n -p 2222 host uname -a", true},
		{"double-dash separator before destination", "ssh -o BatchMode=yes -- host echo hi", "ssh -n -o BatchMode=yes -- host echo hi", true},
		{"existing -n preserved without duplication", "ssh -n host uptime", "ssh -n host uptime", true},
		{"existing combined -nq preserved", "ssh -nq host uptime", "ssh -nq host uptime", true},
		{"existing -t preserved", "ssh -t host top", "ssh -t host top", true},
		{"existing -tt preserved", "ssh -tt host sudo ls", "ssh -tt host sudo ls", true},
		{"existing -o StdinNull=yes preserved", "ssh -o StdinNull=yes host uptime", "ssh -o StdinNull=yes host uptime", true},
		{"existing attached -oStdinNull=no preserved", "ssh -oStdinNull=no host uptime", "ssh -oStdinNull=no host uptime", true},
		{"existing -o space-separated StdinNull preserved", `ssh -o "StdinNull yes" host uptime`, `ssh -o "StdinNull yes" host uptime`, true},
		{"empty -o value handled safely", `ssh -o "" host uptime`, `ssh -n -o "" host uptime`, true},
		{"interactive ssh without remote command untouched", "ssh host", "ssh host", true},
		{"ssh -N port forward untouched", "ssh -N -L 8080:localhost:8080 host", "ssh -N -L 8080:localhost:8080 host", true},
		{"ssh -V version untouched", "ssh -V", "ssh -V", true},
		{"ssh with only stdout redirect untouched", "ssh host > /tmp/out", "ssh host > /tmp/out", true},
		{"ssh with only attached stdout redirect untouched", "ssh host >/tmp/out 2>&1", "ssh host >/tmp/out 2>&1", true},
		{"never wraps ssh in timeout command", "ssh host long-running-job", "ssh -n host long-running-job", true},
	})
}

func TestRewriteSSHCommand_PipesAndChaining(t *testing.T) {
	t.Parallel()

	assertSSHRewriteCases(t, []sshRewriteCase{
		{"piped stdin does not get -n", `tar czf - . | ssh host "tar xzf - -C /tmp"`, `tar czf - . | ssh host "tar xzf - -C /tmp"`, true},
		{"stderr pipe |& does not get -n", "cmd |& ssh host cat", "cmd |& ssh host cat", true},
		{"cat piped into ssh does not get -n", "cat file.txt | ssh host 'cat > /tmp/file.txt'", "cat file.txt | ssh host 'cat > /tmp/file.txt'", true},
		{"empty segment before pipe still marks ssh piped", "echo hi |\nssh host cat", "echo hi |\nssh host cat", true},
		{"stdin redirect does not get -n", "ssh host 'bash -s' < script.sh", "ssh host 'bash -s' < script.sh", true},
		{"heredoc stdin redirect does not get -n", "ssh host 'bash -s' <<'EOF'\necho hi\nEOF", "ssh host 'bash -s' <<'EOF'\necho hi\nEOF", true},
		{"ssh output piped downstream still gets -n", "ssh host 'cat /etc/hosts' | head -n 5", "ssh -n host 'cat /etc/hosts' | head -n 5", true},
		{"pipe inside quoted remote command still gets -n", `ssh host "cat /etc/hosts | grep localhost"`, `ssh -n host "cat /etc/hosts | grep localhost"`, true},
		{"redirect inside quoted remote command still gets -n", `ssh host 'grep foo < /etc/hosts'`, `ssh -n host 'grep foo < /etc/hosts'`, true},
		{"escaped quote and backslash in ssh segment", `ssh host echo \"\<not-a-redirect\>\"`, `ssh -n host echo \"\<not-a-redirect\>\"`, true},
		{"chained with && rewrites ssh segment", "echo starting && ssh host uptime", "echo starting && ssh -n host uptime", true},
		{"chained with || rewrites ssh segment", "false || ssh host uptime", "false || ssh -n host uptime", true},
		{"chained with semicolon and newline rewrites each ssh", "ssh h1 ls; echo mid\nssh h2 pwd", "ssh -n h1 ls; echo mid\nssh -n h2 pwd", true},
		{"ssh inside quotes ignored", `echo "ssh host uptime"`, `echo "ssh host uptime"`, false},
		{"ssh inside comment ignored", "# ssh host uptime\necho ok", "# ssh host uptime\necho ok", false},
		{"ssh in trailing comment ignored", "echo ok # ssh host uptime", "echo ok # ssh host uptime", false},
		{"hash inside word does not start comment", "echo a#b; ssh host uptime", "echo a#b; ssh -n host uptime", true},
		{"non-ssh command untouched", "git status", "git status", false},
		{"ssh-keygen is not ssh", "ssh-keygen -t ed25519", "ssh-keygen -t ed25519", false},
		{"env-only command ignored safely", "FOO=1", "FOO=1", false},
	})
}

func TestRewriteSSHCommand_PowerShell(t *testing.T) {
	t.Parallel()

	assertSSHRewriteCases(t, []sshRewriteCase{
		{"unquoted remote powershell gets -n and -InputFormat None", `ssh winhost powershell -NoProfile -Command "Get-Date"`, `ssh -n winhost powershell -InputFormat None -NoProfile -Command "Get-Date"`, true},
		{"quoted remote powershell.exe gets -n and -InputFormat None", `ssh winhost 'powershell.exe -NoProfile -Command "Get-Service"'`, `ssh -n winhost 'powershell.exe -InputFormat None -NoProfile -Command "Get-Service"'`, true},
		{"quoted remote windows path without spaces", `ssh winhost "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe -Command ls"`, `ssh -n winhost "C:\\Windows\\System32\\WindowsPowerShell\\v1.0\\powershell.exe -InputFormat None -Command ls"`, true},
		{"quoted remote pwsh path with spaces", `ssh winhost '"C:\Program Files\PowerShell\7\pwsh.exe" -Command "ls"'`, `ssh -n winhost '"C:\Program Files\PowerShell\7\pwsh.exe" -InputFormat None -Command "ls"'`, true},
		{"escaped quote inside double-quoted remote powershell", `ssh winhost "powershell -Command \"Write-Host 'hi'\""`, `ssh -n winhost "powershell -InputFormat None -Command \"Write-Host 'hi'\""`, true},
		{"single-quoted path inside double-quoted remote string", `ssh winhost "pwsh -Command 'echo \"ok\"'"`, `ssh -n winhost "pwsh -InputFormat None -Command 'echo \"ok\"'"`, true},
		{"ssh with -n already set still injects -InputFormat None", `ssh -n winhost pwsh.exe -NoProfile -Command "ls"`, `ssh -n winhost pwsh.exe -InputFormat None -NoProfile -Command "ls"`, true},
		{"chained command inside quoted remote string", `ssh winhost 'cd C:\app && powershell -NoProfile -Command "ls"'`, `ssh -n winhost 'cd C:\app && powershell -InputFormat None -NoProfile -Command "ls"'`, true},
		{"existing -InputFormat preserved case-insensitively", `ssh winhost 'powershell -inputformat Text -Command "ls"'`, `ssh -n winhost 'powershell -inputformat Text -Command "ls"'`, true},
		{"existing -InputFormat:None preserved", `ssh winhost pwsh -InputFormat:None -Command "ls"`, `ssh -n winhost pwsh -InputFormat:None -Command "ls"`, true},
		{"echo powershell does not inject -InputFormat None", `ssh winhost "echo powershell"`, `ssh -n winhost "echo powershell"`, true},
		{"piped stdin into remote powershell skips both -n and -InputFormat None", `cat script.ps1 | ssh winhost powershell -Command -`, `cat script.ps1 | ssh winhost powershell -Command -`, true},
		{"piped command inside remote quoted string skips -InputFormat None", `ssh winhost 'cat script.ps1 | powershell -Command -'`, `ssh -n winhost 'cat script.ps1 | powershell -Command -'`, true},
	})
}

func TestCheckSchedule_NotificationTimeoutsAndSSH(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		payload         Payload
		args            ToolArgs
		wantCmd         string
		wantNotifySet   bool
		wantNotifyValue int
		wantWaitSet     bool
	}{
		{
			name:            "plain ssh gets -n and 60s notification timeout",
			payload:         Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:            ToolArgs{CommandLine: "ssh host uptime"},
			wantCmd:         "ssh -n host uptime",
			wantNotifySet:   true,
			wantNotifyValue: SSHNotifyTimeoutSec,
			wantWaitSet:     true,
		},
		{
			name:            "ssh with powershell gets -n, -InputFormat None, and 60s timeout",
			payload:         Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:            ToolArgs{CommandLine: `ssh winhost 'powershell -NoProfile -Command "Get-Date"'`},
			wantCmd:         `ssh -n winhost 'powershell -InputFormat None -NoProfile -Command "Get-Date"'`,
			wantNotifySet:   true,
			wantNotifyValue: SSHNotifyTimeoutSec,
			wantWaitSet:     true,
		},
		{
			name:            "non-ssh run_command gets 120s notification timeout",
			payload:         Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:            ToolArgs{CommandLine: "ls -la"},
			wantNotifySet:   true,
			wantNotifyValue: DefaultNotifyTimeoutSec,
			wantWaitSet:     true,
		},
		{
			name:            "chained command with ssh gets 60s timeout",
			payload:         Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:            ToolArgs{CommandLine: "echo hi && ssh -n host uptime"},
			wantNotifySet:   true,
			wantNotifyValue: SSHNotifyTimeoutSec,
			wantWaitSet:     true,
		},
		{
			name:          "explicit positive NotificationTimeoutSeconds preserved on ssh",
			payload:       Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:          ToolArgs{CommandLine: "ssh host uptime", NotificationTimeoutSeconds: json.RawMessage("300")},
			wantCmd:       "ssh -n host uptime",
			wantNotifySet: false,
			wantWaitSet:   true,
		},
		{
			name:          "explicit quoted positive NotificationTimeoutSeconds preserved",
			payload:       Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:          ToolArgs{CommandLine: "ls -la", NotificationTimeoutSeconds: json.RawMessage(`"180"`)},
			wantNotifySet: false,
			wantWaitSet:   true,
		},
		{
			name:            "zero or invalid NotificationTimeoutSeconds replaced with default",
			payload:         Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:            ToolArgs{CommandLine: "ls -la", NotificationTimeoutSeconds: json.RawMessage(`"0"`)},
			wantNotifySet:   true,
			wantNotifyValue: DefaultNotifyTimeoutSec,
			wantWaitSet:     true,
		},
		{
			name:          "IsDaemon true skips WaitMsBeforeAsync and NotificationTimeoutSeconds",
			payload:       Payload{ToolCall: ToolCall{Name: "run_command"}},
			args:          ToolArgs{CommandLine: "ssh -N -L 8080:localhost:8080 host", IsDaemon: json.RawMessage("true")},
			wantNotifySet: false,
			wantWaitSet:   false,
		},
		{
			name:          "Claude Code gets ssh rewrite without agy timeout fields",
			payload:       Payload{SessionID: "sess-1", ToolCall: ToolCall{Name: "Bash"}},
			args:          ToolArgs{CommandLine: "ssh host uptime"},
			wantCmd:       "ssh -n host uptime",
			wantNotifySet: false,
			wantWaitSet:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := CheckSchedule(tc.payload, tc.args)
			require.Equal(t, DecisionAllow, d.Decision)

			gotCmd, _ := d.Overwrite["CommandLine"].(string)
			assert.Equal(t, tc.wantCmd, gotCmd)

			gotNotify, hasNotify := d.Overwrite["NotificationTimeoutSeconds"]
			assert.Equal(t, tc.wantNotifySet, hasNotify)
			if tc.wantNotifySet {
				assert.Equal(t, tc.wantNotifyValue, gotNotify)
			}

			_, hasWait := d.Overwrite["WaitMsBeforeAsync"]
			assert.Equal(t, tc.wantWaitSet, hasWait)
		})
	}
}

func TestClaudePayload_SSHRewriteStripsNotificationTimeoutSeconds(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	input := `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ssh host uptime","timeout":60000}}`
	require.NoError(t, ProcessWithOptions(strings.NewReader(input), &out, "all", testOptions(t)))

	var resp ClaudeHookResponse
	require.NoError(t, json.Unmarshal(out.Bytes(), &resp))
	assert.Equal(t, "allow", resp.HookSpecificOutput.PermissionDecision)
	assert.Equal(t, "ssh -n host uptime", resp.HookSpecificOutput.UpdatedInput["command"])
	assert.Equal(t, float64(60000), resp.HookSpecificOutput.UpdatedInput["timeout"])
	assert.NotContains(t, resp.HookSpecificOutput.UpdatedInput, "NotificationTimeoutSeconds")
	assert.NotContains(t, resp.HookSpecificOutput.UpdatedInput, "WaitMsBeforeAsync")
}

func TestMergeClaudeOverwrite_DropsNotificationTimeoutSeconds(t *testing.T) {
	t.Parallel()

	got := mergeClaudeOverwrite(
		json.RawMessage(`{"command":"ssh host ls"}`),
		map[string]any{
			"CommandLine":                "ssh -n host ls",
			"WaitMsBeforeAsync":          10000,
			"NotificationTimeoutSeconds": 60,
		},
	)
	assert.Equal(t, map[string]any{"command": "ssh -n host ls"}, got)
}
