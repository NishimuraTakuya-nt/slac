package bot

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// fullTaskList は、タスクにできる上限（maxTasks-1 個）まで、終わったツールのタスクが並んだ帳簿を返す。
// 変わったタスクは取り出してあるので、次の takeChanged には、この後に変わったタスクだけが出る。
func fullTaskList() taskList {
	l := newTaskList()
	for i := range maxTasks - 1 {
		l.apply(ToolEvent{ID: fmt.Sprint(i), Name: "Read"})
		l.apply(ToolEvent{ID: fmt.Sprint(i), Done: true})
	}
	l.takeChanged()
	return l
}

func TestTaskListApply(t *testing.T) {
	t.Run("ツールを使い始めたら、進行中のタスクを、使った順に t1、t2 と足し、true を返す", func(t *testing.T) {
		l := newTaskList()

		changed1 := l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		changed2 := l.apply(ToolEvent{ID: "u2", Name: "mcp__esa__esa_get_post"})

		if !changed1 || !changed2 {
			t.Errorf("apply = %v, %v, want true, true", changed1, changed2)
		}
		want := []Task{
			{ID: "t1", Title: "Bash", Status: TaskRunning},
			{ID: "t2", Title: "esa: esa_get_post", Status: TaskRunning},
		}
		if diff := cmp.Diff(want, l.takeChanged()); diff != "" {
			t.Errorf("タスク (-want +got):\n%s", diff)
		}
	})

	t.Run("ツールが終わったら、そのタスクを完了にし、失敗したなら失敗にする", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.apply(ToolEvent{ID: "u2", Name: "Read"})
		l.takeChanged()

		changed1 := l.apply(ToolEvent{ID: "u1", Done: true})
		changed2 := l.apply(ToolEvent{ID: "u2", Done: true, Failed: true})

		if !changed1 || !changed2 {
			t.Errorf("apply = %v, %v, want true, true", changed1, changed2)
		}
		want := []Task{
			{ID: "t1", Title: "Bash", Status: TaskDone},
			{ID: "t2", Title: "Read", Status: TaskFailed},
		}
		if diff := cmp.Diff(want, l.takeChanged()); diff != "" {
			t.Errorf("タスク (-want +got):\n%s", diff)
		}
	})

	t.Run("同じツールの始めがもう一度来たら、タスクを足さず、false を返す", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.takeChanged()

		changed := l.apply(ToolEvent{ID: "u1", Name: "Bash"})

		if changed {
			t.Error("apply = true, want false")
		}
		if got := l.takeChanged(); len(got) != 0 {
			t.Errorf("変わったタスク = %+v, want なし", got)
		}
	})

	t.Run("上限を超えたツールは、最後のタスク「ほか N 回」にまとめる", func(t *testing.T) {
		l := newTaskList()

		for i := range maxTasks + 1 { // タスクにできるのは maxTasks-1 回まで。残りの2回が「ほか」になる
			l.apply(ToolEvent{ID: fmt.Sprint(i), Name: "Read"})
		}

		got := l.takeChanged()
		if len(got) != maxTasks {
			t.Fatalf("タスクの数 = %d, want %d", len(got), maxTasks)
		}
		want := []Task{
			{ID: fmt.Sprintf("t%d", maxTasks-1), Title: "Read", Status: TaskRunning},
			{ID: othersID, Title: "ほか 2 回", Status: TaskRunning},
		}
		if diff := cmp.Diff(want, got[maxTasks-2:]); diff != "" {
			t.Errorf("最後の2つのタスク (-want +got):\n%s", diff)
		}
	})

	t.Run("「ほか N 回」にまとめるツールがまた始まったら、その数を増やし、true を返す", func(t *testing.T) {
		l := fullTaskList()
		l.apply(ToolEvent{ID: "x1", Name: "Read"})
		l.takeChanged()

		changed := l.apply(ToolEvent{ID: "x2", Name: "Read"})

		if !changed {
			t.Error("apply = false, want true")
		}
		if diff := cmp.Diff([]Task{{ID: othersID, Title: "ほか 2 回", Status: TaskRunning}}, l.takeChanged()); diff != "" {
			t.Errorf("変わったタスク (-want +got):\n%s", diff)
		}
	})

	t.Run("「ほか N 回」にまとめたツールが終わっても、タスクを変えず、false を返す", func(t *testing.T) {
		l := fullTaskList()
		l.apply(ToolEvent{ID: "x1", Name: "Read"})
		l.takeChanged()

		changed := l.apply(ToolEvent{ID: "x1", Done: true})

		if changed {
			t.Error("apply = true, want false")
		}
		if got := l.takeChanged(); len(got) != 0 {
			t.Errorf("変わったタスク = %+v, want なし", got)
		}
	})
}

