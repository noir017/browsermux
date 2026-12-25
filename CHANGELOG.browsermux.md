# BrowserMux 更新日志

这里只记本项目自己的改动。随上游合并进来的改动见 [CHANGELOG.md](CHANGELOG.md)。

## 未发布

- 独立为 BrowserMux：更换名称、图标、更新源和关于页。程序名、数据目录、请求头和 MCP 工具名保持不变。
- 更新源：旧配置里指向上游的更新源会自动换成本项目，避免「检查更新」装回上游版本。
- 数据库：自己的迁移改用 10001 起的编号，不再和上游撞号；旧库首次启动时自动调整。
- 自动化：内核不支持静默启动时（如 Cloak 146），脚本冷启动自动改用普通方式启动。
- MCP 支持：新增 MCP（Model Context Protocol）服务，Claude Code、Claude Desktop、Cursor 等 AI 客户端可直接管理实例、执行自动化脚本和查看代理池；支持 HTTP 与 stdio 两种传输，复用本地 API 端口与鉴权设置。
- MCP 页面操作：基于 Playwright/CDP 的页面工具（导航、快照、点击、填表、截图、抽取、执行 JS、标签页管理、网络与控制台等）；按实例维护常驻会话，空闲 5 分钟自动回收。
- MCP 转发访问：新增 `mcp.allowed_hosts`，应用放在端口转发之后（容器 relay、`ssh -R`）时可放行对外地址；DNS rebinding 防护保持生效。
- 网页管理页：在普通浏览器里使用全部功能，需要单独设置密码，默认关闭，见 `docs/web-ui.md`。
- 服务端版：新增 `browsermux-server`，单个文件、不依赖桌面组件，提供网页管理页、本地 API 和 MCP。
- 多种内核：支持 fingerprint-chromium、Cloak、Clearcote 和原版 Chromium。每种内核用一份描述文件说明，也可以在 `data/kernels` 里添加自己的，见 `docs/kernels.md`。
- 原生模式：直接打开本机的 Chrome、Edge 等浏览器，使用原来的数据，和平时打开一样；可以选代理，默认不允许 agent 控制，见 `docs/native-browser.md`。
- 内核能力检测：新增内核后自动启动一次，检测能不能加载插件、种子是否生效等。已知不支持静默启动的内核（如 Cloak 146）直接普通启动，不用先失败一次。
- 内核环境变量：每种内核只接受自己前缀的环境变量，启动实例时注入。
- 修复：使用 Cloak 时，实例编辑页的「内核能力表」显示未识别，并套用 fingerprint-chromium 的结论。
- 修复：只装了 Cloak 时，下载插件按写死的 140 版本请求，而不是内核的真实版本。
- 修复：导入压缩包形式的内核后，类型总是 fingerprint-chromium。
- 修复：单实例包导出再导入后，内核类型会变成 fingerprint-chromium。实例包现在带上类型，但不带环境变量，避免泄露授权密钥。
- 修复：浏览器程序直接放在 `chrome/`，旁边又有 `chromium-<版本>` 目录时，会被误认成 Cloak。
- 修复：用接口或 MCP 创建实例时不写标签，实例编辑页会白屏。
- 描述文件缺失的内核会明确报错，不再当成 fingerprint-chromium 启动。
- CDP：新增按实例的入口 `/cdp/<实例名或ID>/`；开启 API 鉴权后，CDP 转发也校验 key。
- 修复：指定了实例，网页却可能开在另一个实例里（目标是原生模式的实例，或者几个客户端同时操作不同的实例时）。页面工具和自动化脚本现在直接连目标实例，连不上就报错，不再退回统一入口。`/api/launch`、`/api/runtime/session` 和 `ant_runtime_session` 返回的 `cdpUrl` 改为该实例自己的入口 `/cdp/<实例ID>`；根路径上的统一入口照旧可用。
- 安全：本地接口（`/api/*`、CDP 入口、`/mcp`）拒绝网页发来的请求。以前没有开启 API Key 时，在浏览器里打开一个恶意网页，就可能被它新建实例、带任意参数启动浏览器。curl、脚本、Playwright 不受影响。**有正文的请求现在必须带 `Content-Type: application/json`**，用 curl 的 `-d` 又没写类型的要补上 `-H 'Content-Type: application/json'`。
- 安全：`/api/*` 和 CDP 入口也检查 `Host`，和 `/mcp` 一样只接受本机地址，防止恶意网站通过 DNS rebinding 读走实例和标签页。**经端口转发（容器 relay、`ssh -R`）访问这些接口时，要把对外地址写进 `mcp.allowed_hosts`**，否则返回 403；已经为 `/mcp` 配置过的不用再改。
- 安全：`launch_server.auth.enabled` 为 `true` 但 `api_key` 为空时，拒绝所有请求并说明原因。以前等于没开鉴权，只在日志里有一行警告。
- 修复：有 MCP 客户端连着时开关 MCP、改端口或重置设置，本地接口会整个停掉。现在等 5 秒后断开旧连接并正常重启，客户端重新连接即可。
- 安全：日志和 `/api/launch/logs` 不再出现代理的账号密码，只留协议和主机。以前每次启动实例都会把完整的代理地址写进日志，旧的日志文件里仍然有，需要的话请手动删除。
- MCP：所有会话共用一份工具注册，每个会话少占 1 到 2 MB 内存。以前不主动结束会话的客户端半小时内能攒出上 GB。
