package backend

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// fakeSubscription 是本机的假订阅，内容可以随时换。
type fakeSubscription struct {
	*httptest.Server
	body   atomic.Value
	onHit  atomic.Value
	status atomic.Int64
}

func startSubscription(t *testing.T, body string) *fakeSubscription {
	t.Helper()
	sub := &fakeSubscription{}
	sub.body.Store(body)
	sub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hook, ok := sub.onHit.Load().(func()); ok && hook != nil {
			hook()
		}
		if status := sub.status.Load(); status != 0 {
			w.WriteHeader(int(status))
			return
		}
		_, _ = io.WriteString(w, sub.body.Load().(string))
	}))
	t.Cleanup(sub.Close)
	return sub
}
