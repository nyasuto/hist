package main

import (
	"strings"
	"testing"
	"time"
)

func TestNewQueryBuilder(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery)

	query, args := qb.Build()
	if query != baseQuery {
		t.Errorf("期待値 %q, 実際 %q", baseQuery, query)
	}
	if len(args) != 0 {
		t.Errorf("期待値 0個の引数, 実際 %d個", len(args))
	}
}

func TestQueryBuilderWithKeyword(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).WithKeyword("test")

	query, args := qb.Build()
	expectedQuery := baseQuery + ` AND (hi.url LIKE ? OR hv.title LIKE ?)`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
	if len(args) != 2 {
		t.Fatalf("期待値 2個の引数, 実際 %d個", len(args))
	}
	if args[0] != "%test%" || args[1] != "%test%" {
		t.Errorf("期待値 %%test%%, 実際 %v", args)
	}
}

func TestQueryBuilderWithEmptyKeyword(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).WithKeyword("")

	query, args := qb.Build()
	if query != baseQuery {
		t.Errorf("空のキーワードでクエリが変更された: %q", query)
	}
	if len(args) != 0 {
		t.Errorf("空のキーワードで引数が追加された: %v", args)
	}
}

func TestQueryBuilderWithDomain(t *testing.T) {
	qb := NewQueryBuilder("SELECT * FROM test WHERE 1=1").WithDomain("Example.com")

	query, args := qb.Build()
	if !containsString(query, " AND (hi.domain_expansion = ? OR ") {
		t.Errorf("ドメインの条件が含まれていない: %q", query)
	}
	if len(args) != 2 || args[0] != "Example.com" || args[1] != "example.com" {
		t.Errorf("引数 = %v", args)
	}
}

func TestQueryBuilderWithEmptyDomain(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).WithDomain("")

	query, args := qb.Build()
	if query != baseQuery {
		t.Errorf("空のドメインでクエリが変更された: %q", query)
	}
	if len(args) != 0 {
		t.Errorf("空のドメインで引数が追加された: %v", args)
	}
}

func TestQueryBuilderWithDateRange(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC)

	qb := NewQueryBuilder(baseQuery).WithDateRange(from, to)

	query, args := qb.Build()
	expectedQuery := baseQuery + ` AND hv.visit_time >= ?` + ` AND hv.visit_time < ?`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
	if len(args) != 2 {
		t.Fatalf("期待値 2個の引数, 実際 %d個", len(args))
	}
}

func TestQueryBuilderWithFromDateOnly(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	zeroTime := time.Time{}

	qb := NewQueryBuilder(baseQuery).WithDateRange(from, zeroTime)

	query, args := qb.Build()
	expectedQuery := baseQuery + ` AND hv.visit_time >= ?`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
	if len(args) != 1 {
		t.Fatalf("期待値 1個の引数, 実際 %d個", len(args))
	}
}

func TestQueryBuilderWithToDateOnly(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	zeroTime := time.Time{}
	to := time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC)

	qb := NewQueryBuilder(baseQuery).WithDateRange(zeroTime, to)

	query, args := qb.Build()
	expectedQuery := baseQuery + ` AND hv.visit_time < ?`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
	if len(args) != 1 {
		t.Fatalf("期待値 1個の引数, 実際 %d個", len(args))
	}
}

func TestQueryBuilderWithFilter(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	filter := SearchFilter{
		Keyword: "test",
		Domain:  "example.com",
		From:    time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		To:      time.Date(2024, 1, 31, 0, 0, 0, 0, time.UTC),
	}

	qb := NewQueryBuilder(baseQuery).WithFilter(filter)

	query, args := qb.Build()
	if len(args) != 6 { // 2 (keyword) + 2 (domain) + 2 (date range)
		t.Errorf("期待値 6個の引数, 実際 %d個", len(args))
	}
	// キーワード条件が含まれているか
	if query == baseQuery {
		t.Error("フィルタが適用されていない")
	}
}

func TestQueryBuilderOrderByDesc(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).OrderByDesc("visit_time")

	query, _ := qb.Build()
	expectedQuery := baseQuery + ` ORDER BY visit_time DESC`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
}

func TestQueryBuilderLimit(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).Limit(10)

	query, args := qb.Build()
	expectedQuery := baseQuery + ` LIMIT ?`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
	if len(args) != 1 || args[0] != 10 {
		t.Errorf("期待値 [10], 実際 %v", args)
	}
}

func TestQueryBuilderOffset(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).Offset(20)

	query, args := qb.Build()
	expectedQuery := baseQuery + ` OFFSET ?`
	if query != expectedQuery {
		t.Errorf("期待値 %q, 実際 %q", expectedQuery, query)
	}
	if len(args) != 1 || args[0] != 20 {
		t.Errorf("期待値 [20], 実際 %v", args)
	}
}

