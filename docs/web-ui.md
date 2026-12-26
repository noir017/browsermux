# 网页管理页

在普通浏览器里打开和桌面版一样的界面，功能也一样。默认关闭。

## 开启

**桌面版**：在「系统设置 → 网页管理页」里设置密码并打开开关，然后访问 `http://127.0.0.1:19880`。

**没有桌面的服务器**：用 `browsermux-server`，见下一节。

| 环境变量 | 作用 |
| --- | --- |
| `BROWSERMUX_WEB_LISTEN` | 监听地址，设置后自动开启。桌面版同样有效 |
| `BROWSERMUX_WEB_PASSWORD` | 登录密码。每次启动都以它为准，会覆盖在设置页里改过的密码 |

由环境变量或启动参数开启时，不能在设置页里关闭或改地址，避免把自己锁在外面。

## 部署到服务器

`browsermux-server` 是单个文件，不依赖 GTK 和 WebKit。它和桌面版使用同一份数据，不能同时运行。

**1. 构建**，需要 Go 1.26 以上和 Node.js 24：

```bash
cd frontend && npm ci && npm run build && cd ..
CGO_ENABLED=0 go build -ldflags "-X main.version=1.0.0" -o browsermux-server ./cmd/browsermux-server
```

**2. 试运行**。浏览器实例要有能显示窗口的环境，没有桌面时用 Xvfb：

```bash
sudo apt install xvfb
BROWSERMUX_WEB_PASSWORD='至少 8 个字符' xvfb-run -a ./browsermux-server -listen 127.0.0.1:19880
```

没有设置过密码时，会随机生成一个，只在日志里打印一次。

**3. 装内核**。打开网页后，先到「内核管理」下载或导入一个内核，才能启动实例。用 root 运行、或者在容器里运行时，还要在「内核管理 → 全局设置」的默认启动参数里加上 `--no-sandbox`。

**数据的位置**：`config.yaml`、`data/`、`chrome/`、`exports/`、`uploads/` 都在程序所在的目录；用 `-root <目录>` 可以换到别处。这个目录不能写入时，改放在 `$XDG_DATA_HOME/ant-browser`，默认是 `~/.local/share/ant-browser`。

### 常驻运行

用 systemd 时，虚拟桌面和程序分成两个服务，停止时先停程序：

```ini
# /etc/systemd/system/browsermux-display.service
[Service]
User=browsermux
ExecStart=/usr/bin/Xvfb :99 -screen 0 1920x1080x24 -nolisten tcp
Restart=on-failure
```

```ini
# /etc/systemd/system/browsermux.service
[Unit]
Requires=browsermux-display.service
After=browsermux-display.service network-online.target

[Service]
User=browsermux
Environment=DISPLAY=:99
# 里面写一行 BROWSERMUX_WEB_PASSWORD=密码，权限设为 600
EnvironmentFile=/etc/browsermux.env
ExecStart=/opt/browsermux/browsermux-server -listen 127.0.0.1:19880
KillMode=mixed
TimeoutStopSec=30
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

**`KillMode=mixed` 不能省**。默认会把停止信号同时发给浏览器的所有子进程，它们来不及把 Cookie 写进磁盘，刚登录的状态会丢。自己写启动脚本、放进容器时也一样：停止信号只发给 `browsermux-server` 自己，由它关闭浏览器，最多需要 10 秒。

### 反向代理

nginx 的写法：

```nginx
location / {
    proxy_pass http://127.0.0.1:19880;
    proxy_http_version 1.1;
    # 少了这三行，能登录，但列表一直加载不出来
    proxy_set_header Host $http_host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header X-Forwarded-Proto $scheme;
    # 默认超过 1 MB 的上传会被拒绝
    client_max_body_size 0;
    proxy_request_buffering off;
}
```

不用调大超时时间。不支持放在子路径下（例如 `/browsermux/`），请用单独的域名或端口。

## 安全

- **登录后等于完全控制这个程序**，包括运行自动化脚本。所以它使用单独的密码，不和 API Key 共用。
- 默认只监听本机。要从外面访问，请放在 HTTPS [反向代理](#反向代理)后面。直接监听 `0.0.0.0` 时，密码会以明文传输。
- 配置文件只保存密码摘要。修改密码、重启服务或者登录满 7 天后，要重新登录；打开着的页面会就地弹出登录框，没保存的内容还在。退出登录在「系统设置 → 网页管理页」。一分钟内输错 8 次会暂停登录。

## 和桌面版的区别

- **选择文件**：从你的电脑上传到服务器，一天后自动删除。
- **选择文件夹**：填写服务器上的路径。
- **导出和下载备份**：保存到服务器的 `exports/` 目录，同时自动下载。这个目录不会自动清理。
- **断线**：连接断开 2 秒后页面顶部会提示，这时点的操作马上报错，不会等到恢复后再执行。
- **通知**：没有网页打开时，实例崩溃、换节点、代理失效的通知会留着，下次打开时进通知中心。最多留 100 条，重启服务后清空。
- **打开目录**：显示它在服务器上的路径，可以复制。备份历史里点备份文件的地址，会直接下载这份备份。
- **最小化、置顶等**：只对桌面窗口有意义，在网页里没有效果。

## 实现

前端只通过 `window.go` 和 `window.runtime` 访问后端。[mux/webui](../mux/webui) 在页面最前面注入一段脚本来实现这两个对象，把函数调用转成 HTTP 请求，把事件转成 WebSocket 消息。1.5 秒还没执行完的调用先回复“还在执行”，完成后从 WebSocket 通知页面来取结果，所以不怕反向代理超时，断线重连后也能拿到。上游新增的页面和功能会自动出现，不用另外适配。

系统对话框在 [mux/webui/wailshost](../mux/webui/wailshost) 统一接管：从网页调用时显示在网页上，否则照常弹出系统对话框。升级 Wails 后要先看这个目录的测试。