func TestTaskListTakeChanged(t *testing.T) {
	t.Run("変わったタスクだけを、知らせの順ではなく、タスクの並びどおりに取り出す", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.apply(ToolEvent{ID: "u2", Name: "Read"})
		l.apply(ToolEvent{ID: "u3", Name: "Grep"})
		l.takeChanged()
		l.apply(ToolEvent{ID: "u3", Done: true})
		l.apply(ToolEvent{ID: "u1", Done: true})

		got := l.takeChanged()

		want := []Task{
			{ID: "t1", Title: "Bash", Status: TaskDone},
			{ID: "t3", Title: "Grep", Status: TaskDone},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("取り出したタスク (-want +got):\n%s", diff)
		}
	})

	t.Run("取り出す前に同じタスクが何回変わっても、取り出すのは今の状態の1つだけ", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.apply(ToolEvent{ID: "u1", Done: true})

		got := l.takeChanged()

		if diff := cmp.Diff([]Task{{ID: "t1", Title: "Bash", Status: TaskDone}}, got); diff != "" {
			t.Errorf("取り出したタスク (-want +got):\n%s", diff)
		}
	})

	t.Run("一度取り出したタスクは、次に変わるまで取り出さない", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.takeChanged()

		got := l.takeChanged()

		if len(got) != 0 {
			t.Errorf("取り出したタスク = %+v, want なし", got)
		}
	})
}

func TestTaskListFinishRunning(t *testing.T) {
	t.Run("ok なら、終わっていないタスクを完了にする。終わったタスクは変えない", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.apply(ToolEvent{ID: "u2", Name: "Read"})
		l.apply(ToolEvent{ID: "u2", Done: true, Failed: true})
		l.takeChanged()

		l.finishRunning(true)

		if diff := cmp.Diff([]Task{{ID: "t1", Title: "Bash", Status: TaskDone}}, l.takeChanged()); diff != "" {
			t.Errorf("変わったタスク (-want +got):\n%s", diff)
		}
	})

	t.Run("ok でなければ、終わっていないタスクを失敗にする。終わったタスクは変えない", func(t *testing.T) {
		l := newTaskList()
		l.apply(ToolEvent{ID: "u1", Name: "Bash"})
		l.apply(ToolEvent{ID: "u2", Name: "Read"})
		l.apply(ToolEvent{ID: "u2", Done: true})
		l.takeChanged()

		l.finishRunning(false)

		if diff := cmp.Diff([]Task{{ID: "t1", Title: "Bash", Status: TaskFailed}}, l.takeChanged()); diff != "" {
			t.Errorf("変わったタスク (-want +got):\n%s", diff)
		}
	})

	t.Run("「ほか N 回」のタスクは、終わりの知らせでは変わらないので、ここで ok に合わせる", func(t *testing.T) {
		l := fullTaskList()
		l.apply(ToolEvent{ID: "x1", Name: "Read"})
		l.apply(ToolEvent{ID: "x1", Done: true})
		l.takeChanged()

		l.finishRunning(true)

		if diff := cmp.Diff([]Task{{ID: othersID, Title: "ほか 1 回", Status: TaskDone}}, l.takeChanged()); diff != "" {
			t.Errorf("変わったタスク (-want +got):\n%s", diff)
		}
	})
}

func TestToolTitle(t *testing.T) {
	for _, tt := range []struct{ name, want string }{
		{"Bash", "Bash"},
		{"mcp__claude_ai_Slack__slack_read_thread", "Slack: slack_read_thread"},     // claude.ai のコネクタは claude_ai_ を除く
		{"mcp__claude_ai_Google_Drive__search_files", "Google Drive: search_files"}, // _ は空白にする
		{"mcp__esa__esa_get_post", "esa: esa_get_post"},
		{"mcp__broken", "mcp__broken"}, // 形が違えばそのまま
		{"", "ツール"},
	} {
		if got := toolTitle(tt.name); got != tt.want {
			t.Errorf("toolTitle(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}
