package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"sync"
	"time"
)

const (
	maxRPCBody = 64 << 20
	// expiresHeader 是这次调用最晚在什么时候开始执行，按服务器的时间算（毫秒）。
	expiresHeader = "X-Mux-Expires"
)

// methodSet 是可以从网页调用的函数，与桌面版绑定给前端的一致：目标对象的全部导出方法。
type methodSet map[string]reflect.Value

func newMethodSet(target any) methodSet {
	value := reflect.ValueOf(target)
	methods := methodSet{}
	for index := range value.NumMethod() {
		methods[value.Type().Method(index).Name] = value.Method(index)
	}
	return methods
}

func (m methodSet) names() []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

var errorType = reflect.TypeFor[error]()

// invoke 按 JSON 参数调用函数。返回值规则与 Wails 相同：最后一个返回值是 error 时表示失败，其余取第一个。
func (m methodSet) invoke(name string, args []json.RawMessage) (result any, err error) {
	method, ok := m[name]
	if !ok {
		return nil, fmt.Errorf("没有这个功能: %s", name)
	}
	signature := method.Type()
	if signature.IsVariadic() || signature.NumIn() != len(args) {
		return nil, fmt.Errorf("%s 需要 %d 个参数，收到 %d 个", name, signature.NumIn(), len(args))
	}
	in := make([]reflect.Value, len(args))
	for index, raw := range args {
		value := reflect.New(signature.In(index))
		if err := json.Unmarshal(raw, value.Interface()); err != nil {
			return nil, fmt.Errorf("%s 的第 %d 个参数无效: %w", name, index+1, err)
		}
		in[index] = value.Elem()
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			result, err = nil, fmt.Errorf("%s 执行时出错: %v", name, recovered)
			debug.PrintStack()
		}
	}()
	out := method.Call(in)
	if count := len(out); count > 0 && out[count-1].Type().Implements(errorType) {
		if failure, _ := out[count-1].Interface().(error); failure != nil {
			return nil, failure
		}
		out = out[:count-1]
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out[0].Interface(), nil
}

// Call 是正在执行的一次网页调用。
type Call struct {
	server *Server
	// pageID 是发起调用的页面。断开太久再连上时，页面对象已经换了一个，所以每次都重新找。
	pageID string
	// saves 是本次调用写出的文件，调用成功后提供给网页下载。
	saves []string
}

// calls 记录每个协程正在处理哪次网页调用。
//
// 上游的函数直接弹系统对话框，并不知道自己是从网页调用的。对话框总在处理请求的那个协程里弹出，
// 所以按协程就能找到对应的网页，把对话框换成网页上的操作，而不用逐个修改上游函数。
var calls sync.Map

func (c *Call) ask(dialog Dialog) (DialogResult, error) {
	if p := c.server.pages.get(c.pageID); p != nil {
		return p.ask(dialog)
	}
	return DialogResult{}, errPageGone
}

func (c *Call) notify(message any) {
	if p := c.server.pages.get(c.pageID); p != nil {
		p.send(message)
	}
}

func (c *Call) begin() (end func()) {
	id := goroutineID()
	calls.Store(id, c)
	return func() { calls.Delete(id) }
}

// CurrentCall 返回当前协程正在处理的网页调用；不是从网页调用时返回 nil。
func CurrentCall() *Call {
	if value, ok := calls.Load(goroutineID()); ok {
		return value.(*Call)
	}
	return nil
}

func goroutineID() uint64 {
	var buffer [64]byte
	line := buffer[:runtime.Stack(buffer[:], false)]
	line = bytes.TrimPrefix(line, []byte("goroutine "))
	if end := bytes.IndexByte(line, ' '); end > 0 {
		line = line[:end]
	}
	id, err := strconv.ParseUint(string(line), 10, 64)
	if err != nil {
		panic("无法识别协程编号: " + string(line))
	}
	return id
}

func (s *Server) handleRPC(w http.ResponseWriter, r *http.Request) {
	// 自定义请求头会触发跨站预检，其他网站无法冒用已登录的会话。
	page := s.pages.get(r.Header.Get(pageHeader))
	if page == nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "页面连接已断开，请刷新后重试"})
		return
	}
	if expired(r) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "操作没有及时送到服务器，没有执行，请重试", "expired": true})
		return
	}
	var args []json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRPCBody)).Decode(&args); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式错误: " + err.Error()})
		return
	}
	current := &Call{server: s, pageID: page.id}
	id, early := r.Header.Get(callHeader), time.After(replyWithin)
	if id == "" {
		// 不是我们的网页，不会来取结果，只能等到底。
		id, early = RandomToken(), nil
	}
	j := s.jobs.start(id, current, func() map[string]any {
		defer current.begin()()
		result, err := s.methods.invoke(r.PathValue("method"), args)
		if err != nil {
			current.saves = nil
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"result": result}
	})
	select {
	case <-j.done:
	case <-early:
	case <-r.Context().Done():
	}
	// 请求已经断开时，网页收不到这次回复，结果要留着。
	if s.jobs.take(id, j, r.Context().Err() != nil) {
		s.deliver(w, j)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"pending": true})
}

// expired 判断这次调用是不是在路上耽搁太久。网络断开时，请求会堆在路上，恢复后才送到；
// 那时页面已经报过错，用户也可能不想做了，不能再执行。
func expired(r *http.Request) bool {
	at, err := strconv.ParseInt(r.Header.Get(expiresHeader), 10, 64)
	return err == nil && time.Now().UnixMilli() > at
}

func writeJSON(w http.ResponseWriter, status int, value any) { writeReply(w, status, encode(value)) }

func writeReply(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
