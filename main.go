package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/slack-go/slack"
	"github.com/slack-go/slack/slackevents"
	"github.com/slack-go/slack/socketmode"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// ctx が切れたらすぐシグナルの扱いを既定に戻す。RunContext の後片付けが固まっても、2回目の Ctrl+C で終われる。
	context.AfterFunc(ctx, stop)

	appToken, botToken, owner := os.Getenv("SLACK_APP_TOKEN"), os.Getenv("SLACK_BOT_TOKEN"), os.Getenv("SLACK_OWNER_ID")
	if appToken == "" || botToken == "" || owner == "" {
		slog.Error("環境変数 SLACK_APP_TOKEN、SLACK_BOT_TOKEN、SLACK_OWNER_ID を設定してください")
		os.Exit(1)
	}

	// claude に引き継ぐ前に消す。
	// - ANTHROPIC_*：あると claude -p はサブスクではなく従量課金で動く。
	// - SLACK_*_TOKEN：残すと、claude が起動するフックからも読めてしまう。slack-go には引数で渡したので、もう要らない。
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "SLACK_APP_TOKEN", "SLACK_BOT_TOKEN"} {
		_ = os.Unsetenv(k)
	}

	// slack-go の既定の http.Client には期限がない。投稿が止まると全体のロックが外れないので、期限を付ける。
	httpClient := &http.Client{Timeout: 30 * time.Second}
	api := slack.New(botToken, slack.OptionAppLevelToken(appToken), slack.OptionHTTPClient(httpClient))
	auth, err := api.AuthTestContext(ctx)
	if err != nil {
		slog.Error("auth.test に失敗しました。SLACK_BOT_TOKEN を確かめてください", "err", err)
		os.Exit(1)
	}
	if auth.UserID == owner {
		slog.Error("SLACK_OWNER_ID が Bot 自身の ID です。自分のメンバー ID を設定してください", "owner_id", owner)
		os.Exit(1)
	}

	sm := socketmode.New(api)
	b := &bot{api: api, owner: owner, botID: auth.UserID, sessions: map[string]string{}}
	go b.receive(ctx, sm)

	slog.Info("起動しました", "bot_user_id", auth.UserID, "owner_id", owner)
	// RunContext は切れても自分で張り直し、ctx が切れるか、トークンが無効などでやり直しても無駄なときだけ戻る（nil は返さない）。
	err = sm.RunContext(ctx)
	if ctx.Err() == nil {
		slog.Error("Slack に接続できませんでした。SLACK_APP_TOKEN を確かめてください", "err", err)
		os.Exit(1)
	}
	slog.Info("止めました")
}

// receive は、ctx が切れるまで Socket Mode のイベントを読み、DM とメンションを1件ずつ answer に渡す。
func (b *bot) receive(ctx context.Context, sm *socketmode.Client) {
	// このループの中だけで使うので、ロックは要らない。
	seen := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return
		case evt := <-sm.Events:
			ev, ok := evt.Data.(slackevents.EventsAPIEvent)
			if !ok {
				// hello や切断などは slack-go が扱う。Data がこの型になるのは events_api のときだけ。
				continue
			}
			if err := sm.Ack(*evt.Request); err != nil {
				slog.Warn("ack を送れませんでした", "err", err)
			}
			m, ok := toMessage(ev.InnerEvent.Data)
			if key := m.channel + "/" + m.ts; ok && !seen[key] {
				seen[key] = true
				go b.answer(ctx, m)
			}
		}
	}
}

// toMessage は、Events API の内側のイベントから DM かメンションを取り出す。どちらでもなければ ok は false。
// 照合と本文には e.User と e.Text を使い、e.Message.User は使わない。message_changed などの通知では
// e.User は空だが e.Message.User は本人なので、それを使うと編集やリンク展開のたびにまた答えてしまう。
func toMessage(inner any) (m message, ok bool) {
	switch e := inner.(type) {
	case *slackevents.AppMentionEvent:
		return message{channel: e.Channel, ts: e.TimeStamp, threadTS: e.ThreadTimeStamp,
			user: e.User, text: e.Text, edited: e.Edited != nil}, true
	case *slackevents.MessageEvent: // DM の編集は user が空の message_changed で届き、ignored が捨てる
		return message{channel: e.Channel, ts: e.TimeStamp, threadTS: e.ThreadTimeStamp,
			user: e.User, text: e.Text}, true
	}
	return message{}, false
}
