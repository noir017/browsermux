package native

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// desktopCommand 从桌面菜单里取出平时打开浏览器的命令。用户自己的菜单优先于系统的。
// 启动的不是 names 里的程序时（例如 Flatpak 版，数据目录也不同）不使用。
func desktopCommand(files, names []string) []string {
	for _, dir := range applicationDirs() {
		for _, file := range files {
			data, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				continue
			}
			command := parseExec(string(data))
			if len(command) > 0 && slices.Contains(names, filepath.Base(command[0])) {
				return command
			}
		}
	}
	return nil
}

func applicationDirs() []string {
	var roots []string
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		roots = append(roots, dir)
	} else if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, ".local", "share"))
	}
	system := os.Getenv("XDG_DATA_DIRS")
	if system == "" {
		system = "/usr/local/share:/usr/share"
	}
	roots = append(roots, filepath.SplitList(system)...)
	for index, root := range roots {
		roots[index] = filepath.Join(root, "applications")
	}
	return roots
}

// parseExec 取出 [Desktop Entry] 段的 Exec，并去掉 %U 之类的占位符。
func parseExec(content string) []string {
	inEntry := false
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		value, ok := strings.CutPrefix(line, "Exec=")
		if !inEntry || !ok {
			continue
		}
		var command []string
		for _, word := range splitExec(value) {
			if len(word) == 2 && word[0] == '%' && word[1] != '%' {
				continue
			}
			command = append(command, strings.ReplaceAll(word, "%%", "%"))
		}
		return command
	}
	return nil
}

// splitExec 按空白切分，支持双引号和反斜杠转义。
func splitExec(value string) []string {
	var words []string
	var word strings.Builder
	quoted, escaped, started := false, false, false
	for _, char := range value {
		switch {
		case escaped:
			word.WriteRune(char)
			escaped = false
		case char == '\\':
			escaped, started = true, true
		case char == '"':
			quoted, started = !quoted, true
		case (char == ' ' || char == '\t') && !quoted:
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(char)
			started = true
		}
	}
	if started {
		words = append(words, word.String())
	}
	return words
}
