package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/slack-go/slack"
)

// bot は、Bot の状態。パッケージの変数は作らず、状態はここに集める（重複排除の map だけは receive の中）。
type bot struct {
	api    *slack.Client
	owner  string       // 答える相手（SLACK_OWNER_ID）
	botID  string       // Bot 自身のユーザー ID（auth.test で取る）
	claude claudeConfig // claude -p の動かし方（SLAC_CLAUDE_TIMEOUT など）

	// mu は、claude を全体で1本ずつ動かす。同じ会話を同時に --resume すると記録が欠けるため。
	// スレッドごとにしないのは、1人用で同時に聞くことが少なく、ロック1つのほうが単純だから。
	mu sync.Mutex
	// sessions は、channel とスレッドの ts → claude の session_id。mu の中でだけ読み書きし、再起動で消える。
	sessions map[string]string
}

// message は、DM かメンション1件のうち、答えるのに使う部分。
type message struct {
	channel, ts, user, text string
	threadTS                string // スレッドの中の投稿なら、スレッドの最初の投稿の ts
	edited                  bool   // メンションを含む投稿を編集すると、app_mention がもう一度届く
}

const (
	// maxAnswerRunes は、投稿する回答の上限。markdown_text は12,000字までだが数え方を確かめていないので余裕を
	// 見る。UTF-16 で数えるなら絵文字の多い回答は超えうるが、そのときは post がエラーの文を投稿する。
	maxAnswerRunes = 11000
	cutNote        = "\n\n（長いので切りました）"
	maxErrorRunes  = 500 // エラーの文としてスレッドに返す部分の上限
)

// answer は、message を claude に聞き、回答をスレッドに投稿する。答えない投稿なら何もしない。
func (b *bot) answer(ctx context.Context, m message) {
	question := stripMention(m.text, b.botID)
	if ignored(m, b.owner, question) {
		return
	}
	if err := b.api.AddReactionContext(ctx, "eyes", slack.NewRefToMessage(m.channel, m.ts)); err != nil {
		slog.Warn(":eyes: を付けられませんでした", "channel", m.channel, "ts", m.ts, "err", err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	// 対応表はロックを取ってから読む。先に読むと、新しいスレッドに続けて2通送ったとき、2通目も
	// 新しい会話として始まり、会話が2つに割れる。
	thread := threadOf(m)
	key := m.channel + "/" + thread
	prev := b.sessions[key]
	slog.Info("claude に聞きます", "channel", m.channel, "thread_ts", thread, "resume", prev != "")
	reply, sessionID, err := askClaude(ctx, b.claude, question, prev)
	if sessionID != "" {
		b.sessions[key] = sessionID
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reply = "エラー：" + durationText(b.claude.Timeout) + "で終わらなかったので止めました"
	case err != nil:
		reply = "エラー：" + truncate(err.Error(), maxErrorRunes)
	default:
		reply = truncate(reply, maxAnswerRunes)
	}
	b.post(ctx, m.channel, thread, reply)
}

// stripMention は、本文から Bot へのメンション（<@Bot の ID>）だけを消し、前後の空白を取る。
func stripMention(text, botID string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "<@"+botID+">", ""))
}

// ignored は、答えない投稿かを返す。オーナー以外（Bot 自身の回答と、user が空の編集・削除の通知を含む）、
// 編集したメンション、メンションだけで質問のない投稿には答えない。
func ignored(m message, owner, question string) bool {
	return m.user != owner || m.edited || question == ""
}

// threadOf は、返信先のスレッドの ts を返す。スレッドの外の投稿なら、その投稿からスレッドを始める。
func threadOf(m message) string {
	if m.threadTS != "" {
		return m.threadTS
	}
	return m.ts
}

// truncate は、n ルーンを超える文を切り、切ったことを末尾に書く。
func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + cutNote
	}
	return s
}

// durationText は、d を「10分」のように日本語で書く。分で割り切れなければ 1m30s のような Go の書き方にする。
func durationText(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d分", int(d.Minutes()))
	}
	return d.String()
}

// post は、text を markdown_text でスレッドに投稿する。失敗したら、何も返らないままにしないよう、短いエラー文を
// 1回だけ投稿し直す。空の回答は Slack が断るので、エラー文の投稿になる（claude の回答が空かどうかはわざと見ない）。
func (b *bot) post(ctx context.Context, channel, thread, text string) {
	send := func(t string) error {
		_, _, err := b.api.PostMessageContext(ctx, channel, slack.MsgOptionTS(thread), slack.MsgOptionMarkdownText(t))
		return err
	}
	if err := send(text); err != nil {
		slog.Error("回答を投稿できませんでした", "channel", channel, "thread_ts", thread, "err", err)
		if err := send("エラー：回答を投稿できませんでした（" + err.Error() + "）"); err != nil {
			slog.Error("エラーの文も投稿できませんでした", "channel", channel, "thread_ts", thread, "err", err)
		}
	}
}
