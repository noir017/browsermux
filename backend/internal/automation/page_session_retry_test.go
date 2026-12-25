package automation

import (
	"context"
	"strings"
	"testing"
	"time"

	"ant-chrome/backend/internal/config"
)

// 会改东西的操作不能执行两遍：指令一旦发出，不管是超时还是连接断开，都只能报错。

// newReadyTestManager 返回运行时已就绪的 Manager，可以直接调 RunPageCommands。
func newReadyTestManager(t *testing.T) *Manager {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Automation.NodeSource = config.AutomationNodeSourceBundled
	m := NewManager(t.TempDir(), cfg, func(string, any) {}, Options{})
	fakeReadyRuntime(t, m, cfg.Automation.RuntimeVersion)
	return m
}

// waitQueued 等会话上正在执行和排队的调用达到 count 个。
func waitQueued(t *testing.T, session *pageSession, count int32) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); session.pending.Load() < count; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("只有 %d 个调用在会话上，应该有 %d 个", session.pending.Load(), count)
		}
	}
}

func pageTestRequest(commands ...PageCommand) PageCommandRequest {
	return PageCommandRequest{
		ProfileID:     "p1",
		Commands:      commands,
		LaunchBaseURL: "http://127.0.0.1:1",
		Timeout:       20 * time.Millisecond,
	}
}

// registerSpareSession 让 first 一断开就换上 spare，相当于马上重建了会话：
// 如果指令被重做，会落到 spare 上。
func registerSpareSession(m *Manager, first, spare *fakeSessionProcess) {
	registerTestSession(m, "p1", first)
	first.onKill = func() { registerTestSession(m, "p1", spare) }
}

func TestRunPageCommandsNeverRepeatsSentCommand(t *testing.T) {
	grace := pageCommandGrace
	pageCommandGrace = 20 * time.Millisecond
	t.Cleanup(func() { pageCommandGrace = grace })

	for name, reply := range map[string]string{
		"超时没有回应":  "",
		"执行中连接断开": `{"type":"closed","reason":"browser disconnected"}`,
	} {
		t.Run(name, func(t *testing.T) {
			m := newReadyTestManager(t)
			first := newFakeProcess(func(int64, string, map[string]any) string { return reply })
			spare := newFakeProcess(func(id int64, _ string, _ map[string]any) string { return okResponse(id, `{}`) })
			registerSpareSession(m, first, spare)

			result, err := m.RunPageCommands(t.Context(), pageTestRequest(PageCommand{Action: "click"}))
			if err != nil {
				t.Fatal(err)
			}
			if result.OK || result.Error == "" {
				t.Errorf("结果 = %+v，应该报错", result)
			}
			if sent := len(first.sentCommands()) + len(spare.sentCommands()); sent != 1 {
				t.Errorf("指令发出了 %d 次，应该只有 1 次", sent)
			}
		})
	}
}

// 会话在两次调用之间断开很常见（实例重启过、空闲回收），这时指令根本没发出去，换个会话照常执行。
func TestRunPageCommandsRetriesUnsentCommand(t *testing.T) {
	m := newReadyTestManager(t)
	dead := newFakeProcess(func(int64, string, map[string]any) string { return "" })
	spare := newFakeProcess(func(id int64, _ string, _ map[string]any) string { return okResponse(id, `{}`) })
	registerTestSession(m, "p1", dead)
	_ = dead.Kill()
	dead.onKill = func() { registerTestSession(m, "p1", spare) }

	result, err := m.RunPageCommands(t.Context(), pageTestRequest(PageCommand{Action: "click"}))
	if err != nil {
		t.Fatal(err)
	}
	if !result.OK || len(spare.sentCommands()) != 1 {
		t.Errorf("结果 = %+v，新会话收到 %d 条指令，应该成功且只有 1 条", result, len(spare.sentCommands()))
	}
}

// 没发出去又重建不了会话时，要让调用方知道操作没有执行，可以放心重试。
func TestRunPageCommandsReportsUnsentCommand(t *testing.T) {
	m := newReadyTestManager(t)
	dead := newFakeProcess(func(int64, string, map[string]any) string { return "" })
	registerTestSession(m, "p1", dead)
	_ = dead.Kill()

	result, err := m.RunPageCommands(t.Context(), pageTestRequest(PageCommand{Action: "click"}))
	if err != nil {
		t.Fatal(err)
	}
	if result.OK || !strings.Contains(result.Error, "操作没有执行") {
		t.Errorf("结果 = %+v，应该说明操作没有执行", result)
	}
}

