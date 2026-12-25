package launchcode

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"ant-chrome/backend/internal/browser"
)

// 指定了实例的调用必须拿到这个实例自己的 CDP 入口。
// 统一入口跟着“最近激活的实例”走，别人激活另一个实例后再连就会操作到那个实例。

// explicitOnlyStarter 模拟原生模式：p-native 不会成为统一入口的目标。
type explicitOnlyStarter struct{ *fakeCDPStarter }

func (explicitOnlyStarter) ExplicitTargetOnly(profileID string) bool { return profileID == "p-native" }

func newProfileCDPURLServer(t *testing.T) *LaunchServer {
	t.Helper()
	fx := newCDPProfileFixture(t,
		&browser.Profile{ProfileId: "p-work", ProfileName: "work", Running: true},
		&browser.Profile{ProfileId: "p-native", ProfileName: "native", Running: true},
	)
	fx.server.starter = explicitOnlyStarter{fx.starter}
	fx.server.SetAPIAuthConfig(APIAuthConfig{})
	fx.server.port = 19876
	fx.server.SetActiveProfile(&browser.Profile{ProfileId: "p-work", DebugPort: 1, DebugReady: true})
	return fx.server
}

func postJSONForTest(t *testing.T, server *LaunchServer, path string, body interface{}) map[string]interface{} {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	NewTestHandler(server).ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("POST %s: status = %d, body %s", path, recorder.Code, recorder.Body)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSessionReturnsTargetProfileCDPURL(t *testing.T) {
	server := newProfileCDPURLServer(t)
	for _, id := range []string{"p-native", "p-work"} {
		want := "http://127.0.0.1:19876/cdp/" + id
		session, err := server.OpenRuntimeSession(LaunchSelector{ProfileID: id}, LaunchRequestParams{}, time.Second)
		if err != nil || !session.Ready {
			t.Fatalf("OpenRuntimeSession(%s) = %+v, %v", id, session, err)
		}
		if session.CDPURL != want {
			t.Errorf("OpenRuntimeSession(%s).CDPURL = %q, want %q", id, session.CDPURL, want)
		}
		for _, path := range []string{"/api/launch", "/api/runtime/session"} {
			if got := postJSONForTest(t, server, path, map[string]string{"profileId": id})["cdpUrl"]; got != want {
				t.Errorf("POST %s %s: cdpUrl = %v, want %q", path, id, got, want)
			}
		}
	}
}

func TestBatchLaunchReturnsCDPURLOfReportedProfile(t *testing.T) {
	server := newProfileCDPURLServer(t)
	payload := server.launchBatchSuccessPayload([]*browser.Profile{
		{ProfileId: "p-work", DebugPort: 1, DebugReady: true},
		{ProfileId: "p-native", DebugPort: 2, DebugReady: true},
	})
	if payload["activeProfileId"] != "p-native" || payload["cdpUrl"] != "http://127.0.0.1:19876/cdp/p-native" {
		t.Fatalf("activeProfileId = %v, cdpUrl = %v; both must describe p-native", payload["activeProfileId"], payload["cdpUrl"])
	}
}

// 没有指定实例的查询说的就是统一入口，地址不变。
func TestActiveSessionStillReturnsUnifiedCDPURL(t *testing.T) {
	server := newProfileCDPURLServer(t)
	session, err := server.ActiveRuntimeSession()
	if err != nil || session == nil || session.CDPURL != "http://127.0.0.1:19876" {
		t.Fatalf("ActiveRuntimeSession = %+v, %v", session, err)
	}
}