func TestQueryBuilderChaining(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).
		WithKeyword("test").
		WithDomain("example.com").
		OrderByDesc("visit_time").
		Limit(10).
		Offset(20)

	query, args := qb.Build()

	// すべての条件が含まれているか確認
	expectedParts := []string{
		"AND (hi.url LIKE ? OR hv.title LIKE ?)",
		"AND (hi.domain_expansion = ? OR ",
		"ORDER BY visit_time DESC",
		"LIMIT ?",
		"OFFSET ?",
	}
	for _, part := range expectedParts {
		if !containsString(query, part) {
			t.Errorf("クエリに %q が含まれていない: %q", part, query)
		}
	}

	// 引数の数を確認 (keyword: 2, domain: 2, limit: 1, offset: 1)
	if len(args) != 6 {
		t.Errorf("期待値 6個の引数, 実際 %d個: %v", len(args), args)
	}
}

func TestQueryBuilderArgs(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).WithKeyword("test").WithDomain("example.com")

	args := qb.Args()
	if len(args) != 4 { // 2 (keyword) + 2 (domain)
		t.Errorf("期待値 4個の引数, 実際 %d個", len(args))
	}
}

func TestQueryBuilderWithIgnoreDomains(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).WithIgnoreDomains([]string{"youtube.com", "google.com"})

	query, args := qb.Build()
	if strings.Count(query, "instr(host, ?) > 0") != 2 {
		t.Errorf("ドメインごとに条件が追加されていない: %q", query)
	}
	if len(args) != 2 || args[0] != ".youtube.com." || args[1] != ".google.com." {
		t.Errorf("期待値 [.youtube.com. .google.com.], 実際 %v", args)
	}
}

// shouldIgnoreDomain はイグノアリストの仕様を書き下したもの。SQLでの判定と比べるために使う
func shouldIgnoreDomain(domain string, ignoreDomains []string) bool {
	for _, ignored := range ignoreDomains {
		if ignored == "" {
			continue
		}
		// 完全一致
		if domain == ignored {
			return true
		}
		// ドメインが ignored で始まる（例: youtube → youtube.com にマッチ）
		if len(domain) > len(ignored) && domain[:len(ignored)+1] == ignored+"." {
			return true
		}
		// サブドメイン（末尾が .ignored、例: google → accounts.google.com にマッチ）
		if len(domain) > len(ignored)+1 && domain[len(domain)-len(ignored)-1:] == "."+ignored {
			return true
		}
		// サブドメイン + TLD（例: google → accounts.google.com にマッチ）
		if strings.Contains(domain, "."+ignored+".") {
			return true
		}
	}
	return false
}

// TestIgnoreDomainsMatchesGo はSQLでの除外が仕様どおりの結果になることのテスト
func TestIgnoreDomainsMatchesGo(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	urls := []string{
		"https://example.com", "https://example.com/", "https://example.com/path", "https://example.com:8080/",
		"https://example.com?q=1", "https://example.com#top", "https://www.example.com/", "https://example.com.evil.test/",
		"https://notexample.com/", "https://example.community/", "https://other.test/?u=https://example.com/",
		"https://other.test/www.example.com.html", "https://accounts.google.com/", "https://google.co.jp/", "about:blank",
	}
	for i, u := range urls {
		if _, err := db.Exec(`INSERT INTO history_items (id, url) VALUES (?, ?)`, i+1, u); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO history_visits (history_item, visit_time) VALUES (?, 0)`, i+1); err != nil {
			t.Fatal(err)
		}
	}

	for _, ignored := range []string{"example.com", "example", "google", "com", "other.test"} {
		filter := SearchFilter{IgnoreDomains: []string{ignored}}
		visits, err := newSQLiteRepository(db).RecentVisits(100, 0, filter)
		if err != nil {
			t.Fatal(err)
		}
		shown := make(map[string]bool)
		for _, v := range visits {
			shown[v.URL] = true
		}
		for _, u := range urls {
			if want := !shouldIgnoreDomain(extractDomain(u), filter.IgnoreDomains); shown[u] != want {
				t.Errorf("ignore=%s url=%s: 表示 = %v, want %v", ignored, u, shown[u], want)
			}
		}
	}
}

func TestQueryBuilderWithEmptyIgnoreDomains(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	qb := NewQueryBuilder(baseQuery).WithIgnoreDomains([]string{})

	query, args := qb.Build()
	if query != baseQuery {
		t.Errorf("空のイグノアリストでクエリが変更された: %q", query)
	}
	if len(args) != 0 {
		t.Errorf("空のイグノアリストで引数が追加された: %v", args)
	}
}

func TestQueryBuilderWithFilterIncludesIgnoreDomains(t *testing.T) {
	baseQuery := "SELECT * FROM test WHERE 1=1"
	filter := SearchFilter{
		Keyword:       "test",
		IgnoreDomains: []string{"youtube.com"},
	}
	qb := NewQueryBuilder(baseQuery).WithFilter(filter)

	query, args := qb.Build()
	if !strings.Contains(query, "instr(host, ?) > 0") {
		t.Errorf("フィルタにイグノアドメインが適用されていない: %q", query)
	}
	// keyword: 2, ignoreDomains: 1
	if len(args) != 3 {
		t.Errorf("期待値 3個の引数, 実際 %d個", len(args))
	}
}

// containsString はsがsubstrを含むかをチェック
func containsString(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsStringHelper(s, substr))
}

func containsStringHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
