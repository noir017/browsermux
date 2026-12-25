#!/usr/bin/env bash
# 启动一个程序，登录它的网页管理页并调用几个后端函数。CI 用它确认桌面版和服务端版都能正常工作。
#   scripts/smoke-web.sh <可执行文件> <端口>
set -euo pipefail
exe="$(realpath "$1")"
base="http://127.0.0.1:$2"
work="$(mktemp -d)"
export XDG_DATA_HOME="$work/data" XDG_CONFIG_HOME="$work/config"
export BROWSERMUX_WEB_LISTEN="127.0.0.1:$2" BROWSERMUX_WEB_PASSWORD="smoke-test-password"

(cd "$(dirname "$exe")" && exec "$exe") >"$work/log" 2>&1 &
pid=$!
cleanup() {
  kill "$pid" 2>/dev/null || true
  for _ in $(seq 40); do kill -0 "$pid" 2>/dev/null || break; sleep 0.25; done
  kill -9 "$pid" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT
fail() { echo "失败: $1"; tail -n 40 "$work/log"; exit 1; }

for _ in $(seq 120); do
  curl -fs -o /dev/null "$base/__mux/login" && break
  kill -0 "$pid" 2>/dev/null || fail "程序已经退出"
  sleep 0.25
done

curl -fs -c "$work/cookie" -H 'Content-Type: application/json' -d "{\"password\":\"$BROWSERMUX_WEB_PASSWORD\"}" "$base/__mux/login" >/dev/null || fail "登录"
# 先取完再查找。写成 curl | grep -q 时，grep 找到就退出，curl 还没写完会报错，偶尔误判为失败。
body="$(curl -fsS -b "$work/cookie" "$base/")" || fail "打开首页"
grep -q '__mux/bridge.js' <<<"$body" || fail "首页没有注入脚本"
body="$(curl -fsS -b "$work/cookie" "$base/__mux/bridge.js")" || fail "读取注入脚本"
grep -q '"BrowserProfileList"' <<<"$body" || fail "没有后端函数"

# 函数调用要求先建立页面连接。
SMOKE_BASE="$base" SMOKE_COOKIE="$(awk '/browsermux_session/ {print $7}' "$work/cookie")" node -e '
  const base = process.env.SMOKE_BASE, cookie = "browsermux_session=" + process.env.SMOKE_COOKIE, page = "smoke-test-page-0001";
  const socket = new WebSocket(base.replace("http", "ws") + "/__mux/socket?page=" + page, { headers: { cookie } });
  const call = async (method, args) => {
    const response = await fetch(base + "/__mux/rpc/" + method, { method: "POST", headers: { cookie, "X-Mux-Page": page }, body: JSON.stringify(args) });
    const body = await response.json();
    if (body.error !== undefined) throw new Error(method + ": " + body.error);
    return body.result;
  };
  const timer = setTimeout(() => { console.error("超时"); process.exit(1); }, 15000);
  socket.onerror = event => { console.error("连接失败", event.message ?? ""); process.exit(1); };
  socket.onopen = async () => {
    try {
      const kernels = await call("BrowserCoreBackendOptions", []);
      await call("BrowserProfileList", []);
      const settings = await call("GetWebUISettings", []);
      if (kernels.length < 4 || !settings.hasPassword) throw new Error("返回内容不对");
      console.log("正常：" + kernels.map(kernel => kernel.label).join("、"));
      clearTimeout(timer);
      process.exit(0);
    } catch (error) { console.error(error.message); process.exit(1); }
  };
' || fail "调用后端函数"
