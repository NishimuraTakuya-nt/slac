package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeClaude は、PATH の先頭に置く偽の claude（Ask は呼ぶたびに PATH から claude を探す）。
// 引数（1行に1つ）と stdin を FAKE_DIR に書き、FAKE_SLEEP があればその秒数だけ待ち、
// FAKE_STDOUT と FAKE_STDERR を出して、FAKE_EXIT で終わる。
// 本物と同じく、SIGINT を受けたら子（sleep）を片付け、何も出さずに終わる。
const fakeClaude = `#!/bin/sh
trap 'kill $pid 2>/dev/null; echo INT > "$FAKE_DIR/signal"; exit 0' INT
printf '%s\n' "$@" > "$FAKE_DIR/args"
cat > "$FAKE_DIR/stdin"
if [ -n "$FAKE_SLEEP" ]; then
	sleep "$FAKE_SLEEP" >/dev/null 2>&1 &
	pid=$!
	wait $pid
fi
printf '%s' "$FAKE_STDOUT"
printf '%s' "$FAKE_STDERR" >&2
exit "$FAKE_EXIT"
`

// 出力の JSON は本物の形から要らない欄を除いたもの。形が変わっていないかは、次で本物を見て比べる：
//
//	echo こんにちは | claude -p --output-format json --tools Read
const (
	okJSON  = `{"type":"result","subtype":"success","is_error":false,"result":"答えです","session_id":"s-1","num_turns":1}`
	errJSON = `{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate","session_id":"s-2"}`
)

// installFakeClaude は、偽の claude を一時ディレクトリに置いて PATH の先頭に足し、そのディレクトリを返す。
func installFakeClaude(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_DIR", dir)
	return dir
}

// mustNew は、New が失敗したらテストを止める。
func mustNew(t *testing.T, opts Options) *Client {
	t.Helper()
	c, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestAsk は、claude に渡す引数と stdin、出力の JSON と失敗の読み分けを確かめる。
func TestAsk(t *testing.T) {
	dir := installFakeClaude(t)
	cc := Options{Timeout: time.Minute}

	tests := []struct{ name, sessionID, stdout, stderr, exit, wantReply, wantSession, wantErr string }{
		{name: "新しい会話", stdout: okJSON, exit: "0", wantReply: "答えです", wantSession: "s-1"},
		{name: "続き", sessionID: "s-1", stdout: okJSON, exit: "0", wantReply: "答えです", wantSession: "s-1"},
		{name: "is_error", stdout: errJSON, exit: "1", wantSession: "s-2", wantErr: "Failed to authenticate"},
		{name: "errors の形が違う", stdout: `{"is_error":true,"result":"Failed","session_id":"s-3","errors":"boom"}`, exit: "1", wantSession: "s-3", wantErr: "Failed"},
		{name: "JSON でない", stderr: "Error: not logged in\n", exit: "1", wantErr: "Error: not logged in"},
		{name: "何も出さない", exit: "1", wantErr: "run claude -p: exit status 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(filepath.Join(dir, "args")) // 前の行の記録を残さない
			_ = os.Remove(filepath.Join(dir, "stdin"))
			t.Setenv("FAKE_STDOUT", tt.stdout)
			t.Setenv("FAKE_STDERR", tt.stderr)
			t.Setenv("FAKE_EXIT", tt.exit)

			reply, session, err := mustNew(t, cc).Ask(t.Context(), "-質問です", tt.sessionID, "")
			if reply != tt.wantReply || session != tt.wantSession {
				t.Errorf("got (%q, %q), want (%q, %q)", reply, session, tt.wantReply, tt.wantSession)
			}
			if (err == nil) != (tt.wantErr == "") || err != nil && err.Error() != tt.wantErr {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}

			if stdin, _ := os.ReadFile(filepath.Join(dir, "stdin")); string(stdin) != "-質問です" {
				t.Errorf("stdin = %q, want the question", stdin)
			}
			// 質問は argv に入らず、Slack に送るツールの拒否と、確認を待たない指定が毎回付く。
			want := "-p\n--output-format\njson\n" +
				"--disallowedTools\nmcp__claude_ai_Slack__slack_send_message,mcp__claude_ai_Slack__slack_schedule_message\n" +
				"--permission-prompts\nnone\n"
			if tt.sessionID != "" {
				want += "--resume\n" + tt.sessionID + "\n"
			}
			if args, _ := os.ReadFile(filepath.Join(dir, "args")); string(args) != want {
				t.Errorf("args = %q, want %q", args, want)
			}
		})
	}
}

// TestAskOptions は、設定で足したツールと引数が、Slack の送るツールの拒否を消さずに付き、
// システムプロンプトが --append-system-prompt で渡ることを確かめる。
func TestAskOptions(t *testing.T) {
	dir := installFakeClaude(t)
	t.Setenv("FAKE_STDOUT", okJSON)
	t.Setenv("FAKE_STDERR", "")
	t.Setenv("FAKE_EXIT", "0")
	cc := Options{Timeout: time.Minute, Args: []string{"--model", "opus"}, DisallowedTools: []string{"Bash"}}

	if _, _, err := mustNew(t, cc).Ask(t.Context(), "質問です", "s-1", "Slack で答える"); err != nil {
		t.Fatal(err)
	}
	want := "-p\n--output-format\njson\n" +
		"--disallowedTools\nmcp__claude_ai_Slack__slack_send_message,mcp__claude_ai_Slack__slack_schedule_message,Bash\n" +
		"--permission-prompts\nnone\n--append-system-prompt\nSlack で答える\n--model\nopus\n--resume\ns-1\n"
	if args, _ := os.ReadFile(filepath.Join(dir, "args")); string(args) != want {
		t.Errorf("args = %q, want %q", args, want)
	}
}

// TestAskTimeout は、上限を過ぎたら claude に SIGINT を送り、context.DeadlineExceeded を返すことを確かめる。
// SIGKILL を送ると、claude が Bash で動かしていたコマンドが残る。
func TestAskTimeout(t *testing.T) {
	dir := installFakeClaude(t)
	t.Setenv("FAKE_SLEEP", "30")
	t.Setenv("FAKE_STDOUT", okJSON) // 止まらなければ、答えを出してしまう
	t.Setenv("FAKE_STDERR", "")
	t.Setenv("FAKE_EXIT", "0")

	// 上限は、偽の claude が trap を張り終える時間より十分長く（テストを並べて負荷が高いと、sh の起動が遅れる）。
	_, _, err := mustNew(t, Options{Timeout: 2 * time.Second}).Ask(t.Context(), "質問です", "", "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want context.DeadlineExceeded", err)
	}
	if sig, _ := os.ReadFile(filepath.Join(dir, "signal")); string(sig) != "INT\n" {
		t.Errorf("signal = %q, want SIGINT", sig)
	}
}

// TestNewReservedArgs は、slac が付ける引数を Options.Args で上書きできないことを確かめる。
func TestNewReservedArgs(t *testing.T) {
	for _, args := range [][]string{
		{"--output-format", "text"}, {"--resume=s-1"}, {"-p"}, {"--disallowed-tools", "Read"}, {"--append-system-prompt", "x"},
	} {
		if _, err := New(Options{Timeout: time.Minute, Args: args}); err == nil {
			t.Errorf("New(%q) = nil error, want an error", args)
		}
	}
	if _, err := New(Options{Timeout: time.Minute, Args: []string{"--model", "opus"}}); err != nil {
		t.Errorf("New(--model opus) = %v, want nil", err)
	}
}
