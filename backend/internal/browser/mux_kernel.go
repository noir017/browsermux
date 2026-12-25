package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ant-chrome/backend/internal/config"
	"ant-chrome/backend/internal/fsutil"
	"ant-chrome/mux/kernel"
)

// 本文件把上游的内核读取函数接到内核层（mux/kernel）。
//
// 约定：接管的是“读版本、找程序、校验目录”这类底层函数，不是调用它们的功能。
// 上游新加的功能只要还调用这些函数，就会自动按实际内核处理。
// fingerprint-chromium 不接管，完全沿用上游逻辑。

// kernelByPath 返回内核目录对应的描述：已登记的内核以用户选的类型为准，没登记的按目录识别。
// ok 为 false 表示交给上游逻辑处理。类型已登记但缺少描述文件时返回错误。
func (m *Manager) kernelByPath(corePath string) (spec *kernel.Spec, ok bool, err error) {
	key := coreSamePathKey(corePath)
	for _, core := range m.ListCores() {
		if coreSamePathKey(core.CorePath) == key {
			return kernelByBackend(core.CoreBackend)
		}
	}
	spec, ok = kernel.Default().Detect(m.ResolveRelativePath(corePath))
	return spec, ok && !spec.Upstream(), nil
}

func kernelByBackend(backend string) (*kernel.Spec, bool, error) {
	spec, found := kernel.Default().Get(backend)
	if !found {
		return nil, true, fmt.Errorf("缺少内核类型 %s 的描述文件（data/kernels/<目录>/kernel.json），请恢复该文件或重新选择内核类型", backend)
	}
	return spec, !spec.Upstream(), nil
}

func coreSamePathKey(path string) string {
	if path = strings.TrimSpace(path); path == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(path))
}

func muxFindExecutable(baseDir string) (string, string, bool) {
	spec, ok := kernel.Default().Detect(baseDir)
	if !ok || spec.Upstream() {
		return "", "", false
	}
	return spec.FindExecutable(baseDir)
}

func (m *Manager) muxCoreVersion(corePath string) (version string, handled bool) {
	if strings.TrimSpace(corePath) == "" {
		return "", false
	}
	spec, handled, err := m.kernelByPath(corePath)
	if err != nil {
		return "", true
	}
	dir := m.ResolveRelativePath(corePath)
	if handled {
		return spec.DetectVersion(dir), true
	}
	// 上游只读 manifest.json，而 fingerprint-chromium 官方的 Linux 包里没有它，读不出版本就会按旧版处理指纹参数。
	spec, _ = kernel.Default().Get(kernel.FingerprintChromium)
	return spec.DetectVersionWith(dir, func() string {
		exe, _, _ := FindCoreExecutable(dir)
		return exe
	}), true
}

func (m *Manager) muxResolveExecutable(core Core) (exePath string, handled bool, err error) {
	if strings.TrimSpace(core.CorePath) == "" {
		return "", false, nil
	}
	spec, handled, err := kernelByBackend(core.CoreBackend)
	if err != nil || !handled {
		return "", handled, err
	}
	exePath, _, ok := spec.FindExecutable(m.ResolveRelativePath(core.CorePath))
	if !ok {
		return "", true, fmt.Errorf("浏览器内核目录无效：%s。请检查内核目录是否完整、内核类型是否选对，或重新下载内核", missingExecutable(spec))
	}
	if err := fsutil.EnsureExecutable(exePath); err != nil {
		return "", true, fmt.Errorf("浏览器内核文件不可执行：%s。原因：%w。请检查文件权限或重新解压内核", exePath, err)
	}
	return exePath, true, nil
}

func missingExecutable(spec *kernel.Spec) string {
	candidates := spec.Candidates()
	if len(candidates) == 0 {
		return fmt.Sprintf("%s 不支持当前平台 %s", spec.Name, CoreExecutablePlatform())
	}
	return fmt.Sprintf("未找到 %s 的浏览器可执行文件（候选：%s）", spec.Name, strings.Join(candidates, ", "))
}

