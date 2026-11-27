package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/slack-go/slack/slackevents"
)

// TestIgnored は、オーナーの新しい投稿だけに答え、返信先がスレッドの最初の投稿になることを確かめる。ここが
// 壊れると、自分の回答や編集の通知に答え続ける。イベントは socketmode と同じ ParseEvent で、実物の形の JSON から作る。
func TestIgnored(t *testing.T) {
	const owner, botID = "UOWNER", "UBOT"
	tests := []struct {
		name, event, thread string // thread は、答える投稿の返信先
		ignore              bool
	}{
		{"オーナーの DM", `{"type":"message","channel_type":"im","channel":"D1","user":"UOWNER","text":"質問","ts":"2.0"}`, "2.0", false},
		{"スレッドの中の DM", `{"type":"message","channel_type":"im","channel":"D1","user":"UOWNER","text":"続き","ts":"2.0","thread_ts":"1.0"}`, "1.0", false},
		{"オーナーのメンション", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> 質問","ts":"2.0"}`, "2.0", false},
		{"スレッドの中のメンション", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> 続き","ts":"2.0","thread_ts":"1.0"}`, "1.0", false},
		{"オーナー以外", `{"type":"message","channel_type":"im","channel":"D1","user":"UOTHER","text":"質問","ts":"1.0"}`, "", true},
		{"Bot 自身の回答", `{"type":"message","channel_type":"im","channel":"D1","user":"UBOT","bot_id":"B1","text":"回答","ts":"2.0","thread_ts":"1.0"}`, "", true},
		{"編集の通知", `{"type":"message","subtype":"message_changed","channel_type":"im","channel":"D1","ts":"3.0","message":{"type":"message","user":"UOWNER","text":"直した","ts":"1.0","edited":{"user":"UOWNER","ts":"3.0"}}}`, "", true},
		{"削除の通知", `{"type":"message","subtype":"message_deleted","channel_type":"im","channel":"D1","ts":"4.0","deleted_ts":"1.0","previous_message":{"type":"message","user":"UOWNER","text":"質問","ts":"1.0"}}`, "", true},
		{"編集したメンション", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> 質問","ts":"1.0","edited":{"user":"UOWNER","ts":"3.0"}}`, "", true},
		{"メンションだけ", `{"type":"app_mention","channel":"C1","user":"UOWNER","text":"<@UBOT> ","ts":"1.0"}`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev, err := slackevents.ParseEvent(json.RawMessage(`{"type":"event_callback","event":`+tt.event+`}`), slackevents.OptionNoVerifyToken())
			m, ok := toMessage(ev.InnerEvent.Data)
			if err != nil || !ok {
				t.Fatalf("toMessage did not accept %T (parse error: %v)", ev.InnerEvent.Data, err)
			}
			if got := ignored(m, owner, stripMention(m.text, botID)); got != tt.ignore {
				t.Errorf("ignored = %v, want %v", got, tt.ignore)
			}
			if got := threadOf(m); !tt.ignore && got != tt.thread {
				t.Errorf("threadOf = %q, want %q", got, tt.thread)
			}
		})
	}
}

// TestStripMention は、Bot へのメンションだけを消し、前後の空白を取ることを確かめる。
func TestStripMention(t *testing.T) {
	tests := []struct{ text, want string }{
		{"<@UBOT> 質問です", "質問です"},
		{"  質問です <@UBOT>\n", "質問です"},
		{"<@UOTHER> と <@UBOT> の違い", "<@UOTHER> と  の違い"},
		{"<@UBOT>", ""},
	}
	for _, tt := range tests {
		if got := stripMention(tt.text, "UBOT"); got != tt.want {
			t.Errorf("stripMention(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

// TestTruncate は、上限までは変えず、超えたらルーンで切って注記を足すことを確かめる。
func TestTruncate(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"短い", "答え", "答え"},
		{"ちょうど", strings.Repeat("a", maxAnswerRunes), strings.Repeat("a", maxAnswerRunes)},
		{"長い", strings.Repeat("a", maxAnswerRunes+1), strings.Repeat("a", maxAnswerRunes) + cutNote},
		{"マルチバイト", strings.Repeat("あ", maxAnswerRunes+1), strings.Repeat("あ", maxAnswerRunes) + cutNote},
	}
	for _, tt := range tests {
		got := truncate(tt.in, maxAnswerRunes)
		if got != tt.want || !utf8.ValidString(got) {
			t.Errorf("%s: got %d runes, want %d runes", tt.name, utf8.RuneCountInString(got), utf8.RuneCountInString(tt.want))
		}
	}
}

// TestDurationText は、時間切れの文に使う上限の書き方を確かめる。
func TestDurationText(t *testing.T) {
	for _, tt := range []struct {
		in   time.Duration
		want string
	}{
		{10 * time.Minute, "10分"},
		{90 * time.Second, "1m30s"},
		{30 * time.Second, "30s"},
	} {
		if got := durationText(tt.in); got != tt.want {
			t.Errorf("durationText(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
