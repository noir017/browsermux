// kernelcheck 检测一个内核目录支持哪些能力。
//
//	go run ./mux/cmd/kernelcheck -dir <内核目录> [-kernel cloak] [-kernels <自定义内核目录>] [-json] [-- 额外启动参数]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"ant-chrome/mux/kernel"
	"ant-chrome/mux/kernel/check"
)

func main() {
	dir := flag.String("dir", "", "内核目录")
	id := flag.String("kernel", "", "内核类型，不填时按目录名识别")
	userDir := flag.String("kernels", "", "自定义内核描述文件目录")
	asJSON := flag.Bool("json", false, "输出 JSON")
	require := flag.String("require", "", "必须支持的能力，逗号分隔；缺少任何一项就返回非零")
	flag.Parse()
	if err := run(*dir, *id, *userDir, *require, *asJSON, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run(dir, id, userDir, require string, asJSON bool, extra []string) error {
	registry := kernel.NewRegistry()
	if userDir != "" {
		for _, err := range registry.LoadDir(userDir) {
			return err
		}
	}
	spec, ok := registry.Detect(dir)
	if id != "" {
		spec, ok = registry.Get(id)
	}
	if !ok {
		return fmt.Errorf("认不出内核类型，请用 -kernel 指定")
	}
	exe, _, ok := spec.FindExecutable(dir)
	if !ok {
		return fmt.Errorf("%s 里没有找到 %s 的可执行文件（候选：%s）", dir, spec.Name, strings.Join(spec.Candidates(), ", "))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	started := time.Now()
	report, err := check.Run(ctx, check.Options{Spec: spec, Executable: exe, Version: spec.DetectVersion(dir), ExtraArgs: extra})
	if err != nil {
		return err
	}
	if asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			return err
		}
	} else {
		fmt.Printf("%s %s（%.1f 秒）\n", spec.Name, report.Version, time.Since(started).Seconds())
		for _, row := range report.Summary() {
			fmt.Printf("  %-12s %-15s %s\n", row.Status, row.ID, row.Detail)
		}
	}
	for _, name := range strings.Split(require, ",") {
		if name = strings.TrimSpace(name); name != "" && report.Results[kernel.Capability(name)].Status != kernel.StatusSupported {
			return fmt.Errorf("%s 不支持必需的能力 %s", spec.Name, name)
		}
	}
	return nil
}
