package config

import "ant-chrome/mux/kernel"

const (
	// CoreBackendFingerprintChromium 是默认内核，空的 core_backend 按它处理。
	CoreBackendFingerprintChromium = kernel.FingerprintChromium
	CoreBackendCloak               = "cloak"
)

// NormalizeCoreBackend 归一化内核类型。不认识的类型原样保留，见 kernel.Registry.Normalize。
func NormalizeCoreBackend(value string) string {
	return kernel.Default().Normalize(value)
}
