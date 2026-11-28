package bot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePoster は、Poster の偽物。リアクションと投稿を「channel/ts:中身」の形で記録する。failPosts 回まで Post を失敗させる。
type fakePoster struct {
	mu        sync.Mutex
	reacts    []string
	posts     []string
	failPosts int
}

func (p *fakePoster) React(_ context.Context, channel, ts, name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reacts = append(p.reacts, channel+"/"+ts+":"+name)
	return nil
}

func (p *fakePoster) Post(_ context.Context, channel, threadTS, text string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.posts = append(p.posts, channel+"/"+threadTS+":"+text)
	if p.failPosts > 0 {
		p.failPosts--
		return errors.New("msg_too_long")
	}
	return nil
}

// fakeAsker は、Asker の偽物。聞かれた質問と session_id、システムプロンプトを記録し、決めた答えを返す。
type fakeAsker struct {
	asked     []string // 「session_id:質問」
	prompts   []string
	reply     string
	sessionID string
	err       error
}

func (a *fakeAsker) Ask(_ context.Context, question, sessionID, systemPrompt string) (string, string, error) {
	a.asked = append(a.asked, sessionID+":"+question)
	a.prompts = append(a.prompts, systemPrompt)
	return a.reply, a.sessionID, a.err
}

var testConfig = Config{Owner: "UOWNER", BotID: "UBOT", Timeout: 10 * time.Minute}

// TestHandle は、1件の投稿に :eyes: を付け、claude に1回聞き、スレッドに1回答えることと、答えない投稿や失敗の扱いを確かめる。
func TestHandle(t *testing.T) {
	question := Message{Channel: "D1", TS: "2.0", User: "UOWNER", Text: "<@UBOT> 質問"}
	tests := []struct {
		name       string
		m          Message
		asker      fakeAsker
		failPosts  int
		wantAsked  []string
		wantPosts  []string
		wantReacts []string
	}{
		{
			name: "答える", m: question, asker: fakeAsker{reply: "答えです", sessionID: "s-1"},
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{":質問"}, wantPosts: []string{"D1/2.0:答えです"},
		},
		{
			name: "オーナー以外は答えない", m: Message{Channel: "D1", TS: "2.0", User: "UOTHER", Text: "質問"},
		},
		{
			name: "最初の質問で時間切れ", m: question, asker: fakeAsker{err: context.DeadlineExceeded},
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{":質問"},
			wantPosts: []string{"D1/2.0:エラー：10分で終わらなかったので止めました（このスレッドの続きは、新しい session になります）"},
		},
		{
			name: "claude の失敗", m: question, asker: fakeAsker{err: errors.New("Not logged in")},
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{":質問"}, wantPosts: []string{"D1/2.0:エラー：Not logged in"},
		},
		{
			name: "投稿に失敗したらエラー文を1回だけ", m: question, asker: fakeAsker{reply: "答えです"}, failPosts: 2,
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{":質問"},
			wantPosts: []string{"D1/2.0:答えです", "D1/2.0:エラー：回答を投稿できませんでした（msg_too_long）"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakePoster{failPosts: tt.failPosts}
			a := tt.asker
			New(testConfig, p, &a).Handle(t.Context(), tt.m)
			if !slices.Equal(p.reacts, tt.wantReacts) || !slices.Equal(a.asked, tt.wantAsked) || !slices.Equal(p.posts, tt.wantPosts) {
				t.Errorf("reacts = %q, asked = %q, posts = %q\nwant %q, %q, %q",
					p.reacts, a.asked, p.posts, tt.wantReacts, tt.wantAsked, tt.wantPosts)
			}
		})
	}
}

// TestHandlePrompt は、決まった文に、返信するスレッド（スレッドの中の投稿なら最初の投稿）の場所を足して渡すことを確かめる。
func TestHandlePrompt(t *testing.T) {
	a := &fakeAsker{reply: "答えです"}
	New(testConfig, &fakePoster{}, a).Handle(t.Context(), Message{Channel: "C1", TS: "2.0", ThreadTS: "1.0", User: "UOWNER", Text: "続き"})
	if len(a.prompts) != 1 || !strings.HasPrefix(a.prompts[0], systemPrompt) ||
		!strings.Contains(a.prompts[0], "channel C1、thread_ts 1.0") {
		t.Errorf("prompts = %q, want the fixed prompt and the thread C1/1.0", a.prompts)
	}
}

// TestHandleResume は、同じスレッドの2通目が、1通目の session_id で続きとして聞かれることを確かめる。
func TestHandleResume(t *testing.T) {
	p, a := &fakePoster{}, &fakeAsker{reply: "答えです", sessionID: "s-1"}
	b := New(testConfig, p, a)
	b.Handle(t.Context(), Message{Channel: "D1", TS: "1.0", User: "UOWNER", Text: "1通目"})
	b.Handle(t.Context(), Message{Channel: "D1", TS: "2.0", ThreadTS: "1.0", User: "UOWNER", Text: "2通目"})
	b.Handle(t.Context(), Message{Channel: "D1", TS: "3.0", User: "UOWNER", Text: "別の話"})
	if want := []string{":1通目", "s-1:2通目", ":別の話"}; !slices.Equal(a.asked, want) {
		t.Errorf("asked = %q, want %q", a.asked, want)
	}
	if want := []string{"D1/1.0:答えです", "D1/1.0:答えです", "D1/3.0:答えです"}; !slices.Equal(p.posts, want) {
		t.Errorf("posts = %q, want %q", p.posts, want)
	}

	// 続きの会話で時間切れになっても、対応表の session_id は残るので、新しい session になるとは書かない。
	a.err, a.sessionID = context.DeadlineExceeded, ""
	b.Handle(t.Context(), Message{Channel: "D1", TS: "4.0", ThreadTS: "1.0", User: "UOWNER", Text: "3通目"})
	if got, want := p.posts[len(p.posts)-1], "D1/1.0:エラー：10分で終わらなかったので止めました"; got != want {
		t.Errorf("last post = %q, want %q", got, want)
	}
}

// TestIgnored は、答えない投稿の判定を確かめる。Slack の実物のイベントからの判定は、slackio のテストで確かめる。
func TestIgnored(t *testing.T) {
	tests := []struct {
		name string
		m    Message
		want bool
	}{
		{"オーナーの質問", Message{User: "UOWNER", Text: "質問"}, false},
		{"オーナー以外", Message{User: "UOTHER", Text: "質問"}, true},
		{"user が空の通知", Message{Text: "直した"}, true},
		{"編集したメンション", Message{User: "UOWNER", Text: "<@UBOT> 質問", Edited: true}, true},
		{"メンションだけ", Message{User: "UOWNER", Text: "<@UBOT> "}, true},
	}
	for _, tt := range tests {
		if got := ignored(tt.m, "UOWNER", stripMention(tt.m.Text, "UBOT")); got != tt.want {
			t.Errorf("%s: ignored = %v, want %v", tt.name, got, tt.want)
		}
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
