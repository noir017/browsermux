package backend

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// 操作进行到一半才知道要不要问用户时，由后端发起提问，等界面回答。

const muxAskTimeout = 10 * time.Minute

// Question 是等用户回答的提问。
type Question struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Content     []string `json:"content"`
	ConfirmText string   `json:"confirmText"`

	asked  time.Time
	answer chan bool
}

// muxAsk 弹窗问用户，返回是否同意。没有界面可以问、等不到回答时返回错误，不能当作同意。
func (a *App) muxAsk(title string, content []string, confirmText string) (bool, error) {
	if a.mux.events == nil && a.ctx == nil {
		return false, fmt.Errorf("需要先确认，但没有打开界面：%s", title)
	}
	question := Question{ID: uuid.NewString(), Title: title, Content: content, ConfirmText: confirmText, asked: time.Now(), answer: make(chan bool, 1)}
	a.mux.questions.Store(question.ID, question)
	// 同时开着几个网页时，一处回答了，别处的弹窗也要关掉。
	defer a.emitRuntimeEvent("mux:confirm:done", question.ID)
	defer a.mux.questions.Delete(question.ID)
	a.emitRuntimeEvent("mux:confirm", map[string]any{"id": question.ID, "title": title, "content": content, "confirmText": confirmText})
	select {
	case confirmed := <-question.answer:
		return confirmed, nil
	case <-time.After(muxAskTimeout):
		return false, fmt.Errorf("等待确认超时：%s", title)
	}
}

// AnswerQuestion 回答 muxAsk 的提问。
func (a *App) AnswerQuestion(id string, confirmed bool) error {
	question, ok := a.mux.questions.LoadAndDelete(id)
	if !ok {
		return fmt.Errorf("这个问题已经回答过或者超时了")
	}
	question.(Question).answer <- confirmed
	return nil
}

// PendingQuestion 返回最早的、还没有回答的提问，没有时 ID 为空。
// 弹窗后刷新网页，新页面收不到之前的事件，靠它重新显示；否则后端要白等到超时。
func (a *App) PendingQuestion() Question {
	var first Question
	a.mux.questions.Range(func(_, value any) bool {
		if question := value.(Question); first.ID == "" || question.asked.Before(first.asked) {
			first = question
		}
		return true
	})
	return first
}
