package backend

import (
	"regexp"
	"strings"
)

// 机场常把套餐信息做成节点，例如“剩余流量：88 GB”“套餐到期：2026-12-31”，每次刷新数字都不一样。
// 用户取消勾选过一次，之后数字变了也应当继续忽略。
//
// 只处理名字里有这类字眼、又带流量、天数、百分比或日期的，免得把“HK 10G”和“HK 20G”当成同一个。

var (
	planInfoPattern     = regexp.MustCompile(`(?i)流量|剩余|到期|过期|套餐|重置|有效期|traffic|remain|expir|reset`)
	changingPartPattern = regexp.MustCompile(`(?i)\d{4}[-/.年]\d{1,2}[-/.月]\d{1,2}日?(?:[ T]\d{1,2}:\d{2}(?::\d{2})?)?|\d+(?:\.\d+)?\s*(?:[TGMK]i?B|%|天|小时|days?|hours?)`)
)

// planInfoKey 把名字里会变的部分换成占位符，不是套餐信息时返回空。
func planInfoKey(name string) string {
	name = strings.TrimSpace(name)
	if !planInfoPattern.MatchString(name) || !changingPartPattern.MatchString(name) {
		return ""
	}
	return changingPartPattern.ReplaceAllString(name, "#")
}

func planInfoKeys(names []string) map[string]bool {
	keys := map[string]bool{}
	for _, name := range names {
		if key := planInfoKey(name); key != "" {
			keys[key] = true
		}
	}
	return keys
}
