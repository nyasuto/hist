package main

import (
	"fmt"
	"runtime/debug"
)

// リリースビルドでは GoReleaser が -ldflags で埋め込む（.goreleaser.yaml を参照）
var (
	version = ""
	commit  = ""
	date    = ""
)

// versionString は -version で表示する文字列を返す
func versionString() string {
	info, _ := debug.ReadBuildInfo()
	return formatVersion(version, commit, date, info)
}

// formatVersion は埋め込まれた値を使い、なければGoのビルド情報の版で補う
func formatVersion(version, commit, date string, info *debug.BuildInfo) string {
	if version != "" {
		return fmt.Sprintf("hist %s (%s, %s)", version, commit, date)
	}
	if info != nil && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return "hist " + info.Main.Version
	}
	return "hist dev"
}
