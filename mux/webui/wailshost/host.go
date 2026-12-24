// Package wailshost 让调用 Wails 运行时的后端代码在网页和纯服务端环境里也能工作。
//
// 上游用 wailsruntime.OpenFileDialog(ctx, ...) 这类函数弹系统对话框，它们实际上是从 ctx 里取出
// 桌面窗口对象再调用。这里把 ctx 里的对象换成一层代理：调用来自网页时在网页上显示，否则照常交给桌面窗口。
// 上游以后新增的对话框也会自动经过这里。
package wailshost

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ant-chrome/mux/webui"
)

const contextKey = "frontend" // Wails 自己使用的键

// desktop 与 Wails 内部的 Frontend 接口一致。升级 Wails 后如果接口变了，本包的测试会失败。
type desktop interface {
	Run(ctx context.Context) error
	RunMainLoop()
	ExecJS(js string)
	Hide()
	Show()
	Quit()

	OpenFileDialog(options runtime.OpenDialogOptions) (string, error)
	OpenMultipleFilesDialog(options runtime.OpenDialogOptions) ([]string, error)
	OpenDirectoryDialog(options runtime.OpenDialogOptions) (string, error)
	SaveFileDialog(options runtime.SaveDialogOptions) (string, error)
	MessageDialog(options runtime.MessageDialogOptions) (string, error)

	WindowSetTitle(title string)
	WindowShow()
	WindowHide()
	WindowCenter()
	WindowToggleMaximise()
	WindowMaximise()
	WindowUnmaximise()
	WindowMinimise()
	WindowUnminimise()
	WindowSetAlwaysOnTop(onTop bool)
	WindowSetPosition(x, y int)
	WindowGetPosition() (int, int)
	WindowSetSize(width, height int)
	WindowGetSize() (int, int)
	WindowSetMinSize(width, height int)
	WindowSetMaxSize(width, height int)
	WindowFullscreen()
	WindowUnfullscreen()
	WindowSetBackgroundColour(colour *options.RGBA)
	WindowReload()
	WindowReloadApp()
	WindowSetSystemDefaultTheme()
	WindowSetLightTheme()
	WindowSetDarkTheme()
	WindowIsMaximised() bool
	WindowIsMinimised() bool
	WindowIsNormal() bool
	WindowIsFullscreen() bool
	WindowClose()
	WindowPrint()

	ScreenGetAll() ([]runtime.Screen, error)

	MenuSetApplicationMenu(menu *menu.Menu)
	MenuUpdateApplicationMenu()

	Notify(name string, data ...any)

	BrowserOpenURL(url string)

	ClipboardGetText() (string, error)
	ClipboardSetText(text string) error

	InitializeNotifications() error
	CleanupNotifications()
	IsNotificationAvailable() bool
	RequestNotificationAuthorization() (bool, error)
	CheckNotificationAuthorization() (bool, error)
	OnNotificationResponse(callback func(result runtime.NotificationResult))
	SendNotification(options runtime.NotificationOptions) error
	SendNotificationWithActions(options runtime.NotificationOptions) error
	RegisterNotificationCategory(category runtime.NotificationCategory) error
	RemoveNotificationCategory(categoryID string) error
	RemoveAllPendingNotifications() error
	RemovePendingNotification(identifier string) error
	RemoveAllDeliveredNotifications() error
	RemoveDeliveredNotification(identifier string) error
	RemoveNotification(identifier string) error
}

// Caller 返回当前正在处理的网页调用，不是网页调用时返回 nil。
type Caller func() *webui.Call

type proxy struct {
	desktop
	caller Caller
	quit   func()
}

