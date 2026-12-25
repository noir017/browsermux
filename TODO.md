# TODO

只在 dev 分支维护；从 dev 摘提交给上游时排除本文件。

## P0

- [ ] `ant_instance_update` 不再清空 MCP 没暴露的字段：MCP 的实例配置不含 fingerprintArgs、launchArgs、restoreLastSession，下层 `Manager.Update` 整体赋值，调一次 update 这三项就被清空。改为这三项从旧配置继承（工具描述里「整体替换」的语义对其余字段不变）。另外实例配置没有 proxyMode，动态/本地代理模式的实例经 MCP update 会报错或被改成固定代理，一并处理。补「update 不丢字段」测试。出处：backend/internal/mcpserver/tools_instance.go:233-255，backend/internal/browser/profile_update.go:31-32,51

## P1

- [ ] 实例配置的对外输出统一不含代理凭据，只给协议名，做法对齐 `ant_proxy_list`；补对应测试。出处：backend/internal/mcpserver/tools_proxy.go:10-13
- [ ] 同步上游 1.9.4~1.9.8（落后 44 个提交），同时一次定下 fork 的迁移号：
  - 文本冲突在 CHANGELOG.md、config_defaults_test.go、database/sqlite.go、FingerprintPanel.tsx；core_lookup.go:149 因上游改了返回值数目要补一处。
  - dev 的 Cloak 内核字段迁移用的 34 已被上游 proxy_bind_error 占用。同步时一次定号（跟 #59 用 35，或改用 fork 独立号段），兼容已按旧号落库的库，并加「迁移号不重复」测试。
  - 带上 #59 的 44735a7（能力表按后端取版本）；wailsjs 重新生成；无头部署默认关闭上游新增的应用内更新。
  - 出处：`git merge-tree --write-tree dev upstream/master`，backend/internal/database/sqlite.go:401-409
- [ ] 启动实例时不再一直占着全局锁（`browserMgr.Mutex`）：现在一个实例启动慢，列表、停止其他实例都要等它，最长是 5 次 × 每次的等待时间。内核一启动就崩溃的情况已经改为马上报错，剩下的是“启动慢但没退出”。
  - 做法：加一把按实例 ID 的锁，启动和停止都先拿它、再拿全局锁；`startBrowserProfileWithPlan` 只在 `waitBrowserDebugPortStable` 等待期间放开全局锁，其余步骤不变。
  - 重新拿到全局锁后要按 ID 重新取实例：等待期间编辑实例会换掉内存里的对象；实例已经不在时结束浏览器并返回错误。原生模式允许控制时走同一段代码，它的收尾也要用新取到的对象。
  - 退出程序要等正在启动的实例先中止，再列出要关闭的浏览器，否则会漏掉刚启动的。
  - 先决条件：恢复快照、建快照、导入实例包现在只看 `Running`，靠全局锁保证没有实例正在启动。要先改用 `browserProfileHasRuntime`，否则可能删掉正在启动的浏览器的数据。
  - 验收：一个实例启动期间，列表和停止其他实例 1 秒内返回；同一实例并发启动仍只有一个进程；启动期间编辑、删除、退出程序各一个测试，并用 `-race` 跑。
  - 出处：backend/app_instance_start.go（startBrowserInstanceWithInput），backend/app_instance_start_execute.go，backend/app_snapshot_api.go，backend/app_profile_package_api.go
- [ ] dev 加测试 CI（push/PR 跑 go vet、go test ./...、automation runner 的 node 测试）：现在只有 publish 工作流，测试无人执行。可从 origin/ci/tests 的 test.yml 改起；根包 go:embed 要先有 frontend/dist，Linux 上需装 GTK/WebKit 依赖；TestVirtualGroupBindingStartChainWithBridgeMember 会执行 bin/xray.exe，在非 Windows 上跳过。出处：.github/workflows/，backend/app_virtual_group_binding_chain_test.go

## P2

- [ ] `ant_page_evaluate` 描述与实现对齐：描述称可传接收 arg 的箭头函数，runner 把字符串原样交给 page.evaluate，函数不会被调用。在 runner 里识别函数源码并调用，或把描述改成只收表达式。出处：backend/internal/mcpserver/tools_page.go:370，backend/internal/automation/assets/runner_page_session.cjs:359-368
- [ ] runtime 工具除 cdpUrl 外再返回按实例入口的相对路径 `/cdp/<profileId>`，文档里「单槽」的说明同步更新；不改 `CDPURL()`（`MCPURL()` 也在用）。出处：backend/internal/launchcode/server.go:271-277，docs/mcp-server.md
- [ ] 自动化脚本导入补 HTTP/MCP 入口（仅开启鉴权时暴露），复用现有 ImportText/Remote/Git 方法：无头部署现在只能经桌面 UI 导入。出处：backend/automation_script_import_entry.go:26-114
- [ ] `ant_instance_delete` 描述写明是进回收站（目录在启动时或手动清理回收站时才删），考虑加 purge 参数。出处：backend/internal/browser/profile_delete.go:12，backend/app_startup.go:211
- [ ] 自动化运行时在启动后后台预热，未就绪时返回可重试提示，而不是「该能力在当前运行环境不可用」。出处：backend/app_launchcode_page.go:198，backend/internal/mcpserver/result.go:59-60
- [ ] 文档：CHANGELOG.md:10 页面工具数改为 16 个并补快照编号、network、console；#59/#65 的变更日志改写到 docs/changelogs/<版本>.md；README 补 `/cdp/<实例>/` 入口；AGENTS.md:32 引用的 docs/proxy-connector-stacks.md 不存在（上游遗留）。
