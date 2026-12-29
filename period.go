package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

// maxSinceAmount は -since に指定できる数値の上限
const maxSinceAmount = 100000

// periodOptions は期間に関するフラグの値を表す
type periodOptions struct {
	From      string // YYYY-MM-DD
	To        string // YYYY-MM-DD
	Today     bool
	Yesterday bool
	Since     string // 12h、7d、2w など
}

// resolve は期間の指定を、SearchFilterに入れる開始・終了に変換する
// 終了はその日いっぱいを含む日付として扱われる（WithDateRangeを参照）
func (o periodOptions) resolve(now time.Time) (from, to time.Time, err error) {
	relative := 0
	for _, specified := range []bool{o.Today, o.Yesterday, o.Since != ""} {
		if specified {
			relative++
		}
	}
	if relative > 1 {
		return from, to, errors.New("-today、-yesterday、-since は同時に指定できません")
	}
	if relative == 1 && (o.From != "" || o.To != "") {
		return from, to, errors.New("-today、-yesterday、-since は -from / -to と同時に指定できません")
	}

	switch {
	case o.Today:
		from = startOfDay(now)
		return from, from, nil
	case o.Yesterday:
		from = startOfDay(now).AddDate(0, 0, -1)
		return from, from, nil
	case o.Since != "":
		from, err = parseSince(o.Since, now)
		return from, to, err
	}

	if o.From != "" {
		if from, err = parseDate(o.From); err != nil {
			return from, to, fmt.Errorf("開始日の形式が不正です（YYYY-MM-DD）: %w", err)
		}
	}
	if o.To != "" {
		if to, err = parseDate(o.To); err != nil {
			return from, to, fmt.Errorf("終了日の形式が不正です（YYYY-MM-DD）: %w", err)
		}
	}
	return from, to, nil
}

// startOfDay はその日の0時を返す
func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// parseSince は「12h」「7d」「2w」のような期間を、nowからさかのぼった時刻に変換する
func parseSince(s string, now time.Time) (time.Time, error) {
	invalid := fmt.Errorf("期間の形式が不正です（例: 12h、7d、2w）: %q", s)
	if s == "" {
		return time.Time{}, invalid
	}
	n, err := strconv.ParseUint(s[:len(s)-1], 10, 32)
	// 上限は、時刻の計算があふれない範囲に収める
	if err != nil || n == 0 || n > maxSinceAmount {
		return time.Time{}, invalid
	}
	amount := int(n)

	switch s[len(s)-1] {
	case 'h':
		return now.Add(-time.Duration(amount) * time.Hour), nil
	case 'd':
		return now.AddDate(0, 0, -amount), nil
	case 'w':
		return now.AddDate(0, 0, -7*amount), nil
	}
	return time.Time{}, invalid
}

// daysCovering は、fromからnowまでをすべて含む日数を返す
// 期間を指定したときに、日別統計が -days の既定値で途中までになるのを防ぐ
func daysCovering(from, now time.Time) int {
	if !from.Before(now) {
		return 1
	}
	return int(math.Ceil(now.Sub(from).Hours()/24)) + 1
}
