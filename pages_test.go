package main

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"testing"
	"time"
)

// visitFixture はテスト用の訪問
type visitFixture struct {
	url   string
	title string
	at    time.Time
}

// insertVisits は訪問を登録する。Safariと同じく、同じURLは1つのhistory_itemsにまとめる
func insertVisits(t *testing.T, db *sql.DB, visits []visitFixture) {
	t.Helper()
	for _, v := range visits {
		if _, err := db.Exec(`INSERT INTO history_items (url, visit_count) VALUES (?, 1)
			ON CONFLICT (url) DO UPDATE SET visit_count = visit_count + 1`, v.url); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO history_visits (history_item, visit_time, title)
			SELECT id, ?, ? FROM history_items WHERE url = ?`, convertToTimestamp(v.at), v.title, v.url); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStripTrackingParams(t *testing.T) {
	tests := []struct {
		name, url, want string
	}{
		{"パラメータなし", "https://example.com/a", "https://example.com/a"},
		{"計測用だけ", "https://example.com/a?utm_source=x&utm_medium=y", "https://example.com/a"},
		{"ほかのパラメータは順序と表記を保つ", "https://example.com/a?z=%E3%81%82&utm_source=x&a=1+2", "https://example.com/a?z=%E3%81%82&a=1+2"},
		{"大文字", "https://example.com/a?UTM_Source=x&id=1", "https://example.com/a?id=1"},
		{"クリックID", "https://example.com/a?fbclid=abc&gclid=def", "https://example.com/a"},
		{"フラグメントは残す", "https://example.com/a?utm_source=x#top", "https://example.com/a#top"},
		{"フラグメント内の?は対象外", "https://example.com/#/list?utm_source=x", "https://example.com/#/list?utm_source=x"},
		{"値が計測用の名前に似ているだけ", "https://example.com/a?q=utm_source", "https://example.com/a?q=utm_source"},
		{"計測用がなければ空の要素も変えない", "https://example.com/a?&b=1&", "https://example.com/a?&b=1&"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripTrackingParams(tt.url); got != tt.want {
				t.Errorf("stripTrackingParams(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
	}
}

func TestGetTopPages(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	base := time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local)
	insertVisits(t, db, []visitFixture{
		{"https://example.com/a?utm_source=news", "記事A（旧題）", base},
		{"https://example.com/a", "記事A", base.Add(time.Hour)},
		{"https://example.com/a?utm_source=x", "", base.Add(2 * time.Hour)},
		{"https://example.com/a?id=2", "記事A-2", base.Add(3 * time.Hour)},
		{"https://github.com/x", "X", base.Add(-48 * time.Hour)},
		{"https://github.com/x", "X", base.Add(4 * time.Hour)},
	})

	t.Run("計測用パラメータの違いをまとめる", func(t *testing.T) {
		pages, err := getTopPages(newSQLiteRepository(db), 10, SearchFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(pages) != 3 {
			t.Fatalf("3ページのはずが%d: %+v", len(pages), pages)
		}
		top := pages[0]
		if top.URL != "https://example.com/a" || top.VisitCount != 3 || top.Title != "記事A" || top.Domain != "example.com" {
			t.Errorf("1位 = %+v", top)
		}
		if !top.LastVisit.Equal(base.Add(2 * time.Hour)) {
			t.Errorf("最後に見た日時 = %v", top.LastVisit)
		}
	})

	tests := []struct {
		name   string
		limit  int
		filter SearchFilter
		want   []string
	}{
		{"件数", 1, SearchFilter{}, []string{"https://example.com/a"}},
		{"ドメイン", 10, SearchFilter{Domain: "github.com"}, []string{"https://github.com/x"}},
		{"イグノアリスト", 10, SearchFilter{IgnoreDomains: []string{"example.com"}}, []string{"https://github.com/x"}},
		{"期間で訪問数が変わる", 10, SearchFilter{From: startOfDay(base), Keyword: "A-2"}, []string{"https://example.com/a?id=2"}},
		{"該当なし", 10, SearchFilter{Keyword: "zzz"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pages, err := getTopPages(newSQLiteRepository(db), tt.limit, tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			if len(pages) != len(tt.want) {
				t.Fatalf("pages = %+v, want %v", pages, tt.want)
			}
			for i, url := range tt.want {
				if pages[i].URL != url {
					t.Errorf("%d位 = %q, want %q", i+1, pages[i].URL, url)
				}
			}
		})
	}
}

func TestWriteCSVTopPages(t *testing.T) {
	result := AnalysisResult{TopPages: []PageStats{{
		Title: `見出し, "引用"`, URL: "https://example.com/a", Domain: "example.com", VisitCount: 3,
		LastVisit: time.Date(2026, 6, 10, 12, 0, 0, 0, time.Local),
	}}}
	var buf bytes.Buffer
	if err := writeCSV(&buf, result, false, false, false, false, ','); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[1][0] != `見出し, "引用"` || rows[1][3] != "3" || rows[1][4] != "2026-06-10 12:00:00" {
		t.Errorf("rows = %q", rows)
	}
}
