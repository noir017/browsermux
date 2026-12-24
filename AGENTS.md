# Project Agent Instructions

<!-- ant-ready-start-skills:start -->

## Shared Local Skills

Use the shared local skills below when the task matches their scope:

- `page-style-linear-flow`: `D:\code\open_source\ant-ready-start\skills\page-style-linear-flow\SKILL.md`
- `ui-ux-pro-max`: `D:\code\open_source\ant-ready-start\skills\ui-ux-pro-max\SKILL.md`
- `frontend-skill`: `D:\code\open_source\ant-ready-start\skills\frontend-skill\SKILL.md`
- `create-plan`: `D:\code\open_source\ant-ready-start\skills\create-plan\SKILL.md`
- `create-plan-doc`: `D:\code\open_source\ant-ready-start\skills\create-plan-doc\SKILL.md`

Apply it for frontend page design or refactors involving pages, admin panels, forms, tables, dashboards, detail views, wizards, modal/drawer placement, or multi-step flows.

Apply `ui-ux-pro-max` for broader UI/UX design work involving visual direction, design-system shaping, palette and typography selection, component styling, landing pages, dashboards, and cross-stack interface generation when linear-flow rules alone are not enough.

Apply `frontend-skill` when the task needs stronger frontend art direction, visual hierarchy, landing-page composition, sparse premium layouts, image-led sections, or restrained motion design.

Apply `create-plan` when the user explicitly asks for a plan, task breakdown, implementation roadmap, rollout outline, or a step-by-step execution plan before coding.

Apply `create-plan-doc` when the user explicitly asks for a plan that should also be saved into the repository as a markdown document under `docs/plan`.

Core expectations:

- Keep each page focused on one primary responsibility.
- Do not mix operational tables and submit forms on the same screen.
- Use modal/drawer for short low-risk forms; use a dedicated page or wizard for complex flows.
- Remove filler copy, repeated headings, decorative cards, and meaningless whitespace.
- Keep the next action obvious and preserve predictable back/cancel/save behavior.
- 代理连接必须遵守两套连接栈规则，详见 `docs/proxy-connector-stacks.md`：`browser.default_connector_type=xray` 表示 Xray + sing-box 组合栈，Xray 负责 vmess/vless/trojan/shadowsocks/链式代理等，sing-box 负责 hysteria2/tuic/anytls 等协议；`browser.default_connector_type=mihomo` 表示独立 Mihomo 栈。实例启动、测速、真实连通性、IP 健康、预热和代理下载都必须按当前连接栈执行，不允许在 `xray` 组合栈和 `mihomo` 栈之间自动混用；不要把 sing-box 协议误判成“xray 不支持”。
- For detailed UI checks, selectively read `D:\code\open_source\ant-ready-start\skills\page-style-linear-flow\references\checklist.md`.

These shared skill instructions supplement project-specific rules in this `AGENTS.md`; keep more specific project rules authoritative for this repository.

<!-- ant-ready-start-skills:end -->

## BrowserMux 约定

本仓库基于 black-ant/Ant-Browser 独立维护，并持续合并上游，改动时尽量减小冲突面：

- 新功能放新文件、新目录，少改上游已有文件；必须改时只留调用点。`scripts/check-upstream-footprint.sh` 限制改动量，确实要增加时加 `--update`。
- 内核差异只写在 `mux/kernel`（描述文件和检测），不要在别处判断具体是哪种内核；功能是否可用看能力记录。`mux/kernel` 不引用本仓库的其他包。规则见 `docs/kernels.md`。
- 网页管理页在 `mux/webui`，靠注入脚本复用桌面版前端，不要为网页单独改前端页面。升级 Wails 后先跑 `go test ./mux/webui/...`。
- 接管底层函数（读版本、找程序、启动进程），不要给每个调用它们的功能打补丁：上游以后新增的功能也会调用这些函数。
- 改了内核相关代码，用真实内核跑一遍 `TestRealKernels`（用法写在测试的注释里）。
- 不改 `ant-chrome`（Go 模块名、程序名）、数据目录名 `Ant Browser` / `ant-browser`、`X-Ant-Api-Key` 和 `ant_*` 工具名，它们是标识，不是展示名。展示名一律用 BrowserMux。
- 数据库迁移写在 `backend/internal/database/migrations_mux.go`，编号从 10001 起；`sqlite.go` 里的迁移只随上游合并变化。
- 自己的改动记在 `CHANGELOG.browsermux.md`，不动 `CHANGELOG.md`。
- 同步上游用 `scripts/sync-upstream.sh`，不要推送上游的标签（会触发发布流程）。
- 项目沿用 PolyForm Noncommercial 许可证，合并前留意上游的 `LICENSE` 有没有变化。
