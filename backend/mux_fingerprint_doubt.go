package backend

import (
	"fmt"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/mux/kernel"
)

// 本文件处理“类型说能改指纹，实际可能没改”的内核，例如以前加的原版 Chrome 都存成了 fingerprint-chromium。
//
// 不自动改类型，也不去掉已有实例的参数：判断万一有误，真的改版内核不能因此失去指纹。
// 但凡是显示指纹是否生效的地方，都要说明原因，不能当成已经改了。

// muxFingerprintDoubt 说明为什么不能认为这个内核改了指纹。没有疑问，或内核类型本来就写明不能改时返回空串。
// unsupported 为 true 表示已经确认没有改；为 false 表示还没有结论，两者不能混为一谈。
func (a *App) muxFingerprintDoubt(spec *kernel.Spec, core BrowserCore) (note string, unsupported bool) {
	if spec == nil || spec.Fingerprint.Mode == kernel.FingerprintNone {
		return "", false
	}
	exe, err := a.browserMgr.ResolveCoreExecutable(core)
	if err != nil {
		return "", false // 程序都找不到，另有提示
	}
	evidence := spec.Evidence(exe)
	// 检测结果按版本号共用，原版和改版的版本号可能相同，所以程序里没有这个功能时不看检测结果。
	if evidence == kernel.EvidenceMissing {
		return fmt.Sprintf("这个内核没有改指纹，网站看到的是本机真实指纹：类型选的是 %s，但程序里没有改指纹的功能。请在「内核管理」里改类型，或换成真正的 %s", spec.Name, spec.Name), true
	}
	seed := a.mux.capabilities.Status(spec.ID, a.muxCoreIdentity(core), kernel.CapSeed)
	switch {
	case seed == kernel.StatusUnsupported:
		return "这个内核没有改指纹，网站看到的是本机真实指纹：检测时换了指纹种子，指纹没有变化。请在「内核管理」里改类型，或重新检测", true
	case evidence == kernel.EvidenceFound || seed == kernel.StatusSupported:
		return "", false
	default:
		return "还没有确认这个内核能改指纹，网站看到的可能是本机真实指纹。请先在「内核管理」里检测", false
	}
}

// muxFingerprintNote 返回内核管理里显示的提示，以及类型选错时应当改成的类型。
func (a *App) muxFingerprintNote(core BrowserCore) (note, suggest string) {
	spec := browser.KernelForCore(core)
	if spec == nil {
		return "", ""
	}
	if spec.Fingerprint.Mode == kernel.FingerprintNone {
		return "不能改指纹，网站看到的是本机真实指纹", ""
	}
	switch note, unsupported := a.muxFingerprintDoubt(spec, core); {
	case unsupported:
		return "没有改指纹，网站看到的是本机真实指纹", kernel.GenericChromium
	case note != "":
		return "还没有确认能改指纹，请先检测", ""
	}
	return "", ""
}

// muxAddFingerprintDoubt 把疑问写进“版本适配矩阵”，确认没有改指纹时逐条标明哪些参数不会生效。
// 只改显示，不改实际传给内核的参数。
func muxAddFingerprintDoubt(report *BrowserFingerprintCapabilityReport, note string, unsupported bool) {
	if note == "" {
		return
	}
	report.Warnings = append([]string{note}, report.Warnings...)
	generic, ok := kernel.Default().Get(kernel.GenericChromium)
	if !unsupported || !ok {
		return
	}
	for index := range report.Rows {
		row := &report.Rows[index]
		arg := row.RuntimeArg
		if arg == "" {
			arg = row.InputArg
		}
		if key := kernel.ArgKey(arg); key != "" && !generic.EffectiveRule(key).Supported() {
			row.Status, row.Action, row.Note = "not_effective", "不会生效", "内核没有改指纹的功能"
		}
	}
}
