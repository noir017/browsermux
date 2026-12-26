package backend

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/kernel"
)

// 本文件把主程序的启动流程和指纹界面接到内核层（mux/kernel）。
// fingerprint-chromium 完全走上游逻辑，这里只处理其他内核。

const (
	muxKernelDir       = "data/kernels"
	muxCapabilityStore = "data/kernels/capabilities.json"
)

func muxMissingKernel(core BrowserCore) string {
	return fmt.Sprintf("缺少内核类型 %s 的描述文件", core.CoreBackend)
}

// muxInitKernels 加载用户自己添加的内核描述，必须在读取内核列表之前执行。
func (a *App) muxInitKernels() {
	log := logger.New("Kernel")
	for _, err := range kernel.Default().LoadDir(a.resolveAppPath(muxKernelDir)) {
		log.Error("内核描述文件无效，已跳过", logger.F("error", err.Error()))
	}
	store, err := kernel.OpenStore(a.resolveAppPath(muxCapabilityStore))
	if err != nil {
		log.Warn("读取内核能力记录失败", logger.F("error", err.Error()))
	}
	a.mux.capabilities = store
	a.browserMgr.OnCoreSaved = a.muxCheckNewCore
}

// muxCoreIdentity 返回能力记录使用的版本标识。识别不出版本号时用文件特征代替，保证换了程序就重新检测。
func (a *App) muxCoreIdentity(core BrowserCore) string {
	if version := a.browserMgr.GetChromeVersion(core.CorePath); version != "" {
		return version
	}
	exe, err := a.browserMgr.ResolveCoreExecutable(core)
	if err != nil {
		return ""
	}
	return kernel.FileIdentity(exe)
}

// muxStartWithPlan 在启动前把 Chromium 写法的启动计划换成实际内核要用的。
func (a *App) muxStartWithPlan(input browserStartInput, plan *browserStartPlan) (*BrowserProfile, error) {
	profile := plan.profile
	core, _ := a.browserMgr.ResolveProfileCore(profile)
	spec := browser.KernelForCore(core)
	if spec == nil {
		return profile, errors.New("实例启动失败：" + muxMissingKernel(core))
	}

	identity := ""
	if input.Silent {
		identity = a.muxCoreIdentity(core)
		if a.mux.capabilities.Unsupported(spec.ID, identity, kernel.CapExtensions) {
			err := fmt.Errorf("%w：%s %s 不能在运行中加载插件", errSilentLaunchUnsupported, spec.Name, identity)
			profile.LastError = err.Error()
			return profile, err
		}
	}

	launch, err := a.muxPrepareLaunch(spec, core, plan.chromeBinaryPath, plan.args)
	if err != nil {
		err = fmt.Errorf("实例启动失败：%w", err)
		profile.LastError = err.Error()
		return profile, err
	}
	plan.chromeBinaryPath, plan.args, plan.processEnv = launch.Path, launch.Args, launch.Env
	doubt, _ := a.muxFingerprintDoubt(spec, core)
	plan.extensionWarning = joinBrowserStartWarnings(plan.extensionWarning, doubt)

	profile, err = a.startBrowserProfileWithPlan(input, plan)
	if err == nil {
		a.muxCheckUpgradedCore(core)
	}
	if input.Silent && errors.Is(err, errSilentLaunchUnsupported) {
		// 记下来，下次不用再启动失败一次才回退。
		if saveErr := a.mux.capabilities.Observe(spec.ID, identity, kernel.CapExtensions, kernel.Result{
			Status: kernel.StatusUnsupported, Detail: err.Error(),
		}); saveErr != nil {
			logger.New("Kernel").Warn("保存内核能力记录失败", logger.F("error", saveErr.Error()))
		}
	}
	return profile, err
}

func (a *App) muxPrepareLaunch(spec *kernel.Spec, core BrowserCore, exe string, args []string) (kernel.Launch, error) {
	if _, rejected := spec.SanitizeEnv(core.CoreEnv); len(rejected) > 0 {
		logger.New("Kernel").Warn("忽略内核环境变量：不在该内核允许的前缀内",
			logger.F("core_id", core.CoreId),
			logger.F("kernel", spec.ID),
			logger.F("rejected", rejected),
			logger.F("allowed_prefixes", spec.Env),
		)
	}
	return spec.PrepareLaunch(exe, args, core.CoreEnv)
}

