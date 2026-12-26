package webui

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// 网页和服务器之间常有反向代理，太久没有响应的请求会被断开，nginx 默认是 60 秒。
// 所以调用执行得久时先回复“还在执行”，完成后从 WebSocket 通知网页来取结果。
// 断线期间完成的，网页重连后会来问。

const (
	// callHeader 是网页给每次调用编的号，用来取结果，也避免浏览器重发同一个请求时执行两遍。
	callHeader = "X-Mux-Call"
	// replyWithin 要比常见的代理超时短得多；也不能太短，否则普通操作都要多跑一趟。
	replyWithin    = 1500 * time.Millisecond
	resultLifetime = time.Hour
)

// job 是一次调用。完成之前 reply 不能读。
type job struct {
	call  *Call
	done  chan struct{}
	reply []byte
	offer sync.Once

	// 下面由 jobTable.mu 保护。
	finished time.Time
	// detached 表示网页没有等到结果，完成后要通知它，结果也要留着。
	detached bool
}

type jobTable struct {
	mu    sync.Mutex
	items map[string]*job
}

// start 在新的协程里执行 run。同一个编号已经在执行时，不再执行第二遍。
func (t *jobTable) start(id string, call *Call, run func() map[string]any) *job {
	t.mu.Lock()
	defer t.mu.Unlock()
	for key, item := range t.items {
		if !item.finished.IsZero() && time.Since(item.finished) > resultLifetime {
			delete(t.items, key)
		}
	}
	if existing := t.items[id]; existing != nil {
		return existing
	}
	j := &job{call: call, done: make(chan struct{})}
	t.items[id] = j
	go func() {
		j.reply = encode(run())
		t.mu.Lock()
		j.finished = time.Now()
		notify := j.detached
		t.mu.Unlock()
		close(j.done)
		if notify {
			call.notify(map[string]any{"type": "done", "id": id})
		}
	}()
	return j
}

// take 取走已经完成的调用；还没完成或 keep 时留着，等网页来取。
func (t *jobTable) take(id string, j *job, keep bool) (finished bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	finished = !j.finished.IsZero()
	if finished && !keep {
		delete(t.items, id)
	} else {
		j.detached = true
	}
	return finished && !keep
}

// find 返回已经完成的调用，以及它的状态：done、running 或 lost。
func (t *jobTable) find(id string) (*job, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch j := t.items[id]; {
	case j == nil:
		return nil, "lost"
	case j.finished.IsZero():
		j.detached = true
		return nil, "running"
	default:
		return j, "done"
	}
}

// deliver 把结果交给网页，写出的文件也在这时让它下载。
func (s *Server) deliver(w http.ResponseWriter, j *job) {
	j.offer.Do(func() { s.offerDownloads(j.call) })
	writeReply(w, http.StatusOK, j.reply)
}

func (s *Server) handleResult(w http.ResponseWriter, r *http.Request) {
	j, _ := s.jobs.find(r.PathValue("id"))
	if j == nil || j.call.pageID != r.Header.Get(pageHeader) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "没有这次操作的结果"})
		return
	}
	// 不马上删：网页可能没有收完，还要再取。
	s.deliver(w, j)
}

func encode(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		return []byte(`{"error":"返回结果无法转换成 JSON"}`)
	}
	return data
}
