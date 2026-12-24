#!/usr/bin/env bash
# 把上游 Ant Browser 的 master 合并到当前分支。有冲突时停下，由人处理后再提交。
set -euo pipefail
cd "$(dirname "$0")/.."

UPSTREAM_URL="${UPSTREAM_URL:-https://github.com/black-ant/Ant-Browser.git}"

if [[ -n "$(git status --porcelain)" ]]; then
  echo "工作区有未提交的改动，先提交或暂存。" >&2
  exit 1
fi

git remote get-url upstream >/dev/null 2>&1 || git remote add upstream "$UPSTREAM_URL"
# 不拉上游标签：标签会触发发布流程，也会和本项目的版本混在一起。
git fetch --no-tags upstream master

if git merge-base --is-ancestor upstream/master HEAD; then
  echo "已是最新，没有需要合并的提交。"
  exit 0
fi
git --no-pager log --oneline HEAD..upstream/master

# README 保留自己的；wails.json 取上游内容（版本号每次都变），再换回自己的名称。
git config merge.ours.driver true
git config merge.mux-wails.driver 'cp %B %A && sh scripts/brand-wails.sh %A'

# 前端绑定是自动生成的，合并时先保留自己的，再重新生成，不需要手工解冲突。
WAILS="$(command -v wails || true)"
[[ -n "$WAILS" ]] || WAILS="$(go env GOPATH)/bin/wails"
if [[ ! -x "$WAILS" ]]; then
  echo "没有找到 wails，无法重新生成前端绑定。先运行：go install github.com/wailsapp/wails/v2/cmd/wails@$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2)" >&2
  exit 1
fi

git merge --no-ff --no-edit -m "merge: 同步上游 black-ant/Ant-Browser master（$(git show upstream/master:wails.json | sed -n 's/.*"productVersion": "\(.*\)".*/\1/p')）" upstream/master

"$WAILS" generate module
# 生成时会顺带改写 wailsjs/runtime，那部分跟随上游。
git checkout -- frontend/src/wailsjs/runtime
if ! git diff --quiet -- frontend/src/wailsjs/go; then
  git add frontend/src/wailsjs/go
  git commit -q --amend --no-edit
fi

echo "合并完成。推送前运行："
echo "  go test ./mux/...                      上游有没有引入只对某种内核有效的依赖"
echo "  scripts/check-upstream-footprint.sh    我们对上游文件的改动有没有变多"
echo "  go test ./backend/...                  完整测试"
