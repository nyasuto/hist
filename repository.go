package main

import (
	"database/sql"
	"fmt"
	"sort"
	"time"
)

// HistoryRepository は履歴を読み取る処理をまとめたもの
// CLI・対話画面・Web画面は、DBを直接読まずにこれを使う
type HistoryRepository interface {
	// VisitCount は条件に合う訪問数を返す
	VisitCount(filter SearchFilter) (int, error)
	// RecentVisits は条件に合う訪問を新しい順に返す
	RecentVisits(limit, offset int, filter SearchFilter) ([]HistoryVisit, error)
	// OldestVisitTime は記録に残っている最も古い訪問の時刻を返す。記録がなければゼロ値
	OldestVisitTime() (time.Time, error)

	// DomainStats はホスト名ごとの訪問数を、多い順に返す
	DomainStats(limit int, filter SearchFilter) ([]DomainStats, error)
	// HourlyStats は0時から23時までの訪問数を返す
	HourlyStats(filter SearchFilter) ([]HourlyStats, error)
	// DailyStats は過去days日間の日別の訪問数を、新しい順に返す
	DailyStats(days int, filter SearchFilter) ([]DailyStats, error)
	// URLStats はURLごとの訪問数を、多い順に返す
	URLStats(filter SearchFilter) ([]ContentStats, error)
	// Domains は絞り込みの候補にするドメインを、名前順に返す。条件はイグノアリストだけを使う
	Domains(filter SearchFilter) ([]string, error)

	// Close は履歴の読み取りを終える
	Close() error
}

// sqliteRepository はSafariの履歴DBと同じ形のSQLiteから読み取る
type sqliteRepository struct {
	db *sql.DB
}

// newSQLiteRepository は開いたDBから読み取るHistoryRepositoryを返す
func newSQLiteRepository(db *sql.DB) *sqliteRepository {
	return &sqliteRepository{db: db}
}

// Close はDBを閉じる
func (r *sqliteRepository) Close() error {
	return r.db.Close()
}

// 履歴取得用のベースクエリ
const historyBaseQuery = `
	SELECT
		hi.url,
		COALESCE(hv.title, '') as title,
		COALESCE(hi.domain_expansion, '') as domain,
		hv.visit_time
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// RecentVisits は新しい順に、offset件目からlimit件の履歴を取得。limitが負なら残りをすべて返す
func (r *sqliteRepository) RecentVisits(limit, offset int, filter SearchFilter) ([]HistoryVisit, error) {
	qb := NewQueryBuilder(historyBaseQuery).
		WithFilter(filter).
		OrderByDesc("hv.visit_time").
		Limit(limit).
		Offset(offset)

	query, args := qb.Build()
	return r.queryVisits(query, args)
}

// queryVisits は履歴クエリを実行して結果を返す
func (r *sqliteRepository) queryVisits(query string, args []interface{}) ([]HistoryVisit, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("履歴の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var visits []HistoryVisit
	for rows.Next() {
		var v HistoryVisit
		var visitTime float64
		if err := rows.Scan(&v.URL, &v.Title, &v.Domain, &visitTime); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}
		v.VisitTime = convertCoreDataTimestamp(visitTime)
		// domain_expansionが空の場合、URLからドメインを抽出
		if v.Domain == "" {
			v.Domain = extractDomain(v.URL)
		}
		visits = append(visits, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("履歴の取得に失敗: %w", err)
	}
	return visits, nil
}

// ドメイン統計用のベースクエリ（ほかの統計と同じく history_visits の件数を数える）
const domainStatsBaseQuery = `
	SELECT hi.url, COUNT(*)
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// DomainStats はドメイン別の訪問統計を取得（URLからドメインを抽出）
func (r *sqliteRepository) DomainStats(limit int, filter SearchFilter) ([]DomainStats, error) {
	qb := NewQueryBuilder(domainStatsBaseQuery).WithFilter(filter).GroupBy("hi.id")
	query, args := qb.Build()

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("ドメイン統計の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// URLからドメインを抽出して集計
	domainCounts := make(map[string]int)
	for rows.Next() {
		var url string
		var visitCount int
		if err := rows.Scan(&url, &visitCount); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}
		domain := extractDomain(url)
		if domain == "" {
			domain = "不明"
		}

		domainCounts[domain] += visitCount
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("ドメイン統計の取得に失敗: %w", err)
	}

	// スライスに変換してソート
	var stats []DomainStats
	for domain, count := range domainCounts {
		stats = append(stats, DomainStats{Domain: domain, VisitCount: count})
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].VisitCount != stats[j].VisitCount {
			return stats[i].VisitCount > stats[j].VisitCount
		}
		return stats[i].Domain < stats[j].Domain // 同数のときも順番を一定にする
	})

	// limitで制限
	if limit > 0 && len(stats) > limit {
		stats = stats[:limit]
	}

	return stats, nil
}