func (m *Manager) muxValidateCorePath(corePath string) (CoreValidateResult, bool) {
	if strings.TrimSpace(corePath) == "" {
		return CoreValidateResult{}, false
	}
	spec, handled, err := m.kernelByPath(corePath)
	if err != nil {
		return CoreValidateResult{Message: err.Error()}, true
	}
	if !handled {
		return CoreValidateResult{}, false
	}
	return validateKernelDir(spec, m.ResolveRelativePath(corePath)), true
}

func validateKernelDir(spec *kernel.Spec, dir string) CoreValidateResult {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return CoreValidateResult{Message: fmt.Sprintf("目录不存在: %s", dir)}
	}
	exePath, _, ok := spec.FindExecutable(dir)
	if !ok {
		return CoreValidateResult{Message: missingExecutable(spec)}
	}
	if err := fsutil.ValidateExecutable(exePath); err != nil {
		return CoreValidateResult{Message: fmt.Sprintf("浏览器可执行文件不可用：%v", err)}
	}
	return CoreValidateResult{Valid: true, Message: fmt.Sprintf("路径有效: %s", exePath)}
}

// ValidateCorePathForBackend 按指定的内核类型校验目录，供“编辑内核”时预览尚未保存的选择。
func (m *Manager) ValidateCorePathForBackend(corePath string, backend string) CoreValidateResult {
	if strings.TrimSpace(backend) == "" || strings.TrimSpace(corePath) == "" {
		return m.ValidateCorePath(corePath)
	}
	spec, handled, err := kernelByBackend(backend)
	if err != nil {
		return CoreValidateResult{Message: err.Error()}
	}
	if !handled {
		return m.ValidateCorePath(corePath)
	}
	return validateKernelDir(spec, m.ResolveRelativePath(corePath))
}

// DetectCoreBackend 推断内核目录的类型：先看目录名，再看程序里有没有改指纹的功能，最后看只有哪种内核才认得里面的程序。
//
// 都认不出时按通用 Chromium 处理，用户可以在内核管理里改。不能当成改过指纹的内核：
// 那样真实指纹露出去了，界面上却显示一切正常。
func DetectCoreBackend(dir string) string {
	registry := kernel.Default()
	if spec, ok := registry.Detect(dir); ok {
		// 目录名可能只是凑巧，例如原版 Chromium 也常放在 chromium-<版本> 里。
		if exe, _, found := spec.FindExecutable(dir); !found || spec.Evidence(exe) != kernel.EvidenceMissing {
			return spec.ID
		}
	}
	if exe, _, ok := FindCoreExecutable(dir); ok {
		if spec, ok := registry.Get(kernel.FingerprintChromium); ok && spec.Evidence(exe) == kernel.EvidenceFound {
			return spec.ID
		}
		return kernel.GenericChromium
	}
	for _, spec := range registry.List() {
		if _, _, ok := spec.FindExecutable(dir); ok && spec.Fingerprint.Marker == "" {
			return spec.ID
		}
	}
	return kernel.GenericChromium
}

// FindAnyCoreExecutable 在还不知道类型时查找浏览器程序，所有内核的程序名都试一遍。
func FindAnyCoreExecutable(dir string) (string, string, bool) {
	if path, candidate, ok := FindCoreExecutable(dir); ok {
		return path, candidate, true
	}
	for _, spec := range kernel.Default().List() {
		if path, candidate, ok := spec.FindExecutable(dir); ok {
			return path, candidate, true
		}
	}
	return "", "", false
}

