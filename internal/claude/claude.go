// Package claude は、claude -p を1回ずつ動かし、出力の JSON から回答と session_id を読む。Slack のことは知らない。
// os/exec で claude を起動するのは、このパッケージだけ。
package claude

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// slackSendTools は、設定に関係なく常に拒否する Slack コネクタの送るツール。
// コネクタは本人として投稿するので、照合を通って Bot がまた答え、ループになりうる。
var slackSendTools = []string{
	"mcp__claude_ai_Slack__slack_send_message",
	"mcp__claude_ai_Slack__slack_schedule_message",
}

// Options は、claude -p の動かし方。
type Options struct {
	Timeout         time.Duration // 1回の上限。固まった claude が、呼び出し側のロックを握り続けないため
	Args            []string      // claude に足す引数。slac が付ける引数の後ろに付ける
	DisallowedTools []string      // Slack の送るツールに足して拒否するツール
}

// Client は、Options のとおりに claude -p を動かす。
type Client struct {
	opts Options
}

// reservedArgs は、slac が自分で付ける引数（と、会話の扱いを変える引数）。
// opts.Args で上書きすると、出力の JSON が読めなくなったり、Slack の送るツールの拒否が外れたり、会話の続きが崩れたりするので、書けないようにする。
// --fork-session は続けるたびに session ID を変え、--no-session-persistence は会話を記録しないので、どちらもスレッドの続きが切れる。
var reservedArgs = []string{
	"-p", "--print", "--output-format", "--disallowedTools", "--disallowed-tools", "--permission-prompts",
	"-r", "--resume", "-c", "--continue", "--session-id", "--fork-session", "--no-session-persistence",
	"--append-system-prompt", "--append-system-prompt-file",
}

// noSession は、--resume に渡した ID の会話がないときに、claude が stderr に出す文。
const noSession = "No conversation found with session ID"

// New は、opts で claude -p を動かす Client を返す。opts.Args に reservedArgs があればエラーを返す。
func New(opts Options) (*Client, error) {
	for _, a := range opts.Args {
		if name, _, _ := strings.Cut(a, "="); slices.Contains(reservedArgs, name) {
			return nil, fmt.Errorf("claude arg %s is set by slac and cannot be overridden", name)
		}
	}
	return &Client{opts: opts}, nil
}

// Ask は、起動したディレクトリで claude -p を動かし、回答を返す。
// resume なら sessionID の会話の続きとして聞き、その会話がなければ（claude が古い記録を消した、slac が始めていないスレッドなど）sessionID で新しく始める。
// resume でなければ、sessionID で新しく始める。systemPrompt があれば、claude の既定のシステムプロンプトの後ろに足す。
// エラーは、claude の失敗なら result か stderr の文、時間切れなら context.DeadlineExceeded。
func (c *Client) Ask(ctx context.Context, question, sessionID string, resume bool, systemPrompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.opts.Timeout)
	defer cancel()

	reply, err := c.run(ctx, question, sessionID, resume, systemPrompt)
	if resume && err != nil && strings.Contains(err.Error(), noSession) {
		slog.Info("前の会話が見つからないので、新しい session で始めます", "session_id", sessionID)
		reply, err = c.run(ctx, question, sessionID, false, systemPrompt)
	}
	// 時間切れで止めると、claude は is_error の JSON を出すか、何も出さずに終わり、err になる。err が nil なら、期限を過ぎていても回答を使う。
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", ctx.Err()
	}
	return reply, err
}

// run は、claude -p を1回動かし、回答を返す。resume なら --resume で sessionID の続きを、でなければ --session-id で sessionID を始める。
func (c *Client) run(ctx context.Context, question, sessionID string, resume bool, systemPrompt string) (string, error) {
	// 権限は、ふだんの Claude Code と同じ設定（モード、allow・deny、サンドボックス、MCP）に従う。足すのは slac ならではの2つだけ。
	args := []string{
		"-p",
		"--output-format", "json",
		"--disallowedTools", strings.Join(slices.Concat(slackSendTools, c.opts.DisallowedTools), ","),
		"--permission-prompts", "none",
	}
	if systemPrompt != "" {
		args = append(args, "--append-system-prompt", systemPrompt)
	}
	args = append(args, c.opts.Args...)
	if resume {
		args = append(args, "--resume", sessionID)
	} else {
		args = append(args, "--session-id", sessionID)
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	// 止めるときは SIGKILL ではなく SIGINT を送る。SIGKILL だと claude だけが死に、claude が Bash で動かしていたコマンドが残る。
	// SIGINT なら claude が子を片付けてから終わる（止めるまでの会話は記録に残る）。止まらなければ WaitDelay の後に Go が SIGKILL を送る。
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.Stdin = strings.NewReader(question) // argv に入れると「-」で始まる質問がフラグに読まれる
	// claude が起動したプロセスがパイプを握ったままだと、claude を止めても Wait が戻らず、ロックが外れない。
	cmd.WaitDelay = 10 * time.Second

	reply, got, err := readResult(cmd.Output())
	if got != "" && got != sessionID {
		// claude が続きを別の ID で記録すると（--fork-session のように）、次の返信は、この回の会話を知らない古い会話を続けてしまう。
		slog.Warn("claude が、渡したのと別の session ID を返しました。このスレッドの続きは、この回の会話を引き継ぎません", "want", sessionID, "got", got)
	}
	return reply, err
}

// readResult は、claude -p の stdout を JSON として読み、回答と session_id を返す。
// claude は失敗も result に書き、そのとき終了コードは0でないので、runErr より先に JSON を見る。
func readResult(stdout []byte, runErr error) (reply, sessionID string, err error) {
	var out struct {
		Result    string          `json:"result"`
		SessionID string          `json:"session_id"`
		IsError   bool            `json:"is_error"`
		Subtype   string          `json:"subtype"`
		Errors    json.RawMessage `json:"errors"` // 型が想定と違っても、result と session_id は読めるように
	}
	if json.Unmarshal(stdout, &out) != nil {
		if ee, ok := errors.AsType[*exec.ExitError](runErr); ok && len(ee.Stderr) > 0 {
			return "", "", errors.New(strings.TrimSpace(string(ee.Stderr)))
		}
		if runErr != nil {
			return "", "", fmt.Errorf("run claude -p: %w", runErr)
		}
		return "", "", errors.New("claude -p printed no JSON")
	}
	if out.IsError {
		var errs []string
		_ = json.Unmarshal(out.Errors, &errs) // result が空のエラーで中身が入る。文字列の配列でなければ使わない
		// is_error でも session_id は返すので、同じスレッドで続けられる。文は空でない最初のもの。
		msg := cmp.Or(out.Result, strings.Join(errs, "\n"), out.Subtype, "claude -p reported an error")
		return "", out.SessionID, errors.New(msg)
	}
	return out.Result, out.SessionID, nil
}