// 每次调用自己的超时要传到 Node 侧：以前只认会话建立时的值，之后怎么调都没用。
func TestRunPageCommandsSendsTimeoutPerCall(t *testing.T) {
	m := newReadyTestManager(t)
	proc := newFakeProcess(func(id int64, _ string, _ map[string]any) string { return okResponse(id, `{}`) })
	registerTestSession(m, "p1", proc)

	for _, timeout := range []time.Duration{2 * time.Second, 0, 9 * time.Second} {
		req := pageTestRequest(PageCommand{Action: "click", Args: map[string]any{"selector": "#a"}})
		req.Timeout = timeout
		if _, err := m.RunPageCommands(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}

	sent := proc.sentCommands()
	for index, want := range []string{`"timeoutMs":2000`, `"timeoutMs":30000`, `"timeoutMs":9000`} {
		if !strings.Contains(sent[index], want) {
			t.Errorf("第 %d 次发出 %s，应该带 %s", index+1, sent[index], want)
		}
	}
}

// 排队时调用方已经放弃的操作不能再执行：用户按了停止，浏览器还在动。会话没有问题，照常留着。
func TestRunPageCommandsSkipsAbandonedCommand(t *testing.T) {
	m := newReadyTestManager(t)
	started, finish := make(chan struct{}), make(chan struct{})
	proc := newFakeProcess(func(id int64, action string, _ map[string]any) string {
		if action == "slow" {
			close(started)
			<-finish
		}
		return okResponse(id, `{}`)
	})
	session := registerTestSession(m, "p1", proc)

	run := func(ctx context.Context, action string) <-chan PageCommandResult {
		done := make(chan PageCommandResult, 1)
		go func() {
			result, _ := m.RunPageCommands(ctx, pageTestRequest(PageCommand{Action: action}))
			done <- result
		}()
		return done
	}
	slow := run(t.Context(), "slow")
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	abandoned := run(ctx, "click")
	waitQueued(t, session, 2)
	cancel()
	close(finish)

	if result := <-slow; !result.OK {
		t.Errorf("前面的操作失败: %s", result.Error)
	}
	if result := <-abandoned; result.OK || !strings.Contains(result.Error, "操作没有执行") {
		t.Errorf("结果 = %+v，应该说明操作没有执行", result)
	}
	if sent := proc.sentCommands(); len(sent) != 1 {
		t.Errorf("发出了 %v，放弃的操作不该发出", sent)
	}
	if session.isClosed() {
		t.Error("取消排队的操作不该断开会话")
	}
}

// 一个实例上的操作慢，不能让别的实例一起等：第二个人排队时，第三个人在另一个实例上应该马上完成。
func TestSlowSessionDoesNotBlockOtherProfiles(t *testing.T) {
	m := newReadyTestManager(t)
	started, finish := make(chan struct{}), make(chan struct{})
	slow := newFakeProcess(func(id int64, _ string, _ map[string]any) string {
		select {
		case <-started:
		default:
			close(started)
			<-finish
		}
		return okResponse(id, `{}`)
	})
	session := registerTestSession(m, "p1", slow)
	registerTestSession(m, "p2", newFakeProcess(func(id int64, _ string, _ map[string]any) string { return okResponse(id, `{}`) }))

	run := func(profileID string) <-chan bool {
		done := make(chan bool, 1)
		go func() {
			req := pageTestRequest(PageCommand{Action: "click"})
			req.ProfileID = profileID
			req.Timeout = 5 * time.Second
			result, _ := m.RunPageCommands(t.Context(), req)
			done <- result.OK
		}()
		return done
	}
	first := run("p1")
	<-started
	second := run("p1")
	waitQueued(t, session, 2)
	third := run("p2")
	select {
	case ok := <-third:
		if !ok {
			t.Error("另一个实例上的操作失败")
		}
	case <-time.After(time.Second):
		t.Error("另一个实例上的操作在等慢的那个")
	}
	if session.idleFor(0) {
		t.Error("指令还在执行，不该当成空闲回收")
	}
	close(finish)
	if !<-first || !<-second {
		t.Error("同一实例上的操作应该都成功")
	}
}