// muxStartBrowserWindow 处理调试端口还没就绪时的“再开一个窗口”：再次运行浏览器程序，由已有进程接手。
func (a *App) muxStartBrowserWindow(profile *BrowserProfile, exe string, args []string) (*exec.Cmd, error) {
	core, _ := a.browserMgr.ResolveProfileCore(profile)
	spec := browser.KernelForCore(core)
	if spec == nil {
		return nil, errors.New(muxMissingKernel(core))
	}
	if len(spec.Adapter) > 0 {
		return nil, fmt.Errorf("%s 实例还没有就绪，请稍后再试", spec.Name)
	}
	launch, err := a.muxPrepareLaunch(spec, core, exe, args)
	if err != nil {
		return nil, err
	}
	if launch.Env == nil {
		return startBrowserWindowProcess(launch.Path, launch.Args)
	}
	cmd := exec.Command(launch.Path, launch.Args...)
	cmd.Dir = filepath.Dir(launch.Path)
	cmd.Env = launch.Env
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// muxFingerprintReport 按描述文件生成“版本适配矩阵”，同时决定实际下发的指纹参数。
func (a *App) muxFingerprintReport(profileId string, core BrowserCore, found bool, args []string) (BrowserFingerprintCapabilityReport, bool) {
	if !found {
		return BrowserFingerprintCapabilityReport{}, false
	}
	spec := browser.KernelForCore(core)
	doubt, unsupported := a.muxFingerprintDoubt(spec, core)
	if spec != nil && spec.Upstream() && doubt == "" {
		return BrowserFingerprintCapabilityReport{}, false
	}
	args = normalizeNonEmptyStrings(args)
	report := BrowserFingerprintCapabilityReport{
		ProfileId: profileId, CoreId: core.CoreId, CoreName: core.CoreName, VersionStatus: "unknown",
		RawArgs: args, LaunchArgs: args, Rows: []BrowserFingerprintCapabilityRow{}, Warnings: []string{},
	}
	if spec == nil {
		report.Warnings = append(report.Warnings, muxMissingKernel(core))
		return report, true
	}
	report.ChromeVersion = a.browserMgr.GetChromeVersion(core.CorePath)
	report.ChromeMajor = parseChromeMajor(report.ChromeVersion)
	if spec.Upstream() {
		plan := buildBrowserFingerprintLaunchPlan(profileId, args, report.ChromeVersion)
		report.VersionStatus = fingerprintVersionStatus(report.ChromeVersion)
		report.LaunchArgs, report.Rows, report.Warnings = plan.launchArgs, plan.rows, plan.warnings
		muxAddFingerprintDoubt(&report, doubt, unsupported)
		return report, true
	}
	if report.ChromeMajor > 0 {
		report.VersionStatus = spec.ID
	}
	plan := spec.PlanFingerprint(args, report.ChromeVersion, browserFingerprintSeedForProfileID(profileId), profileId != "")
	report.LaunchArgs = append([]string{}, plan.Args...)
	for _, row := range plan.Rows {
		report.Rows = append(report.Rows, BrowserFingerprintCapabilityRow(row))
	}
	report.Warnings = append(report.Warnings, plan.Warnings...)
	muxAddFingerprintDoubt(&report, doubt, unsupported)
	return report, true
}

// muxCapabilityTable 把上游的“内核能力表”换成当前内核的结论。
// 指纹面板也根据这张表提示哪些参数无效，所以不需要在界面里再判断内核类型。
func (a *App) muxCapabilityTable(table *BrowserFingerprintCapabilityTable, profileId, coreId string) bool {
	if a == nil || a.browserMgr == nil {
		return false
	}
	if coreId == "" && profileId != "" {
		a.browserMgr.Mutex.Lock()
		if profile := a.browserMgr.Profiles[profileId]; profile != nil {
			coreId = profile.CoreId
		}
		a.browserMgr.Mutex.Unlock()
	}
	core, ok := a.resolveBrowserCoreForFingerprintReport(coreId)
	if !ok {
		return false
	}
	spec := browser.KernelForCore(core)
	warnings := []string{}
	doubt, unsupported := a.muxFingerprintDoubt(spec, core)
	if doubt != "" {
		warnings = append(warnings, doubt)
	}
	if unsupported {
		spec, _ = kernel.Default().Get(kernel.GenericChromium)
	}
	if spec != nil && spec.Upstream() {
		return false
	}
	if spec == nil {
		*table = BrowserFingerprintCapabilityTable{
			SchemaVersion: table.SchemaVersion,
			Warnings:      []string{muxMissingKernel(core)},
		}
		return true
	}

	major := parseChromeMajor(a.browserMgr.GetChromeVersion(core.CorePath))
	label := spec.Name
	if major > 0 {
		label = fmt.Sprintf("%s %d", spec.Name, major)
	}
	version := BrowserFingerprintCapabilityVersion{Key: spec.ID, Label: label, Source: "描述文件"}
	groups := make([]BrowserFingerprintCapabilityGroup, 0, len(table.Groups)+1)
	listed := map[string]bool{}
	for _, group := range table.Groups {
		items := make([]BrowserFingerprintCapabilityItem, 0, len(group.Items))
		for _, item := range group.Items {
			key := kernel.ArgKey(item.Arg)
			listed[key] = true
			items = append(items, muxCapabilityItem(spec, key, item.Label, item.Sample))
		}
		group.Items = items
		groups = append(groups, group)
	}
	own := BrowserFingerprintCapabilityGroup{Key: spec.ID, Label: spec.Name + " 专用参数"}
	for _, rule := range spec.Fingerprint.Args {
		if rule.Supported() && !listed[rule.Name] {
			own.Items = append(own.Items, muxCapabilityItem(spec, rule.Name, rule.Label, rule.Name))
		}
	}
	if len(own.Items) > 0 {
		groups = append(groups, own)
	}
	*table = BrowserFingerprintCapabilityTable{
		SchemaVersion:     table.SchemaVersion,
		Notes:             append([]string{}, spec.Notes...),
		CurrentVersionKey: version.Key,
		CurrentMajor:      major,
		Versions:          []BrowserFingerprintCapabilityVersion{version},
		Groups:            groups,
		Warnings:          warnings,
	}
	return true
}

func muxCapabilityItem(spec *kernel.Spec, key, label, sample string) BrowserFingerprintCapabilityItem {
	rule := spec.EffectiveRule(key)
	item := BrowserFingerprintCapabilityItem{Arg: key, Label: label, Sample: sample, Note: rule.Hint}
	status := fingerprintSupportSupportedDocumented
	switch rule.Action {
	case kernel.ArgRename:
		status, item.RuntimeArg = fingerprintSupportConverted, rule.To
	case kernel.ArgDrop, kernel.ArgIgnored:
		status = fingerprintSupportUnsupportedDocumented
	default:
		if _, known := spec.Rule(key); !known {
			status = fingerprintSupportUnknown
		}
	}
	item.Support = map[string]string{spec.ID: status}
	return item
}

// muxFingerprintExpected 计算检测页的期望值。同一个参数在不同内核上可能一个有效、一个无效。
func (a *App) muxFingerprintExpected(profile *BrowserProfile, args []string) BrowserFingerprintExpectedInfo {
	expected := buildBrowserFingerprintExpected(args)
	if a == nil || a.browserMgr == nil || profile == nil {
		return expected
	}
	core, _ := a.browserMgr.ResolveProfileCore(profile)
	spec := browser.KernelForCore(core)
	if spec == nil || spec.Upstream() {
		return expected
	}
	args = normalizeBrowserLanguageArgs(args)
	for field, target := range map[string]*string{
		"language":      &expected.Language,
		"timezone":      &expected.Timezone,
		"deviceMemory":  &expected.DeviceMemory,
		"colorDepth":    &expected.ColorDepth,
		"touchPoints":   &expected.TouchPoints,
		"webglVendor":   &expected.WebGLVendor,
		"webglRenderer": &expected.WebGLRenderer,
	} {
		if value, defined := spec.ExpectedValue(field, args); defined {
			*target = value
		}
	}
	return expected
}
