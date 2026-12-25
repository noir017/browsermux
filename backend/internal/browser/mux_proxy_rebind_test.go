package browser

import (
	"strings"
	"testing"
)

func rebindProfile() *Profile {
	return &Profile{
		ProfileId: "p1", ProfileName: "实例1", ProxyMode: ProxyModeFixed,
		ProxyId: "a-hk", ProxyConfig: "socks5://10.0.0.1:1080",
		ProxyBindSourceID: "sub-a", ProxyBindSourceURL: "https://a.example.com/sub", ProxyBindName: "香港 01",
	}
}

func TestMuxRebindOrder(t *testing.T) {
	sameNameOther := Proxy{ProxyId: "b-hk", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.2:1080", SourceID: "sub-b", SourceURL: "https://b.example.com/sub"}
	sameConfigOther := Proxy{ProxyId: "b-same", ProxyName: "HK", ProxyConfig: "socks5://10.0.0.1:1080", SourceID: "sub-b", SourceURL: "https://b.example.com/sub"}
	sameSource := Proxy{ProxyId: "a-new", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.3:1080", SourceID: "sub-a", SourceURL: "https://a.example.com/sub"}
	cases := []struct {
		name string
		pool []Proxy
		want string
	}{
		{"只有另一个订阅的同名节点，不换绑", []Proxy{sameNameOther}, ""},
		{"另一个订阅里有配置相同的节点，选它而不是同名的", []Proxy{sameNameOther, sameConfigOther}, "b-same"},
		{"同一个订阅的同名节点优先", []Proxy{sameNameOther, sameConfigOther, sameSource}, "a-new"},
		{"手动添加的同名节点配置不同，不换绑", []Proxy{{ProxyId: "m", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.9:1080"}}, ""},
		{"配置相同的有两个，选同名的", []Proxy{sameConfigOther, {ProxyId: "c", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.1:1080", SourceID: "sub-c"}}, "c"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			hit, ok, mode := matchProxyBySnapshot(rebindProfile(), item.pool, true)
			if ok != (item.want != "") || hit.ProxyId != item.want {
				t.Fatalf("选中 %q（%s），应当是 %q", hit.ProxyId, mode, item.want)
			}
		})
	}
}

// 绑定清理以后只剩名字，这时也不能换成另一个订阅的同名节点；原订阅回来时可以恢复。
func TestMuxClearedBindingOnlyReturnsToItsOwnSource(t *testing.T) {
	profile := rebindProfile()
	profile.ProxyId, profile.ProxyConfig = "", ""
	other := Proxy{ProxyId: "b-hk", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.2:1080", SourceID: "sub-b"}
	if hit, ok, _ := matchProxyBySnapshot(profile, []Proxy{other}, true); ok {
		t.Fatalf("不应当换成 %s", hit.ProxyId)
	}
	own := Proxy{ProxyId: "a-hk-2", ProxyName: "香港 01", ProxyConfig: "socks5://10.0.0.1:1080", SourceID: "sub-a"}
	if hit, ok, _ := matchProxyBySnapshot(profile, []Proxy{other, own}, true); !ok || hit.ProxyId != "a-hk-2" {
		t.Fatalf("原订阅回来后应当恢复绑定，实际 %q", hit.ProxyId)
	}
	manual := &Profile{ProxyMode: ProxyModeFixed, ProxyBindName: "香港 01"}
	if hit, ok, _ := matchProxyBySnapshot(manual, []Proxy{other}, true); ok {
		t.Fatalf("手动添加的节点删掉后，不应当换成订阅里的 %s", hit.ProxyId)
	}
}

func TestMuxRebindNoticeTellsWhetherExitChanged(t *testing.T) {
	profile := rebindProfile()
	profile.ProxyConfig = "socks5://10.0.0.1:1080"
	if notice := proxyRebindNotice(profile, " SOCKS5://10.0.0.1:1080 "); !strings.Contains(notice, "未变") {
		t.Fatalf("配置没变时应当说未变: %s", notice)
	}
	for _, previous := range []string{"socks5://10.0.0.2:1080", ""} {
		if notice := proxyRebindNotice(profile, previous); strings.Contains(notice, "未变") || !strings.Contains(notice, "出口可能变了") {
			t.Fatalf("原来的配置是 %q，提示却是: %s", previous, notice)
		}
	}
}
