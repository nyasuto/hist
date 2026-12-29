package main

import "github.com/mattn/go-runewidth"

// truncateText は文字列を表示幅（全角は2、半角は1）で切り詰める
func truncateText(s string, width int) string {
	return runewidth.Truncate(s, width, "...")
}
