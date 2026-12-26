# 内核

一种内核就是一份描述文件 `kernel.json`，写明程序在哪、版本怎么认、参数怎么转换。主程序只按描述文件和检测结果办事，不判断具体是哪种内核。

## 内置内核

| id | 说明 |
| --- | --- |
| `fingerprint_chromium` | 默认内核，指纹参数完全按上游的能力表处理 |
| `cloak` | [CloakBrowser](https://github.com/CloakHQ/CloakBrowser)。二进制不开源，禁止再分发，请从官方渠道下载 |
| `clearcote` | [Clearcote](https://github.com/clearcotelabs/clearcote-browser)，开源（BSD-3），不限并发 |
| `chromium` | 未改版的 Chromium、Chrome、Edge、Brave。**不能改指纹**，网站看到的是本机真实指纹 |

描述文件在 [mux/kernel/builtin](../mux/kernel/builtin)。

## 自动识别

添加内核时不选类型，会先看目录名，再看程序文件里有没有改指纹的功能（描述文件里的 `fingerprint.marker`）。认不出的一律按 `chromium` 处理，也就是不能改指纹；认错了可以在「内核管理」里改。

类型说能改指纹、程序里却没有这个功能时（例如以前把原版 Chrome 存成了 `fingerprint_chromium`），实例照常启动、参数不变，但内核管理、实例编辑页和启动后的提醒都会写明「没有改指纹」，内核管理里可以一键改成通用 Chromium。

## 能力检测

新增、导入或下载内核后，程序会用临时用户目录在后台启动它一次（约 3 秒，无窗口），检测能不能接管、写 Cookie、加载插件、种子是否生效等。结果按版本保存；内核升级后，下次启动实例时会在后台重新检测一次。检测到一半时程序被强行结束，留下的浏览器在下次启动时关掉：临时目录的名字里有标记，只认自己这份数据的。「内核管理」里可以手动重新检测，也可以在命令行运行：

```bash
go run ./mux/cmd/kernelcheck -kernel clearcote -dir <内核目录>
```

已知不支持的功能会提前回退或说明原因。例如 Cloak 146 不能在运行中加载插件，静默启动会直接改用普通启动。

## 添加自己的内核

在数据目录下新建 `data/kernels/<目录名>/kernel.json`，重启程序后就能在「内核管理」里选到：

```json
{
  "id": "thorium",
  "name": "Thorium",
  "description": "显示在内核类型下面的说明",
  "executable": { "linux": ["thorium"], "windows": ["thorium.exe"] },
  "detect": { "dirName": "^thorium" },
  "version": { "command": true },
  "fingerprint": { "mode": "none" }
}
```

描述文件只能放在本机目录里，不能通过 API 或 MCP 添加，因为它决定了要运行哪个程序。

| 字段 | 说明 |
| --- | --- |
| `id`、`name` | 必填。`id` 保存在数据库里，定下来就不要改 |
| `aliases` | 其他写法 |
| `executable` | 必填，按系统列出程序名，可以带子路径 |
| `detect.dirName` | 目录名符合这个正则时自动识别为该内核 |
| `version` | `dirName`：从目录名取版本，正则的第一个分组是版本号；`manifest`：读 `manifest.json` 或 `<版本>.manifest`；`command`：运行 `--version`（Windows 上不使用）。都取不到时，用程序旁边以版本号命名的目录 |
| `env` | 允许设置的环境变量前缀，例如 `["THORIUM_"]` |
| `fingerprint.mode` | `rules`：按 `args` 处理；`none`：不能改指纹 |
| `fingerprint.seed` | 自动生成种子的范围，例如 `{"min": 10000, "max": 99999}` |
| `fingerprint.args` | 参数规则，见下 |
| `fingerprint.marker` | 改过指纹的程序文件里必有的一段文字，用来确认类型没有选错，例如 `fingerprint-platform`。不写时以能力检测的「指纹种子」为准 |
| `fingerprint.expect` | 检测页的期望值取自哪些参数 |
| `adapter` | 适配器程序，见下 |

参数规则：实例里保存的是统一写法（与 fingerprint-chromium 相同），启动时按规则转换。没有写明的参数原样传递，并在能力表里标为「未验证」；只有 `--disable-non-proxied-udp` 会默认换成 Chromium 的标准写法 `--webrtc-ip-handling-policy=disable_non_proxied_udp`。

WebRTC 默认会绕过代理直连，暴露真实 IP。所以不管哪种内核，走代理的实例启动时都用 `--webrtc-ip-handling-policy=disable_non_proxied_udp`。实例里选了别的 WebRTC 策略（「仅公网接口」「公网+私网接口」、`default` 等）也会换成它：这些策略都会绕过代理，网站能拿到本机 IP。只有直连的实例按自己选的策略执行。

```json
{ "name": "--fingerprint-touch-points", "label": "触控点", "action": "rename", "to": "--fingerprint-max-touch-points" }
```

| `action` | 含义 |
| --- | --- |
| `keep`（默认） | 支持，原样传递 |
| `rename` | 支持，但名字不同。`to` 带 `=` 时连取值一起替换 |
| `drop` | 不支持，不传 |
| `ignored` | 不支持，但仍然传。只用于保持已有实例的命令行不变 |

## 非 Chromium 内核

主程序通过调试端口用 CDP 控制浏览器。Firefox 等内核不会 CDP，要配一个适配器程序，由它启动真正的浏览器并翻译指令：

```json
{ "id": "myfox", "name": "MyFox", "protocol": "juggler",
  "executable": { "linux": ["firefox"] }, "adapter": { "linux": "adapter" },
  "fingerprint": { "mode": "rules", "args": [] } }
```

适配器会收到和 Chromium 一样的命令行，需要做到：

1. 从环境变量 `BROWSERMUX_KERNEL_EXECUTABLE` 取得浏览器路径，自己处理 `--user-data-dir`、`--proxy-server` 等参数。
2. 在 `--remote-debugging-port` 指定的端口上应答 `/json/version`、`/json`、`/json/list`，以及 [capability.go](../mux/kernel/capability.go) 里列出的 CDP 方法。不支持的方法返回 `'方法名' wasn't found`，对应功能会自动停用。
3. 收到 `Browser.close` 后关闭浏览器并退出。

做到这些，启动、停止、Cookie、重启后找回实例都能正常工作。自动化脚本和 MCP 页面操作通过 Playwright 连接，需要的 CDP 多得多，适配器不一定能支持。最小实现可以参考测试用的 [fake.go](../mux/kernel/kerneltest/fake.go)。

## 合并上游时

`go test ./mux/guard` 会列出上游新用到的 CDP 方法、启动参数和启动浏览器的位置。它们可能只对某种内核有效，合并时却不会冲突，所以要逐个写明各内核怎么处理，测试才会通过。
