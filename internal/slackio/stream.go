package slackio

import (
	"context"
	"log/slog"
	"strings"

	"github.com/slack-go/slack"

	"github.com/turquoise-mtis/slac/internal/bot"
)

// stream は、chat.startStream で始めた回答のメッセージ。
type stream struct {
	api         *slack.Client
	channel, ts string
}

// StartStream は、chat.startStream で、channel の threadTS のスレッドに、tasks を出した回答のメッセージを始める。
// チャンネルでは、読む人として recipient とワークスペースの ID を渡す（DM では要らない）。
func (c *Conn) StartStream(ctx context.Context, channel, threadTS, recipient string, tasks []bot.Task) (bot.Stream, error) {
	opts := []slack.MsgOption{slack.MsgOptionTS(threadTS), slack.MsgOptionChunks(taskChunks(tasks)...)}
	if !strings.HasPrefix(channel, "D") {
		opts = append(opts, slack.MsgOptionRecipientUserID(recipient), slack.MsgOptionRecipientTeamID(c.teamID))
	}
	_, ts, err := c.api.StartStreamContext(ctx, channel, opts...)
	if err != nil {
		return nil, err
	}
	return &stream{api: c.api, channel: channel, ts: ts}, nil
}

// Update は、chat.appendStream で、タスクを足すか、タスクの状態を変える。
func (s *stream) Update(ctx context.Context, tasks []bot.Task) error {
	_, _, err := s.api.AppendStreamContext(ctx, s.channel, s.ts, slack.MsgOptionChunks(taskChunks(tasks)...))
	return err
}

// Finish は、chat.appendStream で tasks と回答の文を足し、chat.stopStream でメッセージを確定する。
// 文を足せたら、確定に失敗してもエラーにしない。回答は読めて、Slack が10分で確定する。投稿し直すと、回答が2つになる。
func (s *stream) Finish(ctx context.Context, tasks []bot.Task, text string) error {
	chunks := append(taskChunks(tasks), slack.NewMarkdownTextChunk(truncate(text, maxTextRunes)))
	if _, _, err := s.api.AppendStreamContext(ctx, s.channel, s.ts, slack.MsgOptionChunks(chunks...)); err != nil {
		return err
	}
	if _, _, err := s.api.StopStreamContext(ctx, s.channel, s.ts); err != nil {
		slog.Warn("回答のメッセージを確定できませんでした", "channel", s.channel, "ts", s.ts, "err", err)
	}
	return nil
}

// taskChunks は、tasks を、Slack に送る task_update の chunk にする（Task の状態の値は、Slack の値と同じ）。
func taskChunks(tasks []bot.Task) []slack.StreamChunk {
	chunks := make([]slack.StreamChunk, 0, len(tasks))
	for _, t := range tasks {
		chunks = append(chunks, slack.TaskUpdateChunk{
			Type: slack.StreamChunkTaskUpdate, ID: t.ID, Title: t.Title, Status: slack.TaskCardStatus(t.Status),
		})
	}
	return chunks
}
