package mcpserver

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// callTracker 在客户端断开连接时取消它的调用。
//
// 客户端发来的取消通知由 SDK 处理。断线在旧版协议里不算取消，因为服务端可以保存结果、
// 等客户端重连后再取；我们没有保存（没有配置 EventStore），断线后结果已经送不到了，
// 还在排队的操作不该再执行。
//
// SDK 传给工具的只有请求头，所以给每个 HTTP 请求编号，写在请求头里带进去。
type callTracker struct {
	next  atomic.Uint64
	calls sync.Map // 编号 -> HTTP 请求的 context.Context
}

const callNumberHeader = "X-Mux-Call"

func (t *callTracker) wrapHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		number := strconv.FormatUint(t.next.Add(1), 10)
		t.calls.Store(number, r.Context())
		defer t.calls.Delete(number)
		r.Header.Set(callNumberHeader, number)
		next.ServeHTTP(w, r)
	})
}

func (t *callTracker) middleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		extra := req.GetExtra()
		if extra == nil || extra.Header.Get(callNumberHeader) == "" {
			return next(ctx, method, req) // 不是经 HTTP 来的
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		// HTTP 请求要等所有结果都送出才结束，找不到说明它已经断开。
		if call, ok := t.calls.Load(extra.Header.Get(callNumberHeader)); ok {
			defer context.AfterFunc(call.(context.Context), cancel)()
		} else {
			cancel()
		}
		return next(ctx, method, req)
	}
}
