package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// claudeTimeout は、claude -p 1回の上限。固まった claude が全体のロックを握り続けないため。
const claudeTimeout = 10 * time.Minute

// askClaude は、起動したディレクトリで claude -p を1回動かし、回答と、この会話の session_id を返す。
// sessionID があれば続き。エラーは、claude の失敗なら result か stderr の文、時間切れなら context.DeadlineExceeded。
func askClaude(ctx context.Context, question, sessionID string) (reply, newSessionID string, err error) {
	ctx, cancel := context.WithTimeout(ctx, claudeTimeout)
	defer cancel()

	// --tools は読むだけの道具に絞る（ふだんの ~/.claude の設定に左右されず、手元を書き換えない）。
	// --tools は MCP に効かないので、--disallowedTools mcp__* で claude.ai のコネクタを含む MCP のツールを
	// すべて外す（コネクタが本人として Bot に DM すると、照合を通って Bot がまた答え続ける）。外しても手元の
	// 設定の MCP サーバーのプロセスは立ち上がるので、--strict-mcp-config で起動させない（速く、孫も残らない）。
	args := []string{
		"-p",
		"--output-format", "json",
		"--tools", "Read,Grep,Glob",
		"--disallowedTools", "mcp__*",
		"--strict-mcp-config",
	}
	if sessionID != "" {
		args = append(args, "--resume", sessionID)
	}
	cmd := exec.CommandContext(ctx, "claude", args...)
	cmd.Stdin = strings.NewReader(question) // argv に入れると「-」で始まる質問がフラグに読まれる
	// claude が起動したプロセスがパイプを握ったままだと、claude を止めても Wait が戻らず、ロックが外れない。
	cmd.WaitDelay = 10 * time.Second

	reply, newSessionID, err = readResult(cmd.Output())
	// 時間切れで止めると JSON が出ず err になる。err が nil なら、期限を過ぎていても回答を使う。
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", "", ctx.Err()
	}
	return reply, newSessionID, err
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
