package mcpserver

import (
	"fmt"
	"sync"

	"ant-chrome/backend/internal/launchcode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sessionTargets 记住每个 MCP 会话正在用哪个实例，省略 selector 时接着用它。
//
// 统一 CDP 入口上的“活动实例”全局只有一个，谁激活别的实例都会改变它。只看它的话，
// 两个客户端同时工作时，一个会突然操作到另一个的实例上。
//
// 没有会话标识（无状态模式）就分不清是谁，不记，仍然用统一入口上的实例。
type sessionTargets struct {
	p   Provider
	srv *mcp.Server

	mu    sync.Mutex
	items map[string]sessionTarget // 键是 MCP 会话标识
}

type sessionTarget struct {
	profileID string
	// explicit 表示实例是调用方写明的。没写明、只是跟着统一入口走的，
	// 用户在界面上换了实例时要继续跟着走。
	explicit bool
}

func newSessionTargets(srv *mcp.Server, p Provider) *sessionTargets {
	return &sessionTargets{p: p, srv: srv, items: make(map[string]sessionTarget)}
}

// target 把工具的 selector 参数翻译成操作目标。
func (t *sessionTargets) target(req *mcp.CallToolRequest, selector *Selector) (launchcode.PageTarget, error) {
	target := launchcode.PageTarget{Client: req.Session.ID()}
	if selector != nil {
		target.Selector = selector.toLaunchSelector()
	}
	if !target.Selector.IsEmpty() {
		return target, nil
	}
	var err error
	target.CurrentProfileID, err = t.current(target.Client)
	return target, err
}

// current 返回会话省略 selector 时该用的实例，空串表示用统一入口上的实例。
func (t *sessionTargets) current(session string) (string, error) {
	t.mu.Lock()
	last, ok := t.items[session]
	t.mu.Unlock()
	if !ok {
		return "", nil
	}

	active := ""
	if runtime, err := t.p.ActiveRuntimeSession(); err == nil && runtime != nil && runtime.Profile != nil {
		active = runtime.Profile.ProfileId
	}
	// 活动实例换了：是别的客户端换的就不跟，否则是用户自己换的。
	switched := active != "" && active != last.profileID
	taken := switched && t.usedByOthers(session, active)
	if switched && !taken && !last.explicit {
		return "", nil
	}
	if profile, err := t.p.StatusProfile(last.profileID); err == nil && profile != nil && profile.Running {
		return last.profileID, nil
	}
	if taken {
		return "", newInputError(fmt.Sprintf(
			"这个会话之前用的实例 %s 已经停止，当前活动实例是别的客户端在用的，请用 selector 指定目标实例", last.profileID))
	}
	return "", nil
}

// use 记下会话刚用过的实例。explicit 表示实例是调用方写明的。
func (t *sessionTargets) use(req *mcp.CallToolRequest, profileID string, explicit bool) {
	session := req.Session.ID()
	// 有些实例只有写明才能操作（原生模式），不能变成省略时的默认。
	if session == "" || profileID == "" || t.p.ExplicitTargetOnly(profileID) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	last, known := t.items[session]
	if !known {
		t.dropEndedLocked()
	}
	if last.profileID == profileID {
		explicit = explicit || last.explicit
	}
	t.items[session] = sessionTarget{profileID: profileID, explicit: explicit}
}

// followActive 用在执行脚本之后：脚本可能激活了别的实例，接下来跟着它走。
func (t *sessionTargets) followActive(req *mcp.CallToolRequest) {
	session := req.Session.ID()
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, ok := t.items[session]; ok {
		last.explicit = false
		t.items[session] = last
	}
}

// forget 用在会话自己停止实例之后。
func (t *sessionTargets) forget(req *mcp.CallToolRequest, profileID string) {
	session := req.Session.ID()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.items[session].profileID == profileID {
		delete(t.items, session)
	}
}

func (t *sessionTargets) usedByOthers(session, profileID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dropEndedLocked()
	for other, target := range t.items {
		if other != session && target.profileID == profileID {
			return true
		}
	}
	return false
}

// connected 判断一个 MCP 会话是不是还在。
func (t *sessionTargets) connected(id string) bool {
	for session := range t.srv.Sessions() {
		if session.ID() == id {
			return true
		}
	}
	return false
}

// dropEndedLocked 清掉已经结束的会话。SDK 没有会话结束的通知，只能对照现有会话。
func (t *sessionTargets) dropEndedLocked() {
	live := make(map[string]struct{})
	for session := range t.srv.Sessions() {
		live[session.ID()] = struct{}{}
	}
	for session := range t.items {
		if _, ok := live[session]; !ok {
			delete(t.items, session)
		}
	}
}
