package main

import (
	"runtime/debug"
	"testing"
)

func TestFormatVersion(t *testing.T) {
	buildInfo := func(version string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Version: version}}
	}

	tests := []struct {
		name                  string
		version, commit, date string
		info                  *debug.BuildInfo
		want                  string
	}{
		{"リリースビルドは埋め込まれた値を使う", "0.1.0", "0123456", "2026-12-29", buildInfo("v9.9.9"), "hist 0.1.0 (0123456, 2026-12-29)"},
		{"手元のビルドはビルド情報の版を使う", "", "", "", buildInfo("v0.1.1-0.20261229000000-0123456789ab"), "hist v0.1.1-0.20261229000000-0123456789ab"},
		{"版のないビルド情報", "", "", "", buildInfo("(devel)"), "hist dev"},
		{"ビルド情報なし", "", "", "", nil, "hist dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatVersion(tt.version, tt.commit, tt.date, tt.info); got != tt.want {
				t.Errorf("formatVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