// Wrap 返回带代理的 ctx。原来的 ctx 没有桌面窗口时按纯服务端处理，quit 在程序要求退出时调用。
func Wrap(ctx context.Context, caller Caller, quit func()) context.Context {
	var window desktop = noDesktop{}
	if value := ctx.Value(contextKey); value != nil {
		var ok bool
		if window, ok = value.(desktop); !ok {
			// 宁可网页上不能选文件，也不能让桌面版的对话框失效。
			log.Print("Wails 的接口变了，网页管理页暂时不能选择文件，请更新 mux/webui/wailshost")
			return ctx
		}
		quit = window.Quit
	}
	return context.WithValue(ctx, contextKey, &proxy{desktop: window, caller: caller, quit: quit}) //nolint:staticcheck // 必须与 Wails 使用同一个键
}

func (p *proxy) Quit() {
	if p.quit != nil {
		p.quit()
	}
}

func filters(items []runtime.FileFilter) []webui.DialogFilter {
	result := make([]webui.DialogFilter, 0, len(items))
	for _, item := range items {
		result = append(result, webui.DialogFilter{Name: item.DisplayName, Pattern: item.Pattern})
	}
	return result
}

func (p *proxy) OpenFileDialog(options runtime.OpenDialogOptions) (string, error) {
	if call := p.caller(); call != nil {
		paths, err := call.OpenFiles(options.Title, filters(options.Filters), false)
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	return p.desktop.OpenFileDialog(options)
}

func (p *proxy) OpenMultipleFilesDialog(options runtime.OpenDialogOptions) ([]string, error) {
	if call := p.caller(); call != nil {
		return call.OpenFiles(options.Title, filters(options.Filters), true)
	}
	return p.desktop.OpenMultipleFilesDialog(options)
}

func (p *proxy) OpenDirectoryDialog(options runtime.OpenDialogOptions) (string, error) {
	if call := p.caller(); call != nil {
		return call.OpenDirectory(options.Title, options.DefaultDirectory)
	}
	return p.desktop.OpenDirectoryDialog(options)
}

func (p *proxy) SaveFileDialog(options runtime.SaveDialogOptions) (string, error) {
	if call := p.caller(); call != nil {
		return call.SaveFile(options.DefaultFilename)
	}
	return p.desktop.SaveFileDialog(options)
}

func (p *proxy) MessageDialog(options runtime.MessageDialogOptions) (string, error) {
	call := p.caller()
	if call == nil {
		return p.desktop.MessageDialog(options)
	}
	if len(options.Buttons) > 0 {
		answer, err := call.Message(options.Title, options.Message, options.Buttons)
		if err == nil && answer == "" {
			answer = options.CancelButton
		}
		return answer, err
	}
	// 与桌面版的返回值一致：提问返回 Yes 或 No，其余返回 Ok。
	if strings.EqualFold(string(options.Type), string(runtime.QuestionDialog)) {
		answer, err := call.Message(options.Title, options.Message, []string{"是", "否"})
		if err != nil || answer != "是" {
			return "No", err
		}
		return "Yes", nil
	}
	_, err := call.Message(options.Title, options.Message, []string{"确定"})
	return "Ok", err
}

var errNoDesktop = errors.New("当前没有桌面窗口，请在网页里操作")

// noDesktop 是没有桌面窗口时的实现：窗口操作什么都不做，需要用户选择的操作返回错误。
type noDesktop struct{}

func (noDesktop) Run(context.Context) error { return nil }
func (noDesktop) RunMainLoop()              {}
func (noDesktop) ExecJS(string)             {}
func (noDesktop) Hide()                     {}
func (noDesktop) Show()                     {}
func (noDesktop) Quit()                     {}

func (noDesktop) OpenFileDialog(runtime.OpenDialogOptions) (string, error) { return "", errNoDesktop }
func (noDesktop) OpenMultipleFilesDialog(runtime.OpenDialogOptions) ([]string, error) {
	return nil, errNoDesktop
}
func (noDesktop) OpenDirectoryDialog(runtime.OpenDialogOptions) (string, error) {
	return "", errNoDesktop
}
func (noDesktop) SaveFileDialog(runtime.SaveDialogOptions) (string, error) { return "", errNoDesktop }
func (noDesktop) MessageDialog(runtime.MessageDialogOptions) (string, error) {
	return "", errNoDesktop
}

func (noDesktop) WindowSetTitle(string)                   {}
func (noDesktop) WindowShow()                             {}
func (noDesktop) WindowHide()                             {}
func (noDesktop) WindowCenter()                           {}
func (noDesktop) WindowToggleMaximise()                   {}
func (noDesktop) WindowMaximise()                         {}
func (noDesktop) WindowUnmaximise()                       {}
func (noDesktop) WindowMinimise()                         {}
func (noDesktop) WindowUnminimise()                       {}
func (noDesktop) WindowSetAlwaysOnTop(bool)               {}
func (noDesktop) WindowSetPosition(int, int)              {}
func (noDesktop) WindowGetPosition() (int, int)           { return 0, 0 }
func (noDesktop) WindowSetSize(int, int)                  {}
func (noDesktop) WindowGetSize() (int, int)               { return 0, 0 }
func (noDesktop) WindowSetMinSize(int, int)               {}
func (noDesktop) WindowSetMaxSize(int, int)               {}
func (noDesktop) WindowFullscreen()                       {}
func (noDesktop) WindowUnfullscreen()                     {}
func (noDesktop) WindowSetBackgroundColour(*options.RGBA) {}
func (noDesktop) WindowReload()                           {}
func (noDesktop) WindowReloadApp()                        {}
func (noDesktop) WindowSetSystemDefaultTheme()            {}
func (noDesktop) WindowSetLightTheme()                    {}
func (noDesktop) WindowSetDarkTheme()                     {}
func (noDesktop) WindowIsMaximised() bool                 { return false }
func (noDesktop) WindowIsMinimised() bool                 { return false }
func (noDesktop) WindowIsNormal() bool                    { return true }
func (noDesktop) WindowIsFullscreen() bool                { return false }
func (noDesktop) WindowClose()                            {}
func (noDesktop) WindowPrint()                            {}

func (noDesktop) ScreenGetAll() ([]runtime.Screen, error) { return nil, errNoDesktop }
func (noDesktop) MenuSetApplicationMenu(*menu.Menu)       {}
func (noDesktop) MenuUpdateApplicationMenu()              {}
func (noDesktop) Notify(string, ...any)                   {}
func (noDesktop) BrowserOpenURL(string)                   {}
func (noDesktop) ClipboardGetText() (string, error)       { return "", errNoDesktop }
func (noDesktop) ClipboardSetText(string) error           { return errNoDesktop }

func (noDesktop) InitializeNotifications() error                          { return errNoDesktop }
func (noDesktop) CleanupNotifications()                                   {}
func (noDesktop) IsNotificationAvailable() bool                           { return false }
func (noDesktop) RequestNotificationAuthorization() (bool, error)         { return false, errNoDesktop }
func (noDesktop) CheckNotificationAuthorization() (bool, error)           { return false, errNoDesktop }
func (noDesktop) OnNotificationResponse(func(runtime.NotificationResult)) {}
func (noDesktop) SendNotification(runtime.NotificationOptions) error      { return errNoDesktop }
func (noDesktop) SendNotificationWithActions(runtime.NotificationOptions) error {
	return errNoDesktop
}
func (noDesktop) RegisterNotificationCategory(runtime.NotificationCategory) error {
	return errNoDesktop
}
func (noDesktop) RemoveNotificationCategory(string) error  { return errNoDesktop }
func (noDesktop) RemoveAllPendingNotifications() error     { return errNoDesktop }
func (noDesktop) RemovePendingNotification(string) error   { return errNoDesktop }
func (noDesktop) RemoveAllDeliveredNotifications() error   { return errNoDesktop }
func (noDesktop) RemoveDeliveredNotification(string) error { return errNoDesktop }
func (noDesktop) RemoveNotification(string) error          { return errNoDesktop }
