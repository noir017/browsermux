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
- 修复：走代理时 WebRTC 仍会直连，暴露真实 IP。涉及自己加的内核、类型选错的原版 Chrome，以及从 Cloak 换到通用 Chromium 的实例。现在不管哪种内核，走代理都会带上「只走代理」的 WebRTC 策略；实例里自己写了 `--webrtc-ip-handling-policy` 的不变。
- 修复：原版 Chrome、Chromium 被当成 fingerprint-chromium 或 Cloak，指纹没改却显示正常。新加的内核认不出时按「通用 Chromium」处理；以前存错类型的照常启动、参数不变，内核管理、实例编辑页和启动后的提醒会写明没有改指纹，内核管理里可以一键改类型。
- 修复：fingerprint-chromium 官方 Linux 包读不出版本，旧写法的指纹参数没有转换，在 144 以上全部失效。Windows 上直接填已安装的 Chrome 目录，也能读出版本。
- 修复：Cloak 实例设的时区不生效，「按代理匹配」却提示已设置；WebGL 的厂商和型号也一样。**已有的 Cloak 实例里设过这三项的，更新后重启实例就会开始生效**，网站看到的时区、显卡会随之改变。
- 修复：macOS 上新实例的默认平台写成 `mac`，没有内核认识，换到别的系统会露出真实平台。默认值改为 `macos`，已保存的 `mac` 启动时自动换掉。
- 修复：Windows 上停止原生模式的实例会报 `exit status 128`，浏览器也没有关（按代码和单元测试修正，还没有在 Windows 上实测）。
- 修复：系统 Chrome 自动更新、Cloak 自己下载新版后，内核能力没有重新检测。现在启动实例后会在后台补测一次。
- 修复：Brave、Edge 和自己加的内核不能重新下载，也不能从压缩包导入，总是提示找不到程序。
- 描述文件缺失的内核会明确报错，不再当成 fingerprint-chromium 启动。
- CDP：新增按实例的入口 `/cdp/<实例名或ID>/`；开启 API 鉴权后，CDP 转发也校验 key。
