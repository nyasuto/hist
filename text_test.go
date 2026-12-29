package main

import (
	"testing"
	"unicode/utf8"
)

func TestTruncateText(t *testing.T) {
	tests := []struct {
		name  string
		input string
		width int
		want  string
	}{
		{"短い文字列はそのまま", "short", 10, "short"},
		{"ちょうどの幅はそのまま", "日本語", 6, "日本語"},
		{"半角", "abcdefghij", 8, "abcde..."},
		{"全角", "日本語のタイトル", 9, "日本語..."},
		{"全角の途中になる幅", "日本語のタイトル", 10, "日本語..."},
		{"絵文字", "😀😀😀😀😀", 7, "😀😀..."},
		{"空文字列", "", 5, ""},
		{"負の幅でも落ちない", "title", -20, "..."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateText(tt.input, tt.width)
			if got != tt.want {
				t.Errorf("truncateText(%q, %d) = %q, want %q", tt.input, tt.width, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("不正なUTF-8になっている: %q", got)
			}
		})
	}
}
