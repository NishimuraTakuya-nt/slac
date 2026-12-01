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

// fakeAsker は、Asker の偽物。聞かれた質問と、新しく始めたか続きか、session ID、システムプロンプトを記録し、決めた答えを返す。
type fakeAsker struct {
	asked    []string // 「new:質問」か「resume:質問」
	sessions []string
	prompts  []string
	reply    string
	err      error
}

func (a *fakeAsker) Ask(_ context.Context, question, sessionID string, resume bool, systemPrompt string) (string, error) {
	mode := "new"
	if resume {
		mode = "resume"
	}
	a.asked = append(a.asked, mode+":"+question)
	a.sessions = append(a.sessions, sessionID)
	a.prompts = append(a.prompts, systemPrompt)
	return a.reply, a.err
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
			name: "答える", m: question, asker: fakeAsker{reply: "答えです"},
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{"new:質問"}, wantPosts: []string{"D1/2.0:答えです"},
		},
		{
			name: "オーナー以外は答えない", m: Message{Channel: "D1", TS: "2.0", User: "UOTHER", Text: "質問"},
		},
		{
			name: "時間切れ", m: question, asker: fakeAsker{err: context.DeadlineExceeded},
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{"new:質問"},
			wantPosts: []string{"D1/2.0:エラー：10分で終わらなかったので止めました"},
		},
		{
			name: "claude の失敗", m: question, asker: fakeAsker{err: errors.New("Not logged in")},
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{"new:質問"}, wantPosts: []string{"D1/2.0:エラー：Not logged in"},
		},
		{
			name: "投稿に失敗したらエラー文を1回だけ", m: question, asker: fakeAsker{reply: "答えです"}, failPosts: 2,
			wantReacts: []string{"D1/2.0:eyes"}, wantAsked: []string{"new:質問"},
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

// TestHandleSession は、スレッドの外の投稿は新しい会話を始め、同じスレッドの返信はスレッドの session ID の続きとして聞き、
// 別のスレッドは別の session ID になることを確かめる。2通目の前に Bot を作り直し、起動し直しても続けられることも確かめる。
func TestHandleSession(t *testing.T) {
	p, a := &fakePoster{}, &fakeAsker{reply: "答えです"}
	New(testConfig, p, a).Handle(t.Context(), Message{Channel: "D1", TS: "1.0", User: "UOWNER", Text: "1通目"})
	b := New(testConfig, p, a)
	b.Handle(t.Context(), Message{Channel: "D1", TS: "2.0", ThreadTS: "1.0", User: "UOWNER", Text: "2通目"})
	b.Handle(t.Context(), Message{Channel: "D1", TS: "3.0", User: "UOWNER", Text: "別の話"})
	if want := []string{"new:1通目", "resume:2通目", "new:別の話"}; !slices.Equal(a.asked, want) {
		t.Errorf("asked = %q, want %q", a.asked, want)
	}
	if want := []string{sessionIDOf("D1", "1.0"), sessionIDOf("D1", "1.0"), sessionIDOf("D1", "3.0")}; !slices.Equal(a.sessions, want) {
		t.Errorf("sessions = %q, want %q", a.sessions, want)
	}
	if want := []string{"D1/1.0:答えです", "D1/1.0:答えです", "D1/3.0:答えです"}; !slices.Equal(p.posts, want) {
		t.Errorf("posts = %q, want %q", p.posts, want)
	}
}

// TestSessionIDOf は、session ID が UUID v5 で、スレッドごとに決まることを確かめる。
// 期待する値は、Python の uuid.uuid5(UUID("d50a8d92-7fda-483a-b017-d18d7ccb9b9f"), "C1/1.0") で計算したもの。
func TestSessionIDOf(t *testing.T) {
	if got, want := sessionIDOf("C1", "1.0"), "2567c9e5-59ea-5d03-8a97-b2021784c092"; got != want {
		t.Errorf("sessionIDOf(C1, 1.0) = %q, want %q", got, want)
	}
	id := sessionIDOf("C1", "1.0")
	for _, other := range []string{sessionIDOf("C1", "2.0"), sessionIDOf("C2", "1.0")} {
		if other == id {
			t.Errorf("another thread got the same session ID %q", id)
		}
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
