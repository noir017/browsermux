package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// pageCommandGrace 是在指令自身的超时之外多等的时间。Node 侧执行指令本身也有超时，
// 留出余量，避免 Go 先超时把会话判死。
var pageCommandGrace = 10 * time.Second

// errPageCommandNotSent 表示指令没有发给浏览器，换个会话重来不会重复执行。
// call 返回的其他错误都发生在发出之后：操作可能已经执行，不能重来。
var errPageCommandNotSent = errors.New("操作没有执行")

func pageCommandAbandoned(err error) error {
	return fmt.Errorf("%w：调用方已经放弃（%w）", errPageCommandNotSent, err)
}

// 单个会话的 NDJSON 一问一答。
//
// 读写都在 mu 保护下完成：管道上同时发两条指令的话，两个响应无法可靠地
// 归属回各自的调用方。id 关联只用来跳过 ready/closed 这类无 id 的事件行，
// 不用来支持并发。

// call 发送一条指令并等待其响应。
//
// 返回 error 表示会话本身出了问题（管道断了、超时、进程死了），调用方应丢弃会话，
// 只有 errPageCommandNotSent 可以换个会话重来；
// ctx 只在发出之前有用：已经发出的收不回来，要等到它的响应，下一条才能对得上。
// 指令自身执行失败通过 PageStepResult.OK=false 表达，不算 error。
func (s *pageSession) call(ctx context.Context, command PageCommand, timeout time.Duration) (PageStepResult, error) {
	action := strings.TrimSpace(command.Action)
	if action == "" {
		return PageStepResult{}, fmt.Errorf("page action is required")
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	s.pending.Add(1)
	defer s.pending.Add(-1)
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isClosed() {
		return PageStepResult{}, fmt.Errorf("%w：页面会话已关闭", errPageCommandNotSent)
	}
	// 排队等锁的这段时间里，调用方可能已经放弃了。
	if err := ctx.Err(); err != nil {
		return PageStepResult{}, pageCommandAbandoned(err)
	}

	s.nextID++
	id := s.nextID

	line, err := marshalCommand(id, PageCommand{Action: action, Args: command.Args, Client: command.Client}, timeout)
	if err != nil {
		return PageStepResult{}, fmt.Errorf("序列化页面指令失败: %w", err)
	}
	if written, err := s.proc.Write(line); err != nil {
		s.markClosed()
		if written > 0 {
			return PageStepResult{}, fmt.Errorf("页面会话已断开: %w", err)
		}
		return PageStepResult{}, fmt.Errorf("%w：页面会话已断开: %v", errPageCommandNotSent, err)
	}

	envelope, err := s.readEnvelope(id, timeout+pageCommandGrace)
	if err != nil {
		s.markClosed()
		return PageStepResult{}, err
	}

	s.touch()
	return PageStepResult{
		Action:   action,
		OK:       envelope.OK,
		Result:   envelope.Result,
		Error:    envelope.Error,
		position: envelope.pagePosition,
	}, nil
}

// awaitReady 等待 Node 侧完成 launch + CDP 握手后发出的 ready 行。
func (s *pageSession) awaitReady(timeout time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	envelope, err := s.readEnvelope(0, timeout)
	if err != nil {
		return err
	}
	if envelope.Type != "ready" {
		return fmt.Errorf("页面会话启动异常：%s", describeEnvelope(envelope))
	}

	s.session = envelope.Session
	s.touch()
	return nil
}

// readEnvelope 读取下一行响应。
//
// wantID > 0 时跳过所有不匹配的行（ready 事件、上一条指令的迟到响应），
// wantID == 0 时返回读到的第一行。closed 事件一律终止等待。
func (s *pageSession) readEnvelope(wantID int64, timeout time.Duration) (sessionEnvelope, error) {
	type readResult struct {
		envelope sessionEnvelope
		err      error
	}

	done := make(chan readResult, 1)
	go func() {
		for {
			line, err := s.readLine()
			if err != nil {
				done <- readResult{err: err}
				return
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}

			var envelope sessionEnvelope
			if err := json.Unmarshal([]byte(trimmed), &envelope); err != nil {
				done <- readResult{err: fmt.Errorf("解析页面会话响应失败: %w", err)}
				return
			}
			if envelope.Type == "closed" {
				done <- readResult{err: fmt.Errorf("页面会话已结束：%s", strings.TrimSpace(envelope.Reason))}
				return
			}
			if wantID > 0 && envelope.ID != wantID {
				continue
			}
			done <- readResult{envelope: envelope}
			return
		}
	}()

	select {
	case result := <-done:
		return result.envelope, result.err
	case <-time.After(timeout):
		// 读协程会随管道关闭而退出，close() 由调用方负责。
		return sessionEnvelope{}, fmt.Errorf("页面会话响应超时（上限 %s）", formatTaskTimeout(timeout))
	}
}

// readLine 读一行，并对超长行报错而不是无限累积。
func (s *pageSession) readLine() (string, error) {
	var builder strings.Builder
	for {
		chunk, isPrefix, err := s.reader.ReadLine()
		if err != nil {
			return "", fmt.Errorf("页面会话已断开: %w", err)
		}
		builder.Write(chunk)
		if builder.Len() > pageSessionMaxLine {
			return "", fmt.Errorf("页面会话响应超出 %d 字节上限", pageSessionMaxLine)
		}
		if !isPrefix {
			return builder.String(), nil
		}
	}
}

func describeEnvelope(envelope sessionEnvelope) string {
	if message := strings.TrimSpace(envelope.Error); message != "" {
		return message
	}
	if reason := strings.TrimSpace(envelope.Reason); reason != "" {
		return reason
	}
	if envelope.Type != "" {
		return "unexpected message type " + envelope.Type
	}
	return "unknown response"
}

func (s *pageSession) markClosed() {
	if s.closed.Swap(true) {
		return
	}
	if s.proc != nil {
		_ = s.proc.Kill()
	}
}

// close 等正在执行的指令结束再关。不要握着会话表的锁调用它。
func (s *pageSession) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markClosed()
}

func (s *pageSession) isClosed() bool {
	return s.closed.Load()
}

func (s *pageSession) touch() {
	s.lastUsed.Store(time.Now().UnixNano())
}

// idleFor 判断会话是不是空闲超过了 timeout。正在执行的指令可能比 timeout 还久，不算空闲。
func (s *pageSession) idleFor(timeout time.Duration) bool {
	return s.pending.Load() == 0 && time.Since(time.Unix(0, s.lastUsed.Load())) > timeout
}
