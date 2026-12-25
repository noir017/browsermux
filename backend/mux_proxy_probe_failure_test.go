package backend

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/proxy"
	"ant-chrome/mux/proxytest"
)

// probeFailureEnv：虚拟分组里有 a、b 两个节点（真实 xray 加本机假节点），实例 live 正在用 a。
type probeFailureEnv struct {
	*App
	t      *testing.T
	origin *proxytest.Origin
	a, b   *proxytest.Upstream
	group  browser.ProxyVirtualGroup

	mu     sync.Mutex
	events map[string][]map[string]interface{}
}

func newProbeFailureEnv(t *testing.T) *probeFailureEnv {
	t.Helper()
	xray := proxytest.Kernel(t, "xray")
	env := &probeFailureEnv{App: newVirtualGroupHealthTestApp(t), t: t, origin: proxytest.NewOrigin(t), a: proxytest.NewUpstream(t), b: proxytest.NewUpstream(t), events: map[string][]map[string]interface{}{}}
	app := env.App
	app.setRuntimeContext(context.Background())
	app.config.Browser.XrayBinaryPath = xray
	app.xrayMgr = proxy.NewXrayManager(app.config, t.TempDir())
	t.Cleanup(app.xrayMgr.StopAll)
	env.setSpeedURL(env.origin.URL)
	AttachWeb(app, nil, func(name string, data []any) {
		if payload, ok := firstEventPayload(data); ok {
			env.mu.Lock()
			env.events[name] = append(env.events[name], payload)
			env.mu.Unlock()
		}
	})
	if err := app.browserMgr.ProxyDAO.ReplaceAll([]BrowserProxy{
		{ProxyId: "a", ProxyName: "节点甲", ProxyConfig: env.a.URL()}, {ProxyId: "b", ProxyName: "节点乙", ProxyConfig: env.b.URL()},
	}); err != nil {
		t.Fatal(err)
	}
	env.group = browser.ProxyVirtualGroup{GroupId: "vg", GroupName: "香港组", Strategy: browser.ProxyVirtualGroupStrategyRoundRobin, MemberProxyIds: []string{"a", "b"}}
	if err := app.browserMgr.ProxyVirtualGroupDAO.Upsert(env.group); err != nil {
		t.Fatal(err)
	}
	app.invalidateVirtualGroupSnapshot()
	app.browserMgr.Profiles["live"] = &BrowserProfile{ProfileId: "live", ProfileName: "正在用的实例", ProxyMode: browser.ProxyModeFixed, ProxyId: "vg", Running: true}
	app.bindProfileProxyBridge("live", newProfileProxyBridgeRef("xray", "key-a", "a", config.BrowserConnectorXray))
	return env
}

func firstEventPayload(data []any) (map[string]interface{}, bool) {
	if len(data) == 0 {
		return nil, false
	}
	payload, ok := data[0].(map[string]interface{})
	return payload, ok
}

func (env *probeFailureEnv) setSpeedURL(url string) {
	env.config.ProxyCheck.SpeedTargetID = "local"
	env.config.ProxyCheck.Targets = append(env.config.ProxyCheck.Targets[:0:0], config.ProxyCheckTarget{ID: "local", Name: "本机", Type: "speed", URL: url, TimeoutMs: 3000})
}

func (env *probeFailureEnv) event(name string) []map[string]interface{} {
	env.mu.Lock()
	defer env.mu.Unlock()
	return env.events[name]
}

const switchSuggested = "proxy:virtual-group:switch-suggested"

// suggestions 等后台任务跑完，返回收到的提醒。
func (env *probeFailureEnv) suggestions() []map[string]interface{} {
	time.Sleep(300 * time.Millisecond)
	return env.event(switchSuggested)
}

func (env *probeFailureEnv) state(proxyID string) browser.MemberHealthState {
	env.t.Helper()
	states, err := env.browserMgr.ProxyVirtualGroupMemberStateDAO.ListByGroup("vg")
	if err != nil {
		env.t.Fatal(err)
	}
	return previousMemberState(states, "vg", proxyID).State
}

func (env *probeFailureEnv) round() {
	for _, id := range []string{"a", "b"} {
		env.testSharedProxySpeed(id, true)
	}
}

// forgetProxySuccess 相当于距离上次测通已经过了很久。
func (env *probeFailureEnv) forgetProxySuccess() {
	env.mux.network.mu.Lock()
	env.mux.network.lastSuccess = time.Time{}
	env.mux.network.mu.Unlock()
	env.mux.network.directMu.Lock()
	env.mux.network.directAt = time.Time{}
	env.mux.network.directMu.Unlock()
}

// 等异步任务跑完，确认没有去重启实例。
func (env *probeFailureEnv) assertNotRestarted() {
	env.t.Helper()
	time.Sleep(300 * time.Millisecond)
	env.proxyFailoverMu.Lock()
	attempts := env.proxyFailoverCount["live"]
	env.proxyFailoverMu.Unlock()
	if attempts != 0 || !env.isProfileRunning("live") {
		env.t.Fatalf("测速失败不应当重启正在用的浏览器: 尝试 %d 次，运行中=%v", attempts, env.isProfileRunning("live"))
	}
}

