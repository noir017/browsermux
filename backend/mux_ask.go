package backend

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// 操作进行到一半才知道要不要问用户时，由后端发起提问，等界面回答。

const muxAskTimeout = 10 * time.Minute

// muxAsk 弹窗问用户，返回是否同意。没有界面可以问、等不到回答时返回错误，不能当作同意。
func (a *App) muxAsk(title string, content []string, confirmText string) (bool, error) {
	if a.mux.events == nil && a.ctx == nil {
		return false, fmt.Errorf("需要先确认，但没有打开界面：%s", title)
	}
	id, answer := uuid.NewString(), make(chan bool, 1)
	a.mux.questions.Store(id, answer)
	// 同时开着几个网页时，一处回答了，别处的弹窗也要关掉。
	defer a.emitRuntimeEvent("mux:confirm:done", id)
	defer a.mux.questions.Delete(id)
	a.emitRuntimeEvent("mux:confirm", map[string]any{"id": id, "title": title, "content": content, "confirmText": confirmText})
	select {
	case confirmed := <-answer:
		return confirmed, nil
	case <-time.After(muxAskTimeout):
		return false, fmt.Errorf("等待确认超时：%s", title)
	}
}

// AnswerQuestion 回答 muxAsk 的提问。
func (a *App) AnswerQuestion(id string, confirmed bool) error {
	answer, ok := a.mux.questions.LoadAndDelete(id)
	if !ok {
		return fmt.Errorf("这个问题已经回答过或者超时了")
	}
	answer.(chan bool) <- confirmed
	return nil
}
