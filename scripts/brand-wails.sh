#!/bin/sh
# 把 wails.json 里的上游名称换成本项目的，由 sync-upstream.sh 的合并驱动调用。
set -e
tmp="$1.brand"
sed -e 's/"Ant Browser"/"BrowserMux"/' \
    -e 's/"Ant Chrome Team"/"BrowserMux contributors"/' \
    -e 's/"companyName": "Ant Chrome"/"companyName": "BrowserMux"/' \
    -e 's/"email": "[^"]*"/"email": "noir017@users.noreply.github.com"/' "$1" >"$tmp"
mv "$tmp" "$1"
