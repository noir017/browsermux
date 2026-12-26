package backend

import (
	"testing"
	"time"
)

// 确认框弹出后刷新网页，新页面收不到之前的事件，要能查到还没回答的问题。
func TestPendingQuestionSurvivesReload(t *testing.T) {
	app := &App{}
	AttachWeb(app, nil, func(string, []any) {})
	if question := app.PendingQuestion(); question.ID != "" {
		t.Fatalf("没有问题时返回了 %+v", question)
	}
	ask := func(title string) chan bool {
		answered := make(chan bool, 1)
		go func() {
			ok, err := app.muxAsk(title, []string{"甲", "乙"}, "关闭并导入")
			answered <- ok && err == nil
		}()
		return answered
	}
	wait := func(title string) Question {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if question := app.PendingQuestion(); question.Title == title {
				return question
			}
			if time.Now().After(deadline) {
				t.Fatalf("查不到 %q，现在是 %+v", title, app.PendingQuestion())
			}
		}
	}
	first := ask("先问的")
	question := wait("先问的")
	if len(question.Content) != 2 || question.ConfirmText != "关闭并导入" {
		t.Errorf("内容不全: %+v", question)
	}
	second := ask("后问的")
	time.Sleep(50 * time.Millisecond)
	if err := app.AnswerQuestion(wait("先问的").ID, true); err != nil {
		t.Fatal(err)
	}
	if !<-first {
		t.Error("回答没有送到")
	}
	// 答完一个，接着能查到下一个。
	if err := app.AnswerQuestion(wait("后问的").ID, false); err != nil {
		t.Fatal(err)
	}
	if <-second {
		t.Error("不同意时返回了同意")
	}
	if question := app.PendingQuestion(); question.ID != "" {
		t.Errorf("都答完了还有 %+v", question)
	}
}
