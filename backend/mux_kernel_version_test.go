package backend

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// 旧实例存的是 142 及以前的写法。官方 Linux 包读不出版本时，这些参数会原样传给 150，全部失效。
func TestOldArgsConvertedWithoutManifest(t *testing.T) {
	coreDir := filepath.Join(t.TempDir(), "chrome", "fp")
	if err := os.MkdirAll(coreDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(coreDir, "chrome"), []byte("#!/bin/sh\necho 'Chromium 150.0.7871.186'\n# fingerprint-platform\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	app, profile := newKernelTestApp(t, "", coreDir)
	report := app.BrowserProfileFingerprintMatrix(profile.ProfileId, "k", []string{
		"--fingerprint=7", "--fingerprint-canvas-noise=true", "--fingerprint-client-rects-noise=true", "--disable-gpu-fingerprint",
	})
	want := []string{"--fingerprint=7", "--fingerprinting-canvas-image-data-noise", "--fingerprinting-client-rects-noise", "--disable-spoofing=gpu"}
	if report.ChromeMajor != 150 || !slices.Equal(report.LaunchArgs, want) || len(report.Warnings) != 0 {
		t.Errorf("版本 %d，启动参数 %q，提示 %q", report.ChromeMajor, report.LaunchArgs, report.Warnings)
	}
}
