package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/automation"
	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/launchcode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 省略 selector 时该用哪个实例：每个 MCP 会话接着用自己的，别的客户端切换不影响它；
// 只有一个客户端时和以前一样，跟着统一入口走。

// targetProvider 模拟统一入口：操作哪个实例，哪个就成为活动实例。原生实例 native 除外。
type targetProvider struct {
	*fakeProvider
	active  string
	stopped map[string]bool
	target  string // 最近一次页面操作落在哪个实例上
}

func (p *targetProvider) activate(profileID string) {
	if !p.ExplicitTargetOnly(profileID) {
		p.active = profileID
	}
}

func (p *targetProvider) ExplicitTargetOnly(profileID string) bool { return profileID == "native" }

func (p *targetProvider) StatusProfile(profileID string) (*browser.Profile, error) {
	return &browser.Profile{ProfileId: profileID, Running: !p.stopped[profileID]}, nil
}

func (p *targetProvider) ActiveRuntimeSession() (*launchcode.RuntimeSession, error) {
	if p.active == "" {
		return nil, nil
	}
	return &launchcode.RuntimeSession{Profile: &browser.Profile{ProfileId: p.active}}, nil
}

func (p *targetProvider) OpenRuntimeSession(selector launchcode.LaunchSelector, _ launchcode.LaunchRequestParams, _ time.Duration) (*launchcode.RuntimeSession, error) {
	p.activate(selector.ProfileID)
	return &launchcode.RuntimeSession{Profile: &browser.Profile{ProfileId: selector.ProfileID}, Ready: true}, nil
}

func (p *targetProvider) FindProfile(selector launchcode.LaunchSelector) (*browser.Profile, error) {
	return &browser.Profile{ProfileId: selector.ProfileID}, nil
}

func (p *targetProvider) StopProfile(profileID string) (*browser.Profile, error) {
	p.stopped[profileID] = true
	if p.active == profileID {
		p.active = ""
	}
	return &browser.Profile{ProfileId: profileID}, nil
}

func (p *targetProvider) RunScript(automation.ScriptRunRequest) (*automation.ScriptRunRecord, error) {
	p.activate("script-target")
	return &automation.ScriptRunRecord{Status: "success"}, nil
}

func (p *targetProvider) RunPageSteps(_ context.Context, req launchcode.PageRequest) (*launchcode.PageResult, error) {
	switch {
	case !req.Selector.IsEmpty():
		p.target = req.Selector.ProfileID
		p.activate(p.target)
	case req.CurrentProfileID != "":
		p.target = req.CurrentProfileID
	default:
		p.target = p.active
	}
	return &launchcode.PageResult{ProfileID: p.target, OK: true, Steps: []launchcode.PageStepOutcome{{OK: true}}}, nil
}

type targetClients struct {
	*targetProvider
	t    *testing.T
	a, b *mcp.ClientSession
}

func newTargetClients(t *testing.T, opts Options) targetClients {
	provider := &targetProvider{fakeProvider: &fakeProvider{}, stopped: map[string]bool{}}
	endpoint := newHTTPTestServer(t, provider, opts)
	return targetClients{provider, t, connectOverHTTP(t, endpoint), connectOverHTTP(t, endpoint)}
}

// page 做一次页面操作，返回落在哪个实例上；profileID 为空表示省略 selector。
func (c targetClients) page(session *mcp.ClientSession, profileID string) string {
	c.t.Helper()
	args := map[string]any{}
	if profileID != "" {
		args["selector"] = map[string]any{"profileId": profileID}
	}
	if result := callTool(c.t, session, "ant_page_snapshot", args); result.IsError {
		return "出错: " + contentText(result)
	}
	return c.target
}

func (c targetClients) run(session *mcp.ClientSession, tool, profileID string) *mcp.CallToolResult {
	c.t.Helper()
	args := map[string]any{"selector": map[string]any{"profileId": profileID}}
	if tool == "ant_script_run" {
		args = map[string]any{"scriptId": "s1"}
	}
	result := callTool(c.t, session, tool, args)
	if result.IsError {
		c.t.Fatalf("%s: %s", tool, contentText(result))
	}
	return result
}

func (c targetClients) expect(got, want string) {
	c.t.Helper()
	if got != want {
		c.t.Errorf("落在 %s，应该是 %s", got, want)
	}
}

func TestOmittedSelectorStaysOnOwnInstance(t *testing.T) {
	c := newTargetClients(t, Options{})
	c.run(c.a, "ant_runtime_session", "alpha")
	c.expect(c.page(c.b, "beta"), "beta")
	c.expect(c.page(c.a, ""), "alpha")
	c.expect(c.page(c.b, ""), "beta")

	// 查询活动实例时也要说清楚：统一入口上是一个，页面工具用的是另一个。
	var out activeSessionOutput
	decodeStructured(t, callTool(t, c.a, "ant_runtime_active", map[string]any{}), &out)
	if out.Runtime.ProfileID != "beta" || out.PageProfileID != "alpha" {
		t.Errorf("活动实例 = %q，页面工具用的 = %q", out.Runtime.ProfileID, out.PageProfileID)
	}
}

// 从没写过 selector 的客户端也一样，不能被别的客户端带走。
func TestImplicitTargetIsNotTakenOver(t *testing.T) {
	c := newTargetClients(t, Options{})
	c.active = "alpha"
	c.expect(c.page(c.a, ""), "alpha")
	c.expect(c.page(c.b, "beta"), "beta")
	c.expect(c.page(c.a, ""), "alpha")
}

func TestSingleClientFollowsActiveInstance(t *testing.T) {
	c := newTargetClients(t, Options{})
	c.active = "alpha"
	c.expect(c.page(c.a, ""), "alpha")
	c.active = "beta" // 用户在界面上打开了另一个实例
	c.expect(c.page(c.a, ""), "beta")

	c.expect(c.page(c.a, "alpha"), "alpha")
	c.run(c.a, "ant_script_run", "")
	c.expect(c.page(c.a, ""), "script-target")

	c.expect(c.page(c.a, "alpha"), "alpha")
	c.run(c.a, "ant_instance_stop", "alpha")
	c.active = "beta"
	c.expect(c.page(c.a, ""), "beta")
}

func TestStoppedInstanceDoesNotFallToOthers(t *testing.T) {
	c := newTargetClients(t, Options{})
	c.expect(c.page(c.a, "alpha"), "alpha")
	c.expect(c.page(c.b, "beta"), "beta")
	c.stopped["alpha"] = true // 不是 A 自己停的
	if got := c.page(c.a, ""); !strings.Contains(got, "alpha 已经停止") {
		t.Errorf("得到 %q，应该报错，不能落到 B 正在用的实例上", got)
	}
}

// 原生模式的实例只有写明才能操作，不能因为用过一次就变成默认目标。
func TestExplicitOnlyInstanceIsNotRemembered(t *testing.T) {
	c := newTargetClients(t, Options{})
	c.expect(c.page(c.a, "alpha"), "alpha")
	c.expect(c.page(c.a, "native"), "native")
	c.expect(c.page(c.a, ""), "alpha")
}

func TestStatelessModeUsesActiveInstance(t *testing.T) {
	c := newTargetClients(t, Options{Stateless: true})
	c.expect(c.page(c.a, "alpha"), "alpha")
	c.expect(c.page(c.b, "beta"), "beta")
	c.expect(c.page(c.a, ""), "beta")
}
