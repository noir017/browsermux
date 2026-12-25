package backend

import (
	"strings"
	"testing"
	"time"
)

// 套餐信息每次刷新数字都变，忽略过一次就要一直忽略；真正的节点不能被误伤。
func TestMuxIgnoredPlanInfoStaysIgnored(t *testing.T) {
	node := func(name string) clashNode {
		return testClashNode(t, name, map[string]interface{}{"type": "ss", "server": name})
	}
	meta := proxySourceMeta{SourceID: "src-1", SourceURL: testSubURL, NamePrefix: "机场"}
	ignored := []string{"机场-剩余流量：88 GB", "机场-套餐到期：2026-12-31", "机场-距离下次重置剩余：12 天", "机场-Traffic: 1.5GB / 100GB", "机场-香港 10G"}
	plan := buildRefreshedProxyPool(nil, meta, []clashNode{
		node("剩余流量：87.5 GB"), node("套餐到期：2027-01-31"), node("距离下次重置剩余：3 天"), node("Traffic: 20.1GB / 100GB"),
		node("香港 10G"), node("香港 20G"), node("香港 01"), node("剩余流量不限速节点"),
	}, ignored, newTestIDGenerator(), time.Now())
	names := []string{}
	for _, row := range plan.merged {
		if row.SourceID == "src-1" {
			names = append(names, row.ProxyName)
		}
	}
	if got, want := strings.Join(names, "|"), "机场-香港 20G|机场-香港 01|机场-剩余流量不限速节点"; got != want {
		t.Fatalf("导入了 %s\n应当是 %s", got, want)
	}
}
