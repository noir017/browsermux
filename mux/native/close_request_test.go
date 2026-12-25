package native

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"
)

// Windows 上 taskkill 会返回错误但浏览器其实已经关了，也会真的没关掉，两种情况要分开。
func TestCloseChecksProcessWhenRequestFails(t *testing.T) {
	cmd := &exec.Cmd{Process: &os.Process{Pid: 4321}}
	failed := errors.New("exit status 128")
	for name, item := range map[string]struct {
		request   error
		exitAfter int // 第几次查询时进程已经退出，0 表示一直开着
		want      error
	}{
		"报错，但进程已经退出":  {failed, 2, nil},
		"报错，过一会儿才退出":  {failed, 4, nil},
		"报错，浏览器还开着":   {failed, 0, failed},
		"请求成功，正常退出":   {nil, 3, nil},
		"请求成功，一直没退出":  {nil, 0, ErrStillOpen},
		"发请求前刚好退出":    {os.ErrProcessDone, 2, nil},
		"本来就没在运行，不请求": {errors.New("不应调用"), 1, nil},
	} {
		queries := 0
		alive := func(pid int) bool {
			queries++
			return pid == 4321 && (item.exitAfter == 0 || queries < item.exitAfter)
		}
		err := closeWith(cmd, 300*time.Millisecond, alive, func(*exec.Cmd) error { return item.request })
		if !errors.Is(err, item.want) {
			t.Errorf("%s：%v，应为 %v", name, err, item.want)
		}
	}
}

// 带 /T 会连子进程一起请求。子进程没有窗口、关不掉，taskkill 又因为“还有子进程”拒绝主进程，结果什么都没关。
// 带 /F 会强行结束，丢失没保存的内容。
func TestTaskkillOnlyAsksMainProcess(t *testing.T) {
	if got := taskkillArgs(4321); !slices.Equal(got, []string{"/PID", "4321"}) {
		t.Errorf("taskkill 参数 = %q", got)
	}
}
