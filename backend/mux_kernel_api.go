package backend

import (
	"context"
	"fmt"
	"os"
	goruntime "runtime"
	"strings"
	"time"

	"ant-chrome/backend/internal/browser"
	"ant-chrome/backend/internal/logger"
	"ant-chrome/mux/kernel"
	"ant-chrome/mux/kernel/check"
)

const muxKernelCheckTimeout = 90 * time.Second

// BrowserCoreBackendOption 是一种可选的内核类型。
type BrowserCoreBackendOption struct {
	Value       string   `json:"value"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Homepage    string   `json:"homepage"`
	Env         []string `json:"env"`
	EnvExample  []string `json:"envExample"`
	Builtin     bool     `json:"builtin"`
}

// BrowserCoreCapabilities 是一个内核的能力检测结果。
type BrowserCoreCapabilities struct {
	CoreId    string                    `json:"coreId"`
	Kernel    string                    `json:"kernel"`
	Version   string                    `json:"version"`
	Checked   bool                      `json:"checked"`
	CheckedAt string                    `json:"checkedAt"`
	Results   []BrowserCoreCapabilityOf `json:"results"`
	// FingerprintNote 不为空表示使用这个内核的实例没有改指纹，或者还不能确认。
	FingerprintNote string `json:"fingerprintNote"`
	// SuggestKernel 不为空表示类型选错了，应当改成它。
	SuggestKernel string `json:"suggestKernel"`
}

// BrowserCoreCapabilityOf 是单项能力的结果，status 取值见 kernel.Status。
type BrowserCoreCapabilityOf struct {
	Id     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// BrowserCoreBackendOptions 返回可选的内核类型，包括用户自己添加的。
func (a *App) BrowserCoreBackendOptions() []BrowserCoreBackendOption {
	specs := kernel.Default().List()
	options := make([]BrowserCoreBackendOption, 0, len(specs))
	for _, spec := range specs {
		options = append(options, BrowserCoreBackendOption{
			Value: spec.ID, Label: spec.Name, Description: spec.Description, Homepage: spec.Homepage,
			Env: append([]string{}, spec.Env...), EnvExample: append([]string{}, spec.EnvExample...), Builtin: spec.Builtin,
		})
	}
	return options
}

// BrowserCoreValidateForBackend 按指定的内核类型校验目录。
func (a *App) BrowserCoreValidateForBackend(corePath string, coreBackend string) BrowserCoreValidateResult {
	if a == nil || a.browserMgr == nil {
		return BrowserCoreValidateResult{Valid: false, Message: "browser manager is nil"}
	}
	return a.browserMgr.ValidateCorePathForBackend(corePath, coreBackend)
}

// BrowserCoreCapabilityList 返回所有内核已有的检测结果，不会启动浏览器。
func (a *App) BrowserCoreCapabilityList() []BrowserCoreCapabilities {
	if a == nil || a.browserMgr == nil {
		return []BrowserCoreCapabilities{}
	}
	cores := a.browserMgr.ListCores()
	list := make([]BrowserCoreCapabilities, 0, len(cores))
	for _, core := range cores {
		report, _ := a.mux.capabilities.Report(core.CoreBackend, a.muxCoreIdentity(core))
		list = append(list, a.muxCapabilitiesOf(core, report))
	}
	return list
}

// BrowserCoreCheck 立即启动一次内核，检测它支持哪些能力。使用临时用户目录，不影响任何实例。
func (a *App) BrowserCoreCheck(coreId string) (BrowserCoreCapabilities, error) {
	if a == nil || a.browserMgr == nil {
		return BrowserCoreCapabilities{}, fmt.Errorf("浏览器管理器未初始化")
	}
	core, ok := a.browserMgr.GetCore(coreId)
	if !ok {
		return BrowserCoreCapabilities{}, fmt.Errorf("内核不存在: %s", coreId)
	}
	ctx, cancel := context.WithTimeout(context.Background(), muxKernelCheckTimeout)
	defer cancel()
	report, err := a.muxCheckCore(ctx, core)
	if err != nil {
		return BrowserCoreCapabilities{}, fmt.Errorf("检测内核失败：%w", err)
	}
	return a.muxCapabilitiesOf(core, report), nil
}

func (a *App) muxCheckCore(ctx context.Context, core BrowserCore) (kernel.Report, error) {
	a.mux.checkMu.Lock()
	defer a.mux.checkMu.Unlock()

	spec := browser.KernelForCore(core)
	if spec == nil {
		return kernel.Report{}, fmt.Errorf("%s", muxMissingKernel(core))
	}
	exe, err := a.browserMgr.ResolveCoreExecutable(core)
	if err != nil {
		return kernel.Report{}, err
	}
	report, err := check.Run(ctx, check.Options{
		Spec: spec, Executable: exe, Version: a.muxCoreIdentity(core), Env: core.CoreEnv, ExtraArgs: a.muxHostArgs(), Owner: a.muxCheckOwner(),
	})
	if err != nil {
		return report, err
	}
	logger.New("Kernel").Info("内核检测完成",
		logger.F("core_id", core.CoreId),
		logger.F("kernel", report.Kernel),
		logger.F("version", report.Version),
		logger.F("unsupported", report.UnsupportedLabels()),
	)
	return report, a.mux.capabilities.Save(report)
}

// muxHostArgs 返回当前机器启动浏览器必须带的参数。只挑与环境有关的，实例自己的参数不参与检测。
func (a *App) muxHostArgs() []string {
	var args []string
	if goruntime.GOOS == "linux" && os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}
	if a.config == nil {
		return args
	}
	for _, arg := range a.config.Browser.DefaultLaunchArgs {
		switch kernel.ArgKey(arg) {
		case "--no-sandbox", "--disable-setuid-sandbox", "--disable-gpu", "--disable-dev-shm-usage", "--ozone-platform":
			args = append(args, strings.TrimSpace(arg))
		}
	}
	return args
}

// muxCheckNewCore 在新增、导入或下载内核后自动检测一次。同一版本已经检测过就不再重复。
func (a *App) muxCheckNewCore(core BrowserCore) {
	if !a.startupReady.Load() {
		// 启动阶段扫描到的内核不自动检测，避免拖慢启动；用户可以在内核管理里手动检测。
		return
	}
	if _, err := a.browserMgr.ResolveCoreExecutable(core); err != nil {
		return
	}
	if report, ok := a.mux.capabilities.Report(core.CoreBackend, a.muxCoreIdentity(core)); ok && !report.CheckedAt.IsZero() {
		return
	}
	err := a.startBackgroundTask(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, muxKernelCheckTimeout)
		defer cancel()
		if _, err := a.muxCheckCore(ctx, core); err != nil {
			logger.New("Kernel").Warn("内核检测失败", logger.F("core_id", core.CoreId), logger.F("error", err.Error()))
		}
	})
	if err != nil {
		logger.New("Kernel").Warn("内核检测没有执行", logger.F("core_id", core.CoreId), logger.F("error", err.Error()))
	}
}

// muxCheckUpgradedCore 在实例启动后补测没有检测过的版本：系统 Chrome 自动更新、内核自己下载新版时不会经过保存内核。
// 放在启动成功之后，不拖慢启动。检测失败不会留下记录，所以每个版本只试一次，避免每次启动都多开浏览器。
func (a *App) muxCheckUpgradedCore(core BrowserCore) {
	if !a.startupReady.Load() {
		return
	}
	if _, tried := a.mux.checkedOnStart.LoadOrStore(core.CoreBackend+"@"+a.muxCoreIdentity(core), true); !tried {
		a.muxCheckNewCore(core)
	}
}

func (a *App) muxCapabilitiesOf(core BrowserCore, report kernel.Report) BrowserCoreCapabilities {
	result := BrowserCoreCapabilities{CoreId: core.CoreId, Kernel: core.CoreBackend, Version: report.Version, Checked: !report.CheckedAt.IsZero()}
	// 识别不出版本号时，记录用的是文件特征，显示时换成浏览器自己报告的版本。
	if _, version, ok := strings.Cut(report.Browser, "/"); ok && kernel.IsFileIdentity(report.Version) {
		result.Version = version
	}
	if result.Checked {
		result.CheckedAt = report.CheckedAt.Format(time.RFC3339)
	}
	for _, row := range report.Summary() {
		result.Results = append(result.Results, BrowserCoreCapabilityOf{
			Id: string(row.ID), Label: row.Label, Status: string(row.Status), Detail: row.Detail,
		})
	}
	result.FingerprintNote, result.SuggestKernel = a.muxFingerprintNote(core)
	return result
}