// 本机断网：全组测速失败，但直连也不通，不能算节点坏。
func TestMuxOfflineMachineDoesNotDegradeNodes(t *testing.T) {
	env := newProbeFailureEnv(t)
	env.round()
	env.origin.Close() // 网站和节点一起断开，等于本机没网
	env.a.Close()
	env.b.Close()
	env.forgetProxySuccess()
	for i := 0; i < 2; i++ {
		env.round()
	}
	result := env.BrowserProxyTestSpeed("a")
	if result.Ok || !strings.Contains(result.Error, "本机没有网络") {
		t.Errorf("手动测速应当说明可能是本机没网: %+v", result)
	}
	for _, id := range []string{"a", "b"} {
		if state := env.state(id); state != browser.MemberStateHealthy {
			t.Errorf("断网时节点 %s 被标记成 %s", id, state)
		}
		if row, _ := findRowByID(env.getLatestProxies(), id); !row.LastTestOk {
			t.Errorf("断网时节点 %s 上次成功的测速结果被抹掉了", id)
		}
	}
	if candidates := env.pickVirtualGroupStartProxies(env.group, env.getLatestProxies(), "new"); len(candidates.ordered) != 2 {
		t.Errorf("断网恢复后新实例应当还能选到节点: %+v", candidates.ordered)
	}
	if got := env.suggestions(); len(got) != 0 {
		t.Errorf("断网时不应当提醒切换: %v", got)
	}
	env.assertNotRestarted()
}

// 单个节点坏：照样能识别，提醒用户并给出可以换的节点，不自动重启。
func TestMuxBadNodeOnlyRemindsUser(t *testing.T) {
	env := newProbeFailureEnv(t)
	env.a.Close()
	env.round()
	if len(env.suggestions()) != 0 {
		t.Error("只失败一次不应当提醒")
	}
	env.round()
	if state := env.state("a"); state != browser.MemberStateDegraded {
		t.Fatalf("节点甲应当降级，实际 %s", state)
	}
	if state := env.state("b"); state != browser.MemberStateHealthy {
		t.Fatalf("节点乙应当正常，实际 %s", state)
	}
	suggested := env.suggestions()
	if len(suggested) != 1 {
		t.Fatalf("应当提醒一次，实际 %v", suggested)
	}
	for key, want := range map[string]string{"profileId": "live", "profileName": "正在用的实例", "proxyId": "a", "proxyName": "节点甲", "nextProxyId": "b", "nextProxyName": "节点乙", "groupName": "香港组"} {
		if suggested[0][key] != want {
			t.Errorf("提醒里的 %s 是 %v，应当是 %s", key, suggested[0][key], want)
		}
	}
	env.assertNotRestarted()
}

// 手动测速失败一次：只标记和提醒。
func TestMuxManualProbeFailureOnlyRemindsUser(t *testing.T) {
	env := newProbeFailureEnv(t)
	env.a.Close()
	env.BrowserProxyTestSpeed("a")
	if state := env.state("a"); state != browser.MemberStateDegraded {
		t.Fatalf("手动测速失败应当标记，实际 %s", state)
	}
	if got := env.suggestions(); len(got) != 1 {
		t.Fatalf("应当提醒一次，实际 %v", got)
	}
	env.assertNotRestarted()
}

// 测速地址本来就不能直连：先测到的坏节点暂时分不清，等别的节点测通后要补记，不能当成断网漏掉。
func TestMuxBadNodeIsFoundWhenTargetNeedsProxy(t *testing.T) {
	env := newProbeFailureEnv(t)
	env.setSpeedURL("http://blocked.invalid/")
	env.b.Redirect = strings.TrimPrefix(env.origin.URL, "http://")
	env.a.Close()
	for i := 0; i < 2; i++ {
		env.forgetProxySuccess()
		env.round()
	}
	if state := env.state("a"); state != browser.MemberStateDegraded {
		t.Fatalf("节点甲应当降级，实际 %s", state)
	}
	if row, _ := findRowByID(env.getLatestProxies(), "a"); row.LastTestOk || row.LastTestedAt == "" {
		t.Errorf("补记以后测速结果应当是失败: %+v", row)
	}
	env.assertNotRestarted()
}

// 连接器自己崩溃仍然自动切；用户点了按钮，不受冷却限制，停着的实例不会被打开。
func TestMuxCrashStillSwitchesAndButtonIgnoresCooldown(t *testing.T) {
	env := newProbeFailureEnv(t)
	env.round()
	_ = env.handleVirtualGroupProxyFailure("live", "a", "bridge_died", nil, config.BrowserConnectorXray)
	env.proxyFailoverMu.Lock()
	attempts := env.proxyFailoverCount["live"]
	env.proxyFailoverMu.Unlock()
	if attempts != 1 {
		t.Fatalf("连接器崩溃应当自动切换，尝试了 %d 次", attempts)
	}
	// 测试里没有浏览器内核，重启会失败；这里只看有没有真的去切，结果有没有告诉用户。
	env.browserMgr.Profiles["live"].Running = true
	if err := env.BrowserProxySwitchAndRestart("live", "a"); err == nil || strings.Contains(err.Error(), "冷却") {
		t.Fatalf("应当去重启并返回重启失败的原因: %v", err)
	}
	env.browserMgr.Profiles["live"].Running = false
	if err := env.BrowserProxySwitchAndRestart("live", "a"); err == nil || !strings.Contains(err.Error(), "没有在运行") {
		t.Fatalf("停着的实例不应当被打开: %v", err)
	}
}

// 启动实例的整个过程都占着实例锁，这时节点被降级，提醒不能去等这把锁，否则会卡死。
func TestMuxSuggestionDoesNotBlockWhileStarting(t *testing.T) {
	env := newProbeFailureEnv(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.browserMgr.Mutex.Lock()
		defer env.browserMgr.Mutex.Unlock()
		for i := 0; i < 2; i++ {
			env.recordVirtualGroupMemberProbe("a", browser.MemberProbeOutcome{Error: "启动期桥接失败", At: time.Now()})
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("卡住了")
	}
	if got := env.suggestions(); len(got) != 1 {
		t.Fatalf("应当提醒一次，实际 %v", got)
	}
}
