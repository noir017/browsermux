// Package native 找出本机安装的浏览器和里面的用户，并按平时的方式打开它们。
//
// 本包不引用本仓库的其他包，也不修改浏览器的任何文件。
package native

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
)

// Browser 是本机安装的一个浏览器。
type Browser struct {
	ID   string
	Name string
	// DataDir 是浏览器平时使用的数据目录。
	DataDir string
	// Command 是平时打开它的命令。Linux 取自桌面菜单，保留用户自己加的参数。
	Command []string
}

// User 是浏览器里的一个用户（个人资料）。
type User struct {
	// Dir 是用户目录名，例如 Default、Profile 1。
	Dir   string
	Name  string
	Email string
}

type definition struct {
	id, name string
	// dataDir 按 GOOS 列出数据目录，相对于系统的配置目录。
	dataDir map[string]string
	// commands 按 GOOS 列出程序：Linux 是命令名，macOS、Windows 是相对安装目录的路径。
	commands map[string][]string
	// desktop 是 Linux 桌面菜单文件名。
	desktop []string
}

var definitions = []definition{
	{
		id: "chrome", name: "Google Chrome",
		dataDir:  map[string]string{"linux": "google-chrome", "darwin": "Google/Chrome", "windows": "Google/Chrome/User Data"},
		commands: map[string][]string{"linux": {"google-chrome", "google-chrome-stable"}, "darwin": {"Google Chrome.app/Contents/MacOS/Google Chrome"}, "windows": {"Google/Chrome/Application/chrome.exe"}},
		desktop:  []string{"google-chrome.desktop", "com.google.Chrome.desktop"},
	},
	{
		id: "edge", name: "Microsoft Edge",
		dataDir:  map[string]string{"linux": "microsoft-edge", "darwin": "Microsoft Edge", "windows": "Microsoft/Edge/User Data"},
		commands: map[string][]string{"linux": {"microsoft-edge", "microsoft-edge-stable"}, "darwin": {"Microsoft Edge.app/Contents/MacOS/Microsoft Edge"}, "windows": {"Microsoft/Edge/Application/msedge.exe"}},
		desktop:  []string{"microsoft-edge.desktop", "com.microsoft.Edge.desktop"},
	},
	{
		id: "brave", name: "Brave",
		dataDir:  map[string]string{"linux": "BraveSoftware/Brave-Browser", "darwin": "BraveSoftware/Brave-Browser", "windows": "BraveSoftware/Brave-Browser/User Data"},
		commands: map[string][]string{"linux": {"brave-browser", "brave-browser-stable", "brave"}, "darwin": {"Brave Browser.app/Contents/MacOS/Brave Browser"}, "windows": {"BraveSoftware/Brave-Browser/Application/brave.exe"}},
		desktop:  []string{"brave-browser.desktop", "com.brave.Browser.desktop"},
	},
	{
		id: "chromium", name: "Chromium",
		dataDir:  map[string]string{"linux": "chromium", "darwin": "Chromium", "windows": "Chromium/User Data"},
		commands: map[string][]string{"linux": {"chromium", "chromium-browser"}, "darwin": {"Chromium.app/Contents/MacOS/Chromium"}, "windows": {"Chromium/Application/chrome.exe"}},
		desktop:  []string{"chromium.desktop", "chromium-browser.desktop", "org.chromium.Chromium.desktop"},
	},
}

// List 返回本机已经安装并且用过的浏览器。
func List() []Browser {
	var browsers []Browser
	for _, def := range definitions {
		if browser, ok := def.resolve(); ok {
			browsers = append(browsers, browser)
		}
	}
	return browsers
}

// Find 按 id 查找本机浏览器。
func Find(id string) (Browser, bool) {
	for _, def := range definitions {
		if def.id == id {
			return def.resolve()
		}
	}
	return Browser{}, false
}

// NameOf 返回浏览器的展示名，没有安装时也能用。
func NameOf(id string) string {
	for _, def := range definitions {
		if def.id == id {
			return def.name
		}
	}
	return id
}

func (d definition) resolve() (Browser, bool) {
	root, relative := configRoot(), d.dataDir[goruntime.GOOS]
	if root == "" || relative == "" {
		return Browser{}, false
	}
	browser := Browser{ID: d.id, Name: d.name, DataDir: filepath.Join(root, filepath.FromSlash(relative))}
	if len(browser.Users()) == 0 {
		return Browser{}, false
	}
	browser.Command = d.command()
	return browser, len(browser.Command) > 0
}

func configRoot() string {
	switch goruntime.GOOS {
	case "windows":
		return os.Getenv("LOCALAPPDATA")
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support")
		}
		return ""
	}
	// 与 Chromium 查找数据目录的顺序一致。
	for _, key := range []string{"CHROME_CONFIG_HOME", "XDG_CONFIG_HOME"} {
		if dir := os.Getenv(key); dir != "" {
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config")
	}
	return ""
}

func (d definition) command() []string {
	names := d.commands[goruntime.GOOS]
	if goruntime.GOOS == "linux" {
		if command := desktopCommand(d.desktop, names); command != nil {
			return command
		}
		for _, name := range names {
			if path, err := exec.LookPath(name); err == nil {
				return []string{path}
			}
		}
		return nil
	}
	for _, root := range installRoots() {
		for _, name := range names {
			path := filepath.Join(root, filepath.FromSlash(name))
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return []string{path}
			}
		}
	}
	return nil
}

func installRoots() []string {
	if goruntime.GOOS == "darwin" {
		roots := []string{"/Applications"}
		if home, err := os.UserHomeDir(); err == nil {
			roots = append(roots, filepath.Join(home, "Applications"))
		}
		return roots
	}
	var roots []string
	for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if dir := os.Getenv(key); dir != "" {
			roots = append(roots, dir)
		}
	}
	return roots
}

// Users 返回浏览器里的用户，名字取自浏览器自己的记录。
func (b Browser) Users() []User {
	data, err := os.ReadFile(filepath.Join(b.DataDir, "Local State"))
	if err != nil {
		return nil
	}
	var state struct {
		Profile struct {
			InfoCache map[string]struct {
				Name  string `json:"name"`
				Email string `json:"user_name"`
			} `json:"info_cache"`
		} `json:"profile"`
	}
	if json.Unmarshal(data, &state) != nil {
		return nil
	}
	var users []User
	for dir, info := range state.Profile.InfoCache {
		if b.hasUserDir(dir) {
			users = append(users, User{Dir: dir, Name: info.Name, Email: info.Email})
		}
	}
	slices.SortFunc(users, func(a, b User) int {
		if order := userOrder(a.Dir) - userOrder(b.Dir); order != 0 {
			return order
		}
		return strings.Compare(a.Dir, b.Dir)
	})
	return users
}

// FindUser 按目录名查找用户。
func (b Browser) FindUser(dir string) (User, bool) {
	users := b.Users()
	index := slices.IndexFunc(users, func(user User) bool { return user.Dir == dir })
	if index < 0 {
		return User{}, false
	}
	return users[index], true
}

func (b Browser) hasUserDir(dir string) bool {
	if dir == "" || dir == "." || dir == ".." || strings.ContainsAny(dir, `/\`) {
		return false
	}
	info, err := os.Stat(filepath.Join(b.DataDir, dir))
	return err == nil && info.IsDir()
}

// userOrder 让 Default 排最前，Profile 2 排在 Profile 10 前面。
func userOrder(dir string) int {
	if dir == "Default" {
		return 0
	}
	if number, err := strconv.Atoi(strings.TrimPrefix(dir, "Profile ")); err == nil && number > 0 {
		return number
	}
	return 1 << 30
}
