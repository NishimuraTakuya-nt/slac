package slackio

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/slack-go/slack/slackevents"

	"github.com/NishimuraTakuya-nt/slac/internal/bot"
)

// recorder は、bot.Poster と bot.Asker の偽物。答えた先のスレッドだけを記録する。
type recorder struct{ postedTo []string }

func (r *recorder) React(context.Context, string, string, string) error { return nil }

func (r *recorder) Post(_ context.Context, _, threadTS, _ string) error {
	r.postedTo = append(r.postedTo, threadTS)
	return nil
}

func (r *recorder) Ask(context.Context, string, string, string) (string, string, error) {
	return "答え", "s-1", nil
}

// TestToMessage は、Slack の実物の形のイベントを toMessage で変換して bot に渡し、
// オーナーの新しい投稿にだけ答え、返信先がスレッドの最初の投稿になることを確かめる。
// ここが壊れると、自分の回答や編集の通知に答え続ける。
// イベントは socketmode と同じ ParseEvent で作る。
func TestToMessage(t *testing.T) {
	tests := []struct {
		name, event, thread string // thread は答える先のスレッド。空なら答えない
	}{
		{"オーナーの DM", `{"type":"message","channel_type":"im","channel":"D1","user":"UOWNER","text":"質問","ts":"2.0"}`, "2.0"},
		{"スレッドの中の DM", `{"type":"message","channel_type":"im","channel":"D1","user":"UOWNER","text":"続き","ts":"2.0","thread_ts":"1.0"}`, "1.0"},
		{"オーナーのメンション", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> 質問","ts":"2.0"}`, "2.0"},
		{"スレッドの中のメンション", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> 続き","ts":"2.0","thread_ts":"1.0"}`, "1.0"},
		{"オーナー以外", `{"type":"message","channel_type":"im","channel":"D1","user":"UOTHER","text":"質問","ts":"1.0"}`, ""},
		{"Bot 自身の回答", `{"type":"message","channel_type":"im","channel":"D1","user":"UBOT","bot_id":"B1","text":"回答","ts":"2.0","thread_ts":"1.0"}`, ""},
		{"編集の通知", `{"type":"message","subtype":"message_changed","channel_type":"im","channel":"D1","ts":"3.0","message":{"type":"message","user":"UOWNER","text":"直した","ts":"1.0","edited":{"user":"UOWNER","ts":"3.0"}}}`, ""},
		{"削除の通知", `{"type":"message","subtype":"message_deleted","channel_type":"im","channel":"D1","ts":"4.0","deleted_ts":"1.0","previous_message":{"type":"message","user":"UOWNER","text":"質問","ts":"1.0"}}`, ""},
		{"編集したメンション", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> 質問","ts":"1.0","edited":{"user":"UOWNER","ts":"3.0"}}`, ""},
		{"メンションだけ", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> ","ts":"1.0"}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, err := slackevents.ParseEvent(json.RawMessage(`{"type":"event_callback","event":`+tt.event+`}`), slackevents.OptionNoVerifyToken())
			m, ok := toMessage(ev.InnerEvent.Data)
			if err != nil || !ok {
				t.Fatalf("toMessage did not accept %T (parse error: %v)", ev.InnerEvent.Data, err)
			}
			r := &recorder{}
			bot.New(bot.Config{Owner: "UOWNER", BotID: "UBOT", Timeout: time.Minute}, r, r).Handle(t.Context(), m)
			var want []string
			if tt.thread != "" {
				want = []string{tt.thread}
			}
			if strings.Join(r.postedTo, ",") != strings.Join(want, ",") {
				t.Errorf("answered in %q, want %q", r.postedTo, want)
			}
		})
	}
}

// TestTruncate は、上限までは変えず、超えたらルーンで切って注記を足すことを確かめる。
func TestTruncate(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"短い", "答え", "答え"},
		{"ちょうど", strings.Repeat("a", maxTextRunes), strings.Repeat("a", maxTextRunes)},
		{"長い", strings.Repeat("a", maxTextRunes+1), strings.Repeat("a", maxTextRunes) + cutNote},
		{"マルチバイト", strings.Repeat("あ", maxTextRunes+1), strings.Repeat("あ", maxTextRunes) + cutNote},
	}
	for _, tt := range tests {
		got := truncate(tt.in, maxTextRunes)
		if got != tt.want || !utf8.ValidString(got) {
			t.Errorf("%s: got %d runes, want %d runes", tt.name, utf8.RuneCountInString(got), utf8.RuneCountInString(tt.want))
		}
	}
}