// カウント取得用のベースクエリ
const countBaseQuery = `
	SELECT COUNT(*)
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// VisitCount はフィルタ条件に一致する訪問数を取得
func (r *sqliteRepository) VisitCount(filter SearchFilter) (int, error) {
	qb := NewQueryBuilder(countBaseQuery).WithFilter(filter)
	query, args := qb.Build()

	var count int
	err := r.db.QueryRow(query, args...).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("訪問数の取得に失敗: %w", err)
	}
	return count, nil
}

// 訪問時刻取得用のベースクエリ
const visitTimeBaseQuery = `
	SELECT hv.visit_time FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// HourlyStats は時間帯別の訪問統計を取得
func (r *sqliteRepository) HourlyStats(filter SearchFilter) ([]HourlyStats, error) {
	qb := NewQueryBuilder(visitTimeBaseQuery).WithFilter(filter)
	query, args := qb.Build()

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("時間帯統計の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	hourCounts := make(map[int]int)
	for rows.Next() {
		var visitTime float64
		if err := rows.Scan(&visitTime); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}
		t := convertCoreDataTimestamp(visitTime)
		hourCounts[t.Hour()]++
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("時間帯統計の取得に失敗: %w", err)
	}

	var stats []HourlyStats
	for hour := 0; hour < 24; hour++ {
		stats = append(stats, HourlyStats{
			Hour:       hour,
			VisitCount: hourCounts[hour],
		})
	}
	return stats, nil
}

// DailyStats は日別の訪問統計を取得（過去N日間）
func (r *sqliteRepository) DailyStats(days int, filter SearchFilter) ([]DailyStats, error) {
	qb := NewQueryBuilder(visitTimeBaseQuery).WithFilter(filter)
	query, args := qb.Build()

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("日別統計の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	dateCounts := make(map[string]int)
	cutoff := time.Now().AddDate(0, 0, -days)

	for rows.Next() {
		var visitTime float64
		if err := rows.Scan(&visitTime); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}
		t := convertCoreDataTimestamp(visitTime)
		if t.After(cutoff) {
			dateStr := t.Format(TimeFormatDate)
			dateCounts[dateStr]++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("日別統計の取得に失敗: %w", err)
	}

	var stats []DailyStats
	for date, count := range dateCounts {
		stats = append(stats, DailyStats{
			Date:       date,
			VisitCount: count,
		})
	}

	// 日付でソート
	sort.Slice(stats, func(i, j int) bool {
		return stats[i].Date > stats[j].Date
	})

	return stats, nil
}

// URL別の訪問数取得用のベースクエリ
// MAX() と一緒に選んだ列は、SQLiteでは最大の行（最新の訪問）の値になる
const urlStatsBaseQuery = `
	SELECT hi.url, COALESCE(hv.title, '') as latest_title, COUNT(*), MAX(hv.visit_time)
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// URLStats は条件に合う訪問をURLごとに数える
func (r *sqliteRepository) URLStats(filter SearchFilter) ([]ContentStats, error) {
	query, args := NewQueryBuilder(urlStatsBaseQuery).WithFilter(filter).GroupBy("hi.id").Build()
	rows, err := r.db.Query(query, args...)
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

// Domains は絞り込みの候補にするドメインを名前順で取得
// domain_expansionがないURLは、ホスト名を候補にする。条件はイグノアリストだけを使う
func (r *sqliteRepository) Domains(filter SearchFilter) ([]string, error) {
	query, args := NewQueryBuilder(`
		SELECT DISTINCT COALESCE(NULLIF(hi.domain_expansion, ''), ` + urlHostExpr + `) as domain
		FROM history_items hi
		WHERE 1=1`).WithIgnoreDomains(filter.IgnoreDomains).WithIgnoreURLs(filter.IgnoreURLs).Build()
	rows, err := r.db.Query(query+" ORDER BY domain", args...)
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

// OldestVisitTime は記録に残っている最も古い訪問の時刻を取得する
func (r *sqliteRepository) OldestVisitTime() (time.Time, error) {
	var oldest sql.NullFloat64
	if err := r.db.QueryRow("SELECT MIN(visit_time) FROM history_visits").Scan(&oldest); err != nil {
		return time.Time{}, fmt.Errorf("最も古い訪問の取得に失敗: %w", err)
	}
	if !oldest.Valid {
		return time.Time{}, nil
	}
	return convertCoreDataTimestamp(oldest.Float64), nil
}
