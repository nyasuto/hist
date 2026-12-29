package main

import (
	"database/sql"
	"slices"
	"testing"
	"time"
)

// testVisits は同じURLへの訪問をまとめて表す
type testVisits struct {
	url    string
	domain any // domain_expansion。ないときはnil
	title  string
	count  int
	latest time.Time // 最後の訪問。ほかの訪問は1秒ずつ前
}

// insertTestVisits は訪問を追加する
// 数えるのは実際の訪問だと確かめるため、visit_count（累計）にはわざと違う値を入れる
func insertTestVisits(t *testing.T, db *sql.DB, visits ...testVisits) {
	t.Helper()
	for _, v := range visits {
		if _, err := db.Exec(`INSERT INTO history_items (url, domain_expansion, visit_count) VALUES (?, ?, 9999)
			ON CONFLICT(url) DO NOTHING`, v.url, v.domain); err != nil {
			t.Fatal(err)
		}
		for i := range v.count {
			if _, err := db.Exec(`INSERT INTO history_visits (history_item, visit_time, title)
				SELECT id, ?, ? FROM history_items WHERE url = ?`,
				convertToTimestamp(v.latest.Add(-time.Duration(i)*time.Second)), v.title, v.url); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestPeriodStart は期間の最初の日のテスト
func TestPeriodStart(t *testing.T) {
	setLocalTimezone(t, "JST", 9)
	now := time.Date(2026, 3, 3, 0, 30, 0, 0, time.Local)
	tests := []struct {
		value string
		want  time.Time
	}{
		{WebPeriodToday, time.Date(2026, 3, 3, 0, 0, 0, 0, time.Local)},
		{WebPeriod7Days, time.Date(2026, 2, 25, 0, 0, 0, 0, time.Local)},
		{WebPeriod30Days, time.Date(2026, 2, 2, 0, 0, 0, 0, time.Local)},
		{WebPeriodAll, time.Time{}},
		{"unknown", time.Time{}},
	}
	for _, tt := range tests {
		if got := parseWebPeriod(tt.value).start(now); !got.Equal(tt.want) {
			t.Errorf("%q の開始 = %v, want %v", tt.value, got, tt.want)
		}
	}
}

// TestGetDomainPathStats はドメイン・パス別統計取得のテスト
func TestGetDomainPathStats(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	now := time.Now()
	insertTestVisits(t, db,
		testVisits{"https://github.com/nyasuto/hist", "github", "hist repo", 5, now},
		testVisits{"https://github.com/nyasuto/hist?tab=readme", "github", "hist readme", 1, now},
		testVisits{"https://gist.github.com/a", "gist.github", "gist", 3, now},
		testVisits{"https://github.com/b", "github", "b", 2, now},
		testVisits{"https://google.com/search", "google", "Google Search", 7, now},
		testVisits{"about:blank", nil, "", 20, now},
	)

	stats, err := getDomainPathStats(newSQLiteRepository(db), 0, 2, SearchFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 2 {
		t.Fatalf("ドメイン数 = %d, want 2: %+v", len(stats), stats)
	}
	github := stats[0]
	if github.Domain != "github.com" || github.TotalCount != 11 || !github.HasPaths {
		t.Errorf("1位 = %+v", github)
	}
	want := []PathStats{
		{"https://github.com/nyasuto/hist", "/nyasuto/hist", "hist repo", 6},
		{"https://gist.github.com/a", "/a", "gist", 3},
	}
	if !slices.Equal(github.Paths, want) {
		t.Errorf("パス = %+v, want %+v", github.Paths, want)
	}
	if github.OtherCount != 2 {
		t.Errorf("その他 = %d, want 2", github.OtherCount)
	}
	if stats[1].HasPaths {
		t.Error("google.comのパスは1つのはず")
	}

	limited, err := getDomainPathStats(newSQLiteRepository(db), 1, 5, SearchFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 1 {
		t.Errorf("limit=1で%d件", len(limited))
	}
}

// TestStatsFilters は期間とイグノアリストがドメイン別の集計に効くことのテスト
func TestStatsFilters(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	now := time.Now()
	insertTestVisits(t, db,
		testVisits{"https://github.com/a", "github", "今のタイトル", 2, now},
		testVisits{"https://github.com/a", "github", "昔のタイトル", 4, now.AddDate(0, 0, -40)},
		testVisits{"https://github.com/old", "github", "old", 1, now.AddDate(0, 0, -40)},
		testVisits{"https://www.youtube.com/watch", "youtube", "video", 3, now},
	)
	recent := SearchFilter{From: now.AddDate(0, 0, -7), IgnoreDomains: []string{"youtube.com"}}

	stats, err := getDomainPathStats(newSQLiteRepository(db), 0, 5, recent)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 || stats[0].Domain != "github.com" || stats[0].TotalCount != 2 {
		t.Errorf("7日間のドメイン別統計 = %+v", stats)
	}

	contents, total, err := getContentStatsByDomain(newSQLiteRepository(db), "github.com", 10, recent)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(contents) != 1 {
		t.Errorf("7日間のコンテンツ = %d件 %+v", total, contents)
	}

	// 全期間では、URLごとに最新のタイトルを使い、件数を制限しても合計は変わらない
	contents, total, err = getContentStatsByDomain(newSQLiteRepository(db), "github.com", 1, SearchFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want := []ContentStats{{URL: "https://github.com/a", Title: "今のタイトル", Path: "/a", VisitCount: 6}}
	if total != 7 || !slices.Equal(contents, want) {
		t.Errorf("全期間のコンテンツ = %d件 %+v", total, contents)
	}

	contents, total, err = getContentStatsByDomain(newSQLiteRepository(db), "notexist.com", 10, SearchFilter{})
	if err != nil || len(contents) != 0 || total != 0 {
		t.Errorf("存在しないドメイン = %d件 %+v, %v", total, contents, err)
	}
}

// TestGetAllDomains は絞り込みの候補が、選べば必ず履歴の出るものになることのテスト
func TestGetAllDomains(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	now := time.Now()
	insertTestVisits(t, db,
		testVisits{"https://github.com/a", "github", "", 1, now},
		testVisits{"https://github.com/b", "github", "", 1, now},
		testVisits{"https://no-expansion.example/a", nil, "", 1, now},
		testVisits{"https://empty-expansion.example?q=1", "", "", 1, now},
		testVisits{"http://localhost:3000/", nil, "", 1, now},
		testVisits{"https://www.youtube.com/", "youtube", "", 1, now},
		testVisits{"about:blank", nil, "", 1, now},
	)

	domains, err := newSQLiteRepository(db).Domains(SearchFilter{IgnoreDomains: []string{"youtube.com"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"empty-expansion.example", "github", "localhost", "no-expansion.example"}
	if !slices.Equal(domains, want) {
		t.Errorf("候補 = %v, want %v", domains, want)
	}
	for _, d := range domains {
		if n, err := newSQLiteRepository(db).VisitCount(SearchFilter{Domain: d}); err != nil || n == 0 {
			t.Errorf("候補 %q で絞り込むと%d件: %v", d, n, err)
		}
	}
}

// TestDomainFilterQuery はドメインの絞り込みが、URLのほかの部分に反応しないことのテスト
func TestDomainFilterQuery(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	now := time.Now()
	insertTestVisits(t, db,
		testVisits{"https://learn.microsoft.com/ja", "learn.microsoft", "", 1, now},
		testVisits{"https://learn.microsoft.com:8443", "other", "", 1, now},
		testVisits{"https://login.example/?next=https://learn.microsoft.com/ja", "login", "", 1, now},
	)
	for domain, want := range map[string]int{"learn.microsoft": 1, "learn.microsoft.com": 2, "Learn.Microsoft.com": 2, "microsoft.com": 0} {
		if n, err := newSQLiteRepository(db).VisitCount(SearchFilter{Domain: domain}); err != nil || n != want {
			t.Errorf("%q = %d件, want %d: %v", domain, n, want, err)
		}
	}
}
