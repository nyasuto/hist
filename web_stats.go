package main

import (
	"database/sql"
	"fmt"
	"sort"
	"time"
)

// ダッシュボードとドメイン詳細で選べる期間（URLの period の値）
const (
	WebPeriodAll    = ""
	WebPeriodToday  = "today"
	WebPeriod7Days  = "7d"
	WebPeriod30Days = "30d"
)

// webPeriod は期間の切り替えに表示する選択肢
type webPeriod struct {
	Value string
	Label string
	days  int
}

var webPeriods = []webPeriod{
	{WebPeriodToday, "今日", 1},
	{WebPeriod7Days, "7日間", 7},
	{WebPeriod30Days, "30日間", 30},
	{WebPeriodAll, "全期間", 0},
}

// parseWebPeriod は期間の指定を解釈する。知らない値は全期間として扱う
func parseWebPeriod(value string) webPeriod {
	for _, p := range webPeriods {
		if p.Value == value {
			return p
		}
	}
	return webPeriods[len(webPeriods)-1]
}

// start は期間の最初の日の0時を返す。今日を1日目と数える。全期間ではゼロ値
func (p webPeriod) start(now time.Time) time.Time {
	if p.days == 0 {
		return time.Time{}
	}
	return time.Date(now.Year(), now.Month(), now.Day()-p.days+1, 0, 0, 0, 0, now.Location())
}

// URL別の訪問数取得用のベースクエリ
// MAX() と一緒に選んだ列は、SQLiteでは最大の行（最新の訪問）の値になる
const urlStatsBaseQuery = `
	SELECT hi.url, COALESCE(hv.title, '') as latest_title, COUNT(*), MAX(hv.visit_time)
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// getURLStats は条件に合う訪問をURLごとに数える
func getURLStats(db *sql.DB, filter SearchFilter) ([]ContentStats, error) {
	query, args := NewQueryBuilder(urlStatsBaseQuery).WithFilter(filter).GroupBy("hi.id").Build()
	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("URL別統計の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var stats []ContentStats
	for rows.Next() {
		var s ContentStats
		var lastVisit float64
		if err := rows.Scan(&s.URL, &s.Title, &s.VisitCount, &lastVisit); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}
		s.Path = extractPath(s.URL)
		stats = append(stats, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("URL別統計の取得に失敗: %w", err)
	}

	// 訪問数が同じときも、表示のたびに順番が変わらないようにする
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].VisitCount != stats[j].VisitCount {
			return stats[i].VisitCount > stats[j].VisitCount
		}
		return stats[i].URL < stats[j].URL
	})
	return stats, nil
}

// getDomainPathStats はドメイン・パス別の訪問統計を取得。limit が0以下なら全ドメインを返す
func getDomainPathStats(db *sql.DB, limit, pathLimit int, filter SearchFilter) ([]DomainPathStats, error) {
	urlStats, err := getURLStats(db, filter)
	if err != nil {
		return nil, err
	}

	// ドメインごとに、パスが同じURL（クエリだけが違うものなど）をまとめる
	domainPaths := make(map[string]map[string]*PathStats)
	domainTotals := make(map[string]int)
	for _, u := range urlStats {
		domain := extractBaseDomain(extractDomain(u.URL))
		if domain == "" {
			continue
		}
		if domainPaths[domain] == nil {
			domainPaths[domain] = make(map[string]*PathStats)
		}
		path := domainPaths[domain][u.Path]
		if path == nil {
			path = &PathStats{URL: u.URL, Path: u.Path}
			domainPaths[domain][u.Path] = path
		}
		// 訪問数の多い順に見ているので、最初に見つかったタイトルが最もよく見たページのもの
		if path.Title == "" {
			path.Title = u.Title
		}
		path.VisitCount += u.VisitCount
		domainTotals[domain] += u.VisitCount
	}

	var stats []DomainPathStats
	for domain, paths := range domainPaths {
		ds := DomainPathStats{
			Domain:     domain,
			TotalCount: domainTotals[domain],
			HasPaths:   len(paths) > 1,
		}
		for _, path := range paths {
			ds.Paths = append(ds.Paths, *path)
		}
		sort.Slice(ds.Paths, func(i, j int) bool {
			if ds.Paths[i].VisitCount != ds.Paths[j].VisitCount {
				return ds.Paths[i].VisitCount > ds.Paths[j].VisitCount
			}
			return ds.Paths[i].Path < ds.Paths[j].Path
		})

		// pathLimit件に制限
		if len(ds.Paths) > pathLimit {
			for _, ps := range ds.Paths[pathLimit:] {
				ds.OtherCount += ps.VisitCount
			}
			ds.Paths = ds.Paths[:pathLimit]
		}
		stats = append(stats, ds)
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].TotalCount != stats[j].TotalCount {
			return stats[i].TotalCount > stats[j].TotalCount
		}
		return stats[i].Domain < stats[j].Domain
	})

	if limit > 0 && len(stats) > limit {
		stats = stats[:limit]
	}
	return stats, nil
}

// getContentStatsByDomain は指定ドメインのコンテンツ統計と、その合計訪問数を取得
func getContentStatsByDomain(db *sql.DB, domain string, limit int, filter SearchFilter) ([]ContentStats, int, error) {
	urlStats, err := getURLStats(db, filter)
	if err != nil {
		return nil, 0, err
	}

	var contents []ContentStats
	total := 0
	for _, u := range urlStats {
		if extractBaseDomain(extractDomain(u.URL)) == domain {
			contents = append(contents, u)
			total += u.VisitCount
		}
	}
	if limit > 0 && len(contents) > limit {
		contents = contents[:limit]
	}
	return contents, total, nil
}

// getAllDomains は絞り込みの候補にするドメインを名前順で取得
// domain_expansionがないURLは、ホスト名を候補にする。条件はイグノアリストだけを使う
func getAllDomains(db *sql.DB, filter SearchFilter) ([]string, error) {
	query, args := NewQueryBuilder(`
		SELECT DISTINCT COALESCE(NULLIF(hi.domain_expansion, ''), ` + urlHostExpr + `) as domain
		FROM history_items hi
		WHERE 1=1`).WithIgnoreDomains(filter.IgnoreDomains).WithIgnoreURLs(filter.IgnoreURLs).Build()
	rows, err := db.Query(query+" ORDER BY domain", args...)
	if err != nil {
		return nil, fmt.Errorf("ドメイン一覧の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	domains := []string{}
	for rows.Next() {
		var domain string
		if err := rows.Scan(&domain); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}
		if domain != "" {
			domains = append(domains, domain)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ドメイン一覧の取得に失敗: %w", err)
	}
	return domains, nil
}
