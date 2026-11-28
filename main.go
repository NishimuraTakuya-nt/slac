// slac は、Slack の DM かメンションを受けて手元の claude -p に答えさせ、回答をスレッドに返す1人用の Bot。
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/NishimuraTakuya-nt/slac/internal/bot"
	"github.com/NishimuraTakuya-nt/slac/internal/claude"
	"github.com/NishimuraTakuya-nt/slac/internal/config"
	"github.com/NishimuraTakuya-nt/slac/internal/slackio"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// ctx が切れたらすぐシグナルの扱いを既定に戻す。Slack の接続を閉じるのが固まっても、2回目の Ctrl+C で終われる。
	context.AfterFunc(ctx, stop)

	cfg, err := config.Load(ctx)
	if err != nil {
		fail(false, "設定を読めませんでした。.env を確かめてください", "err", err)
	}

	// claude に引き継ぐ前に消す。
	// - ANTHROPIC_*：あると claude -p はサブスクではなく従量課金で動く。
	// - SLACK_*_TOKEN：claude が起動するフックからも読めてしまうのを防ぐ。
	for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "SLACK_APP_TOKEN", "SLACK_BOT_TOKEN"} {
		_ = os.Unsetenv(k)
	}

	conn := slackio.New(cfg.SlackAppToken, cfg.SlackBotToken)
	botID, err := conn.BotUserID(ctx)
	if err != nil {
		// トークンの誤りは直すまで同じなので起動し直さない。ネットワークの失敗（起動直後でまだつながっていないなど）は起動し直す。
		fail(!slackio.Rejected(err), "auth.test に失敗しました。SLACK_BOT_TOKEN とネットワークを確かめてください", "err", err)
	}
	if botID == cfg.OwnerID {
		fail(false, "SLACK_OWNER_ID が Bot 自身の ID です。自分のメンバー ID を設定してください", "owner_id", cfg.OwnerID)
	}

	asker, err := claude.New(claude.Options{
		Timeout:         cfg.Claude.Timeout,
		Args:            cfg.Claude.Args,
		DisallowedTools: cfg.Claude.DisallowedTools,
	})
	if err != nil {
		fail(false, "SLAC_CLAUDE_ARGS を確かめてください", "err", err)
	}
	b := bot.New(bot.Config{Owner: cfg.OwnerID, BotID: botID, Timeout: cfg.Claude.Timeout}, conn, asker)

	slog.Info("起動しました", "bot_user_id", botID, "owner_id", cfg.OwnerID,
		"claude_timeout", cfg.Claude.Timeout, "claude_args", cfg.Claude.Args, "disallowed_tools", cfg.Claude.DisallowedTools)
	err = conn.Run(ctx, b.Handle)
	if ctx.Err() == nil {
		// Run が自分から戻るのは、トークンが無効など、張り直しても無駄なときだけ。
		fail(false, "Slack に接続できませんでした。SLACK_APP_TOKEN を確かめてください", "err", err)
	}
	slog.Info("止めました")
}

// fail は、msg をログに出して終わる。
// retry なら終了コード1で終わり、起動し直させる（ネットワークの失敗など、時間をおけば直りうるとき）。
func fail(retry bool, msg string, args ...any) {
	slog.Error(msg, args...)
	if retry {
		os.Exit(1)
	}
	os.Exit(0)
}
