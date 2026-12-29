package main

import (
	"testing"
	"time"
)

// setLocalTimezone はテスト中だけ端末のタイムゾーンを固定する
func setLocalTimezone(t *testing.T, name string, offsetHours int) {
	t.Helper()
	original := time.Local
	time.Local = time.FixedZone(name, offsetHours*60*60)
	t.Cleanup(func() { time.Local = original })
}

// TestLocalTimezone は表示・集計・日付フィルタが端末のタイムゾーンに従うことのテスト
func TestLocalTimezone(t *testing.T) {
	setLocalTimezone(t, "JST", 9)

	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`DELETE FROM history_visits; DELETE FROM history_items;
		INSERT INTO history_items (id, url, domain_expansion, visit_count) VALUES (1, 'https://example.com/', 'example', 4)`); err != nil {
		t.Fatal(err)
	}

	// 日本時間の「昨日」を基準に、日付の境界の前後に訪問を置く
	now := time.Now()
	day := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 0, 0, 0, time.Local)
	visits := []struct {
		title string
		at    time.Time
	}{
		{"前日の最後", day.Add(-time.Second)},
		{"当日の最初", day},
		{"当日の朝", day.Add(8*time.Hour + 30*time.Minute)}, // UTCでは前日
		{"当日の最後", day.Add(24*time.Hour - 500*time.Millisecond)},
	}
	for _, v := range visits {
		if _, err := db.Exec(`INSERT INTO history_visits (history_item, visit_time, title) VALUES (1, ?, ?)`,
			convertToTimestamp(v.at), v.title); err != nil {
			t.Fatal(err)
		}
	}

	date, err := parseDate(day.Format(TimeFormatDate))
	if err != nil {
		t.Fatal(err)
	}
	filter := SearchFilter{From: date, To: date}

	got, err := newSQLiteRepository(db).RecentVisits(10, 0, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("当日の訪問は3件のはずが%d件: %+v", len(got), got)
	}
	if s := got[1].VisitTime.Format(TimeFormatDateTime); s != day.Format(TimeFormatDate)+" 08:30" {
		t.Errorf("朝の訪問の表示 = %q", s)
	}

	hourly, err := newSQLiteRepository(db).HourlyStats(filter)
	if err != nil {
		t.Fatal(err)
	}
	for hour, want := range map[int]int{0: 1, 8: 1, 23: 1} {
		if hourly[hour].VisitCount != want {
			t.Errorf("%d時の訪問数 = %d, want %d", hour, hourly[hour].VisitCount, want)
		}
	}

	daily, err := newSQLiteRepository(db).DailyStats(7, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != 1 || daily[0].Date != day.Format(TimeFormatDate) || daily[0].VisitCount != 3 {
		t.Errorf("日別統計 = %+v", daily)
	}
}
