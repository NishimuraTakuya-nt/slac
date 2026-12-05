package claude

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/turquoise-mtis/slac/internal/bot"
)

// result は、stream-json の最後の result のうち、slac が読む部分。--output-format json の出力と同じ欄。
type result struct {
	Result    string          `json:"result"`
	SessionID string          `json:"session_id"`
	IsError   bool            `json:"is_error"`
	Subtype   string          `json:"subtype"`
	Errors    json.RawMessage `json:"errors"` // 型が想定と違っても、result と session_id は読めるように
}

// event は、stream-json の出力の1行（イベント）のうち、slac が読む部分。
// system（フックや init など）や rate_limit_event のように、slac が使わないイベントは読み飛ばす。
type event struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"` // 文字列のこともある
	} `json:"message"`
	result
}

// block は、assistant と user のイベントの content の要素のうち、ツールの始めと終わりを知るのに使う部分。
// ツールの入力（コマンドやファイルの中身）は読まない。
type block struct {
	Type      string `json:"type"`
	ID        string `json:"id"`          // tool_use の ID
	Name      string `json:"name"`        // tool_use のツールの名前
	ToolUseID string `json:"tool_use_id"` // tool_result が結果を返す tool_use の ID
	IsError   bool   `json:"is_error"`    // tool_result が失敗か
}

// readStream は、claude -p の stream-json の出力を終わりまで読み、ツールの始め（assistant の tool_use）と
// 終わり（user の tool_result）を onTool に知らせ、最後の result を返す。result がなければ nil。
// 1行が数十KB を超えることがあるので、行ではなく JSON の値ごとに読む。
func readStream(r io.Reader, onTool func(bot.ToolEvent)) (*result, error) {
	dec := json.NewDecoder(r)
	var last *result
	for {
		var e event
		if err := dec.Decode(&e); err == io.EOF {
			return last, nil
		} else if err != nil {
			return last, err
		}

		switch e.Type {
		case "assistant", "user":
			var blocks []block
			if json.Unmarshal(e.Message.Content, &blocks) != nil {
				continue // content が文字列のとき
			}
			for _, b := range blocks {
				switch {
				case e.Type == "assistant" && b.Type == "tool_use":
					onTool(bot.ToolEvent{ID: b.ID, Name: b.Name})
				case e.Type == "user" && b.Type == "tool_result":
					onTool(bot.ToolEvent{ID: b.ToolUseID, Done: true, Failed: b.IsError})
				}
			}
		case "result":
			last = &e.result
		}
	}
}

// answer は、最後の result と、claude の終わり方から、回答と session_id を返す。
// claude は失敗も result に書き、そのとき終了コードは0でないので、runErr より先に result を見る。
func answer(out *result, readErr error, stderr string, runErr error) (reply, sessionID string, err error) {
	if out == nil {
		if runErr != nil {
			if msg := strings.TrimSpace(stderr); msg != "" {
				return "", "", errors.New(msg)
			}
			return "", "", fmt.Errorf("run claude -p: %w", runErr)
		}
		if readErr != nil {
			return "", "", fmt.Errorf("read claude -p output: %w", readErr)
		}
		return "", "", errors.New("claude -p printed no result")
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