// AllCoreExecutableCandidates 返回所有内核的程序名，用来说明为什么没找到。
func AllCoreExecutableCandidates() []string {
	names := append([]string{}, CoreExecutableCandidates()...)
	for _, spec := range kernel.Default().List() {
		for _, name := range spec.Candidates() {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// muxValidateDownloaded 校验刚解压的内核。重新下载时按已登记的类型校验，新下载时按里面的程序识别类型：
// 解压用的是临时目录，不能按目录名猜。
func (m *Manager) muxValidateDownloaded(coreId string, dir string) error {
	backend := ""
	if core, ok := m.GetCore(coreId); ok {
		backend = core.CoreBackend
	} else if _, _, ok := FindAnyCoreExecutable(dir); ok {
		backend = DetectCoreBackend(dir)
	} else {
		return fmt.Errorf("解压后未找到当前平台可用的浏览器可执行文件（当前平台 %s，候选：%s），请检查压缩包内容！", CoreExecutablePlatform(), strings.Join(AllCoreExecutableCandidates(), ", "))
	}
	if result := m.ValidateCorePathForBackend(dir, backend); !result.Valid {
		return fmt.Errorf("下载的内核不能用：%s", result.Message)
	}
	return nil
}

// MuxDetectedCore 给自动扫描到的内核补上类型和名称。
func MuxDetectedCore(dir string, core Core) Core {
	core.CoreBackend = DetectCoreBackend(dir)
	if spec, ok := kernel.Default().Get(core.CoreBackend); ok && !spec.Upstream() && core.CoreId != "default" {
		core.CoreName = fmt.Sprintf("%s %s", spec.Name, filepath.Base(dir))
	}
	return core
}

// muxCoreSettings 返回保存内核时使用的类型和环境变量。
// 上游的导入、下载流程不知道这两项，没有填写时沿用已有配置；新内核则按目录识别类型。
func (m *Manager) muxCoreSettings(input CoreInput) (backend string, env []string, err error) {
	backend, env = strings.TrimSpace(input.CoreBackend), normalizeCoreEnvEntries(input.CoreEnv)
	existing, found := m.GetCore(input.CoreId)
	if backend == "" && found {
		backend = existing.CoreBackend
		if input.CoreEnv == nil {
			env = existing.CoreEnv
		}
	}
	if backend == "" {
		backend = DetectCoreBackend(m.ResolveRelativePath(strings.TrimSpace(input.CorePath)))
	}
	backend = config.NormalizeCoreBackend(backend)
	// 已有内核的描述文件暂时缺失时仍允许改名等操作，但不能新选一个不存在的类型。
	if _, known := kernel.Default().Get(backend); !known && !(found && config.NormalizeCoreBackend(existing.CoreBackend) == backend) {
		return "", nil, fmt.Errorf("没有内核类型 %s，请先添加它的描述文件", backend)
	}
	return backend, env, nil
}

// ResolveProfileCore 返回实例实际使用的内核：优先用实例绑定的，否则用默认内核。
func (m *Manager) ResolveProfileCore(profile *Profile) (Core, bool) {
	if profile != nil {
		if core, ok := m.GetCore(profile.CoreId); ok {
			return core, true
		}
	}
	return m.GetDefaultCore()
}

// KernelForCore 返回内核的描述，缺少描述文件时返回 nil。
func KernelForCore(core Core) *kernel.Spec {
	spec, _ := kernel.Default().Get(core.CoreBackend)
	return spec
}

func (m *Manager) profileKernel(coreId string) *kernel.Spec {
	core, _ := m.ResolveProfileCore(&Profile{CoreId: coreId})
	return KernelForCore(core)
}

// defaultFingerprintArgsForCore 返回新实例的默认指纹参数。
// 全局默认值按 fingerprint-chromium 编写，其他内核要先去掉它们不支持的。
func (m *Manager) defaultFingerprintArgsForCore(coreId string) []string {
	if m == nil || m.Config == nil {
		return nil
	}
	spec := m.profileKernel(coreId)
	if spec == nil {
		return append([]string{}, m.Config.Browser.DefaultFingerprintArgs...)
	}
	return spec.DefaultArgs(m.Config.Browser.DefaultFingerprintArgs)
}

// upgradeLegacyMinimalFingerprintArgsForProfile 只给 fingerprint-chromium 实例补齐历史默认参数。
func (m *Manager) upgradeLegacyMinimalFingerprintArgsForProfile(coreId string, args []string) []string {
	// 缺少描述文件时也不改动，避免把另一种内核的参数写进实例配置。
	if spec := m.profileKernel(coreId); spec == nil || !spec.Upstream() {
		return append([]string{}, args...)
	}
	return upgradeLegacyMinimalFingerprintArgs(args)
}

// MuxCoreBinaryPath 返回内核目录里的浏览器程序，找不到时返回当前平台的默认文件名。
func MuxCoreBinaryPath(dir string) string {
	if path, _, ok := FindCoreExecutable(dir); ok {
		return path
	}
	return filepath.Join(dir, filepath.FromSlash(CoreExecutableCandidates()[0]))
}
