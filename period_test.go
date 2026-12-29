package main

import (
	"testing"
	"time"
)

func TestPeriodOptionsResolve(t *testing.T) {
	setLocalTimezone(t, "JST", 9)
	now := time.Date(2026, 3, 1, 8, 30, 0, 0, time.Local) // UTCでは前日
	date := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	}

	tests := []struct {
		name     string
		opts     periodOptions
		from, to time.Time
		wantErr  bool
	}{
		{name: "指定なし"},
		{name: "今日", opts: periodOptions{Today: true}, from: date(2026, 3, 1), to: date(2026, 3, 1)},
		{name: "昨日は月をまたぐ", opts: periodOptions{Yesterday: true}, from: date(2026, 2, 28), to: date(2026, 2, 28)},
		{name: "12時間", opts: periodOptions{Since: "12h"}, from: now.Add(-12 * time.Hour)},
		{name: "7日", opts: periodOptions{Since: "7d"}, from: now.AddDate(0, 0, -7)},
		{name: "2週間", opts: periodOptions{Since: "2w"}, from: now.AddDate(0, 0, -14)},
		{name: "日付の範囲", opts: periodOptions{From: "2026-01-01", To: "2026-01-31"}, from: date(2026, 1, 1), to: date(2026, 1, 31)},
		{name: "開始日が不正", opts: periodOptions{From: "2026/01/01"}, wantErr: true},
		{name: "終了日が不正", opts: periodOptions{To: "2026-02-30"}, wantErr: true},
		{name: "単位なし", opts: periodOptions{Since: "7"}, wantErr: true},
		{name: "未対応の単位", opts: periodOptions{Since: "7m"}, wantErr: true},
		{name: "全角の単位", opts: periodOptions{Since: "7日"}, wantErr: true},
		{name: "数値なし", opts: periodOptions{Since: "d"}, wantErr: true},
		{name: "0日", opts: periodOptions{Since: "0d"}, wantErr: true},
		{name: "負の値", opts: periodOptions{Since: "-7d"}, wantErr: true},
		{name: "大きすぎる値", opts: periodOptions{Since: "4000000000h"}, wantErr: true},
		{name: "相対指定どうし", opts: periodOptions{Today: true, Since: "7d"}, wantErr: true},
		{name: "相対指定と開始日", opts: periodOptions{Today: true, From: "2026-01-01"}, wantErr: true},
		{name: "相対指定と終了日", opts: periodOptions{Since: "7d", To: "2026-01-01"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to, err := tt.opts.resolve(now)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if !from.Equal(tt.from) || !to.Equal(tt.to) {
				t.Errorf("期間 = %v 〜 %v, want %v 〜 %v", from, to, tt.from, tt.to)
			}
		})
	}
}

// TestDaysCovering は日別統計の対象日数が、指定した期間の初日を含むことのテスト
func TestDaysCovering(t *testing.T) {
	now := time.Date(2026, 3, 1, 8, 30, 0, 0, time.Local)
	for _, from := range []time.Time{
		startOfDay(now),
		now.AddDate(0, 0, -7),
		now.AddDate(0, 0, -30),
		time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local),
	} {
		if cutoff := now.AddDate(0, 0, -daysCovering(from, now)); !cutoff.Before(from) {
			t.Errorf("from = %v が集計対象（%v 以降）に入らない", from, cutoff)
		}
	}
}
