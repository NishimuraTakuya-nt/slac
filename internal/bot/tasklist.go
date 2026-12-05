package bot

import (
	"fmt"
	"strings"
)

// ToolEvent は、claude がツールを使い始めた、または使い終わったことを表す。
type ToolEvent struct {
	ID     string // ツールの呼び出しの ID。始めと終わりを結びつける
	Name   string // ツールの名前。始めのときだけ入る
	Done   bool
	Failed bool
}

// Task は、回答のメッセージに出すタスク1つ。claude が使ったツール1回を表す。Slack では、カード1枚に見える。
type Task struct {
	ID, Title string
	Status    TaskStatus
}

// TaskStatus は、タスクの状態。
type TaskStatus string

const (
	TaskRunning TaskStatus = "in_progress"
	TaskDone    TaskStatus = "complete"
	TaskFailed  TaskStatus = "error"
)

// taskList は、回答のメッセージに出すタスクの帳簿。claude のツールの始めと終わりをタスクに反映し、
// まだ Slack に書いていないタスクを覚えておく。Slack には書かず、ロックも持たない（同時に使うときは、progress がロックで守る）。
type taskList struct {
	tasks   []Task         // 出すタスク。並びはツールを使った順
	index   map[string]int // ツールの呼び出しの ID → tasks の位置
	changed map[int]bool   // まだ Slack に書いていない tasks の位置
	others  int            // 上限を超えて、タスクにしなかったツールの数
}

func newTaskList() taskList {
	return taskList{index: map[string]int{}, changed: map[int]bool{}}
}

const (
	// maxTasks は、1つの回答に出すタスクの上限（最後の1つは「ほか N 回」）。
	// Slack は、1つのメッセージでタスクの ID を50個までしか受け付けない（超えた分は捨てる）。それより少なくして、回答が長くなりすぎないようにする。
	maxTasks = 30
	// othersID は、上限を超えたツールをまとめるタスクの ID。
	othersID = "others"
)

// apply は、ツールの始めか終わりの知らせ ev をタスクに反映する。タスクが変わったら true を返す。
// 始めは、タスクを進行中で足す（上限を超えたら、最後のタスク「ほか N 回」の数を増やす）。終わりは、そのタスクを完了か失敗にする。
// 同じツールの2回目の始めと、「ほか N 回」にまとめたツールの終わりでは、何も変えない。
func (l *taskList) apply(ev ToolEvent) bool {
	if ev.Done {
		i, ok := l.index[ev.ID]
		if !ok {
			return false // 上限を超えて「ほか N 回」にまとめたツール
		}
		l.tasks[i].Status = TaskDone
		if ev.Failed {
			l.tasks[i].Status = TaskFailed
		}
		l.changed[i] = true
		return true
	}

	if _, ok := l.index[ev.ID]; ok {
		return false
	}

	if len(l.tasks) < maxTasks-1 {
		l.index[ev.ID] = len(l.tasks)
		l.tasks = append(l.tasks, Task{ID: fmt.Sprintf("t%d", len(l.tasks)+1), Title: toolTitle(ev.Name), Status: TaskRunning})
		l.changed[len(l.tasks)-1] = true
		return true
	}

	if len(l.tasks) < maxTasks {
		l.tasks = append(l.tasks, Task{ID: othersID, Status: TaskRunning})
	}
	l.others++
	l.tasks[maxTasks-1].Title = fmt.Sprintf("ほか %d 回", l.others)
	l.changed[maxTasks-1] = true
	return true
}

// takeChanged は、まだ Slack に書いていないタスクを、並びどおりに取り出し、書いたことにする。
func (l *taskList) takeChanged() []Task {
	var tasks []Task
	for i, t := range l.tasks {
		if l.changed[i] {
			tasks = append(tasks, t)
		}
	}
	clear(l.changed)
	return tasks
}

// finishRunning は、終わりの知らせが来ていないタスクを、ok なら完了、そうでなければ失敗にする。
// claude が答え終わったとき（ok）と、時間切れなどで止まったときに使う。
func (l *taskList) finishRunning(ok bool) {
	for i := range l.tasks {
		if l.tasks[i].Status == TaskRunning {
			l.tasks[i].Status = TaskFailed
			if ok {
				l.tasks[i].Status = TaskDone
			}
			l.changed[i] = true
		}
	}
}

// toolTitle は、ツールの名前から、タスクの見出しを作る。ツールの入力（コマンドやパス）は出さない。
// MCP のツール（mcp__<サーバー>__<ツール>）は「<サーバー> の <ツール>」にする（claude.ai のコネクタは claude_ai_ を除く）。
func toolTitle(name string) string {
	if name == "" {
		return "ツール"
	}
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return name
	}
	server, tool, ok := strings.Cut(rest, "__")
	if !ok || server == "" || tool == "" {
		return name
	}
	return strings.ReplaceAll(strings.TrimPrefix(server, "claude_ai_"), "_", " ") + ": " + tool
}
