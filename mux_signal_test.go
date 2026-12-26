//go:build !windows

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

const signalHelperEnv = "BROWSERMUX_TEST_SIGNAL_HELPER"

// 被下面的测试当作子进程运行：启动用 0.5 秒，退出要很久。
func TestSignalHelper(t *testing.T) {
	if os.Getenv(signalHelperEnv) == "" {
		t.Skip("只在子进程里运行")
	}
	// Wails 在 OnStartup 之前就接管了信号：第一次弹确认框，之后的都忽略。
	wails := make(chan os.Signal, 2)
	signal.Notify(wails, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-wails
		fmt.Println("confirm")
	}()
	started := make(chan struct{})
	quitOnSignal(started, func() {
		fmt.Println("quit")
		time.Sleep(time.Minute)
	})
	fmt.Println("starting")
	time.Sleep(500 * time.Millisecond)
	fmt.Println("started")
	close(started)
	time.Sleep(time.Minute)
}

func TestSignalsQuitGracefullyThenImmediately(t *testing.T) {
	for _, received := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		for _, when := range []string{"starting", "started"} {
			t.Run(received.String()+"/"+when, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestSignalHelper$", "-test.v")
				cmd.Env = append(os.Environ(), signalHelperEnv+"=1")
				output, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				timeout := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
				defer timeout.Stop()

				var seen []string
				lines := bufio.NewScanner(output)
				waitFor := func(want string) {
					t.Helper()
					for lines.Scan() {
						if line := lines.Text(); line == "starting" || line == "started" || line == "quit" || line == "confirm" {
							seen = append(seen, line)
							if line == want {
								return
							}
						}
					}
					t.Fatalf("没有等到 %s，只有 %v", want, seen)
				}
				waitFor(when)
				_ = cmd.Process.Signal(received)
				waitFor("quit")
				// 还没启动完就退出，会漏掉正在恢复的实例；弹确认框没有人会点。
				if got := strings.Join(seen, " "); got != "starting started quit" {
					t.Errorf("应当等启动完再退出，实际顺序 %s", got)
				}

				second := time.Now()
				_ = cmd.Process.Signal(received)
				err = cmd.Wait()
				if elapsed := time.Since(second); err == nil || elapsed > 2*time.Second {
					t.Errorf("第二次信号应当立即退出: %v，用了 %s", err, elapsed)
				}
			})
		}
	}
}
