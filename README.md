# BrowserMux

> 一个入口，管理多种浏览器内核。每个实例有独立的内核、指纹、代理和数据，可以手动用，也可以交给脚本或 AI 操作。

BrowserMux 是基于 [Ant Browser](https://github.com/black-ant/Ant-Browser) 的独立衍生项目，**非官方版本，与原作者无关**。仅限非商业用途，见[许可证](#许可证)。

## 和 Ant Browser 的区别

| 功能 | 说明 |
| --- | --- |
| 多种内核 | 每个实例可选 `fingerprint-chromium`、[Cloak](https://github.com/CloakHQ/CloakBrowser)、[Clearcote](https://github.com/clearcotelabs/clearcote-browser) 或原版 Chromium、Chrome；加一份描述文件就能接入别的内核，见 [docs/kernels.md](docs/kernels.md) |
| 原生模式 | 直接打开本机的 Chrome、Edge，使用原来的数据，和平时打开一样，见 [docs/native-browser.md](docs/native-browser.md) |
| 内核能力检测 | 新内核会自动检测支持哪些功能，不支持的提前回退或说明原因 |
| 网页管理页 | 在普通浏览器里使用全部功能，另有不需要桌面环境的服务端版，见 [docs/web-ui.md](docs/web-ui.md) |
| MCP 服务 | Claude Code、Cursor 等 AI 客户端可直接管理实例、操作页面、运行脚本，见 [docs/mcp-server.md](docs/mcp-server.md) |
| 按实例的 CDP 入口 | `/cdp/<实例名或ID>/`，多个客户端同时用不会互相抢；实例没运行会自动拉起 |
| CDP 鉴权 | 开启 API Key 后，CDP 转发和 WebSocket 也校验 key |

其余功能（代理池、虚拟分组、备份、自动化脚本等）来自 Ant Browser 并持续同步，用法见[原项目说明](https://github.com/black-ant/Ant-Browser#readme)。本项目自己的改动记在 [CHANGELOG.browsermux.md](CHANGELOG.browsermux.md)。

计划中：Firefox 系内核。

## 使用

还没有发布安装包，目前有两种用法。

**Docker**（Linux amd64 / arm64，通过 noVNC 访问界面）：见 [docker-antbrowser](https://github.com/noir017/docker-antbrowser)。

**从源码运行**：需要 Go 1.26+、Node.js 24 和 [Wails v2](https://wails.io/docs/gettingstarted/installation)。

```bash
cd frontend && npm ci && npm run build && cd ..
go build -tags 'desktop production webkit2_41' -o build/bin/ant-chrome .   # Linux
```

Windows 和 macOS 见 [bat/README.md](bat/README.md) 与 [publish/mac/README.md](publish/mac/README.md)。

### 准备内核

项目不附带浏览器内核，需要自己下载，再到「内核管理」里添加。内核类型会按目录名识别，认不出时手动选一下。

| 内核 | 改指纹 | 目录要求 |
| --- | --- | --- |
| fingerprint-chromium | 能 | 目录下有 `chrome` 或 `chrome.exe` |
| Cloak | 能 | 目录下有浏览器程序，或 `chromium-<版本>/` 子目录 |
| Clearcote | 能 | 目录下有浏览器程序，目录名以 `clearcote` 开头 |
| 通用 Chromium | 不能 | Chromium、Chrome、Edge、Brave 的安装目录 |

不同内核支持的指纹参数不同，以实例编辑页的「内核能力表」为准。使用 Cloak 要注意：

- 它的二进制不开源，许可证禁止再分发，请从官方渠道下载。
- 需要 license 时，在内核的「环境变量」里填 `CLOAKBROWSER_LICENSE_KEY=...`。

## 从 Ant Browser 迁移

程序名 `ant-chrome`、数据目录、`X-Ant-Api-Key` 请求头和 `ant_*` 工具名都没有改，已有数据和脚本可以直接用。数据库会在首次启动时自动升级，升级前会先备份。

## 同步上游

```bash
scripts/sync-upstream.sh
```

约定见 [AGENTS.md](AGENTS.md)。

## 许可证

本项目沿用 Ant Browser 的 [PolyForm Noncommercial License 1.0.0](LICENSE)：可以使用、修改和分发，**不能用于商业用途**。

随附的 [Xray-core](https://github.com/XTLS/Xray-core) 和 [sing-box](https://github.com/SagerNet/sing-box) 是各自独立的程序，适用它们自己的许可证，源码见对应仓库。

感谢 Ant Browser 及其贡献者。
