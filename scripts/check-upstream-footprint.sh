#!/usr/bin/env bash
# 检查我们改了多少上游源码。改得越多，以后合并越容易冲突。
#   scripts/check-upstream-footprint.sh            超出记录就失败
#   scripts/check-upstream-footprint.sh --update   确认改动必要后，更新记录
set -euo pipefail
cd "$(dirname "$0")/.."

RECORD=mux/guard/footprint.txt
UPSTREAM_REF="${UPSTREAM_REF:-upstream/master}"
base="$(git merge-base HEAD "$UPSTREAM_REF")"

# 只看上游已有的源码；测试、文档和自动生成的绑定不算。
current="$(git diff --no-renames --diff-filter=MD --numstat "$base" -- \
    '*.go' '*.ts' '*.tsx' '*.cjs' ':!*_test.go' ':!*.test.cjs' ':!frontend/src/wailsjs' |
  awk '{print $1 + $2, $3}' | LC_ALL=C sort -k2)"

if [[ "${1:-}" == "--update" ]]; then
  printf '%s\n' "$current" >"$RECORD"
fi

awk '
  NR == FNR { limit[$2] = $1; next }
  $2 == "" { next }
  { files++; lines += $1 }
  !($2 in limit)  { printf "新改动了上游文件 %s（%d 行）\n", $2, $1; bad = 1; next }
  $1 > limit[$2]  { printf "%s 的改动从 %d 行增加到 %d 行\n", $2, limit[$2], $1; bad = 1 }
  END {
    printf "共改动 %d 个上游源码文件，%d 行。\n", files, lines
    if (bad) {
      print "请把代码移到自己的文件里，上游文件只留一行调用。确实需要改时，运行 scripts/check-upstream-footprint.sh --update 并一起提交。"
      exit 1
    }
  }' "$RECORD" <(printf '%s\n' "$current")
