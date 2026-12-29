package main

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Core Data timestamp の基準日（2001年1月1日）
var coreDataEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

// HistoryVisit は個別の訪問記録を表す
type HistoryVisit struct {
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	Domain    string    `json:"domain"`
	VisitTime time.Time `json:"visit_time"`
}

// DomainStats はドメイン別の統計情報
type DomainStats struct {
	Domain     string `json:"domain"`
	VisitCount int    `json:"visit_count"`
}

// HourlyStats は時間帯別の統計情報
type HourlyStats struct {
	Hour       int `json:"hour"`
	VisitCount int `json:"visit_count"`
}

// DailyStats は日別の統計情報
type DailyStats struct {
	Date       string `json:"date"`
	VisitCount int    `json:"visit_count"`
}

// PathStats はパス別の統計情報
type PathStats struct {
	Path       string `json:"path"`
	Title      string `json:"title"`
	VisitCount int    `json:"visit_count"`
}

// DomainPathStats はドメイン・パス別の統計情報
type DomainPathStats struct {
	Domain     string      `json:"domain"`
	TotalCount int         `json:"total_count"`
	Paths      []PathStats `json:"paths,omitempty"`
	HasPaths   bool        `json:"has_paths"`
	OtherCount int         `json:"other_count,omitempty"`
}

// ContentStats はコンテンツ（URL単位）の統計情報
type ContentStats struct {
	URL        string `json:"url"`
	Title      string `json:"title"`
	Path       string `json:"path"`
	VisitCount int    `json:"visit_count"`
}

// SearchFilter は検索・フィルタ条件を表す
type SearchFilter struct {
	Keyword       string
	Domain        string
	From          time.Time
	To            time.Time
	IgnoreDomains []string
}

// AnalysisResult は分析結果全体を表す
type AnalysisResult struct {
	TotalVisits  int            `json:"total_visits"`
	RecentVisits []HistoryVisit `json:"recent_visits,omitempty"`
	DomainStats  []DomainStats  `json:"domain_stats,omitempty"`
	HourlyStats  []HourlyStats  `json:"hourly_stats,omitempty"`
	DailyStats   []DailyStats   `json:"daily_stats,omitempty"`
	TopPages     []PageStats    `json:"top_pages,omitempty"`

	// browserName はテキスト出力の見出しに使うブラウザ名
	browserName string
}

// Config はアプリケーション設定を表す
type Config struct {
	// 表示件数
	Limit       int
	DomainLimit int
	Days        int

	// 表示オプション
	ShowHistory  bool
	ShowDomains  bool
	ShowHourly   bool
	ShowDaily    bool
	ShowTopPages bool

	// ふりかえりレポートの種類（week、month）。空なら出力しない
	Report string

	// フィルタ
	Filter SearchFilter

	// 出力形式
	JSONOutput bool
	CSVOutput  bool
	TSVOutput  bool
	OutputFile string

	// モード
	Interactive bool
	Serve       bool
	Host        string
	Port        int

	// 履歴の取得元
	Browser string
	Profile string

	// 保存した履歴の管理
	ImportOnly bool
	Delete     bool
	AssumeYes  bool
}

// exitWithError はエラーメッセージを出力して終了する
func exitWithError(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, format, args...)
	os.Exit(1)
}

// visit_time を通常の時刻（端末のタイムゾーン）に変換
func convertCoreDataTimestamp(timestamp float64) time.Time {
	return coreDataEpoch.Add(time.Duration(timestamp * float64(time.Second))).Local()
}

// parseDate は YYYY-MM-DD を端末のタイムゾーンの0時として解釈する
func parseDate(s string) (time.Time, error) {
	return time.ParseInLocation(TimeFormatDate, s, time.Local)
}

// getDBPath はSafari履歴DBのパスを取得
func getDBPath() (string, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("ホームディレクトリの取得に失敗: %w", err)
	}
	return filepath.Join(homeDir, SafariHistoryPath), nil
}

// openDB は履歴DBを読み取り専用で開き、読み取れることを確認する
func openDB(dbPath string) (*sql.DB, error) {
	// SQLiteのエラーでは原因を区別しにくいため、先にファイルとして開いて確かめる
	f, err := os.Open(dbPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("履歴のファイルが見つかりません: %s", dbPath)
	case errors.Is(err, fs.ErrPermission):
		return nil, fmt.Errorf("履歴のファイルを読む権限がありません: %s\n%s", dbPath, fullDiskAccessHelp)
	case err != nil:
		return nil, fmt.Errorf("データベースを開けませんでした: %w", err)
	}
	_ = f.Close()

	// mode=ro は file: で始まるURIで指定したときだけ有効になる
	dsn := url.URL{Scheme: "file", Path: dbPath, RawQuery: SQLiteReadOnlyQuery}
	db, err := sql.Open(SQLiteDriver, dsn.String())
	if err != nil {
		return nil, fmt.Errorf("データベースを開けませんでした: %w", err)
	}

	// sql.Open は接続しないため、実際に読めるかをここで確かめる
	var version int
	if err := db.QueryRow("PRAGMA schema_version").Scan(&version); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("データベースを読み取れませんでした: %w", err)
	}
	return db, nil
}

// fullDiskAccessHelp は権限エラーのときに表示する案内
const fullDiskAccessHelp = `macOSでは、ターミナルに「フルディスクアクセス」の許可が必要です。
  1. 「システム設定」>「プライバシーとセキュリティ」>「フルディスクアクセス」を開く
  2. お使いのターミナルをオンにする
  3. ターミナルを再起動して、もう一度実行する`

// convertToTimestamp は時刻をCore Data timestamp形式に変換
func convertToTimestamp(t time.Time) float64 {
	return t.Sub(coreDataEpoch).Seconds()
}

// extractDomain はURLからドメイン（ホスト名）を抽出する
// domain_expansionがNULLまたは空の場合のフォールバック用
func extractDomain(urlStr string) string {
	// プロトコル部分を探す
	start := strings.Index(urlStr, "://")
	if start == -1 {
		return ""
	}
	start += 3

	// ホスト部分の終わりを探す（パス、クエリ、ポートのいずれか）
	rest := urlStr[start:]
	end := len(rest)
	for i, c := range rest {
		if c == '/' || c == '?' || c == ':' || c == '#' {
			end = i
			break
		}
	}

	return rest[:end]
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

// getRecentVisits は最近の訪問履歴を取得
func getRecentVisits(db *sql.DB, limit int, filter SearchFilter) ([]HistoryVisit, error) {
	// イグノアリストがある場合、多めに取得してGoでフィルタ
	fetchLimit := limit
	if len(filter.IgnoreDomains) > 0 {
		fetchLimit = limit * 3 // フィルタ後にlimit件取得できるよう多めに
	}

	qb := NewQueryBuilder(historyBaseQuery).
		WithFilter(filter).
		OrderByDesc("hv.visit_time").
		Limit(fetchLimit)

	query, args := qb.Build()
	visits, err := executeHistoryQuery(db, query, args)
	if err != nil {
		return nil, err
	}

	// イグノアリストでフィルタ（URLから抽出したドメインも考慮）
	if len(filter.IgnoreDomains) > 0 {
		var filtered []HistoryVisit
		for _, v := range visits {
			if !shouldIgnoreDomain(v.Domain, filter.IgnoreDomains) {
				filtered = append(filtered, v)
				if len(filtered) >= limit {
					break
				}
			}
		}
		return filtered, nil
	}

	return visits, nil
}

// executeHistoryQuery は履歴クエリを実行して結果を返す
func executeHistoryQuery(db *sql.DB, query string, args []interface{}) ([]HistoryVisit, error) {
	rows, err := db.Query(query, args...)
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
	return visits, nil
}

// ドメイン統計用のベースクエリ（ほかの統計と同じく history_visits の件数を数える）
const domainStatsBaseQuery = `
	SELECT hi.url, COUNT(*)
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// getDomainStats はドメイン別の訪問統計を取得（URLからドメインを抽出）
func getDomainStats(db *sql.DB, limit int, filter SearchFilter) ([]DomainStats, error) {
	qb := NewQueryBuilder(domainStatsBaseQuery).WithFilter(filter).GroupBy("hi.id")
	query, args := qb.Build()

	rows, err := db.Query(query, args...)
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

// shouldIgnoreDomain はドメインがイグノアリストに含まれるかチェック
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

// extractPath はURLからパス部分を抽出（クエリパラメータは除外）
func extractPath(urlStr string) string {
	// プロトコル部分を探す
	start := strings.Index(urlStr, "://")
	if start == -1 {
		return "/"
	}
	start += 3

	// ホスト部分の終わり（パスの開始）を探す
	rest := urlStr[start:]
	pathStart := strings.Index(rest, "/")
	if pathStart == -1 {
		return "/"
	}

	pathPart := rest[pathStart:]

	// クエリパラメータとフラグメントを除去
	if idx := strings.Index(pathPart, "?"); idx != -1 {
		pathPart = pathPart[:idx]
	}
	if idx := strings.Index(pathPart, "#"); idx != -1 {
		pathPart = pathPart[:idx]
	}

	// 末尾のスラッシュを除去（ルートパスは除く）
	if len(pathPart) > 1 && pathPart[len(pathPart)-1] == '/' {
		pathPart = pathPart[:len(pathPart)-1]
	}

	return pathPart
}

// 特殊なTLD（複合TLD）のリスト
var specialTLDs = []string{
	"co.jp", "or.jp", "ne.jp", "ac.jp", "go.jp", "gr.jp", "ed.jp",
	"co.uk", "org.uk", "gov.uk", "ac.uk",
	"com.au", "net.au", "org.au", "gov.au",
	"com.br", "org.br", "gov.br", "net.br",
}

// extractBaseDomain はベースドメイン（サブドメインを除去）を抽出
func extractBaseDomain(domain string) string {
	if domain == "" {
		return ""
	}

	parts := strings.Split(domain, ".")
	if len(parts) <= 2 {
		return domain
	}

	// 特殊TLDをチェック
	for _, tld := range specialTLDs {
		suffix := "." + tld
		if strings.HasSuffix(domain, suffix) {
			// 特殊TLDの前の部分を含める
			tldParts := strings.Split(tld, ".")
			if len(parts) > len(tldParts) {
				return strings.Join(parts[len(parts)-len(tldParts)-1:], ".")
			}
			return domain
		}
	}

	// 通常のドメイン: 最後の2つの部分を返す
	return strings.Join(parts[len(parts)-2:], ".")
}

// getDomainPathStats はドメイン・パス別の訪問統計を取得
func getDomainPathStats(db *sql.DB, limit, pathLimit int, filter SearchFilter) ([]DomainPathStats, error) {
	// URLとvisit_count、最新タイトルを取得
	query := `
		SELECT hi.url, hi.visit_count,
			COALESCE((SELECT hv.title FROM history_visits hv
				WHERE hv.history_item = hi.id
				ORDER BY hv.visit_time DESC LIMIT 1), '') as latest_title
		FROM history_items hi`

	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("ドメイン・パス統計の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	// ドメインごとにパス統計を集計
	type pathInfo struct {
		title      string
		visitCount int
	}
	domainPaths := make(map[string]map[string]*pathInfo)
	domainTotals := make(map[string]int)

	for rows.Next() {
		var url string
		var visitCount int
		var title string
		if err := rows.Scan(&url, &visitCount, &title); err != nil {
			return nil, fmt.Errorf("行の読み取りに失敗: %w", err)
		}

		domain := extractDomain(url)
		if domain == "" {
			continue
		}
		baseDomain := extractBaseDomain(domain)

		// イグノアリストチェック
		if shouldIgnoreDomain(baseDomain, filter.IgnoreDomains) {
			continue
		}

		path := extractPath(url)

		if domainPaths[baseDomain] == nil {
			domainPaths[baseDomain] = make(map[string]*pathInfo)
		}
		if domainPaths[baseDomain][path] == nil {
			domainPaths[baseDomain][path] = &pathInfo{title: title}
		}
		domainPaths[baseDomain][path].visitCount += visitCount
		// タイトルが空でなければ更新
		if title != "" {
			domainPaths[baseDomain][path].title = title
		}
		domainTotals[baseDomain] += visitCount
	}

	// DomainPathStats形式に変換
	var stats []DomainPathStats
	for domain, paths := range domainPaths {
		ds := DomainPathStats{
			Domain:     domain,
			TotalCount: domainTotals[domain],
			HasPaths:   len(paths) > 1,
		}

		// パスをスライスに変換してソート
		var pathStats []PathStats
		for path, info := range paths {
			pathStats = append(pathStats, PathStats{
				Path:       path,
				Title:      info.title,
				VisitCount: info.visitCount,
			})
		}
		sort.Slice(pathStats, func(i, j int) bool {
			return pathStats[i].VisitCount > pathStats[j].VisitCount
		})

		// pathLimit件に制限
		if len(pathStats) > pathLimit {
			for _, ps := range pathStats[pathLimit:] {
				ds.OtherCount += ps.VisitCount
			}
			pathStats = pathStats[:pathLimit]
		}

		ds.Paths = pathStats
		stats = append(stats, ds)
	}

	// TotalCountでソート
	sort.Slice(stats, func(i, j int) bool {
		return stats[i].TotalCount > stats[j].TotalCount
	})

	// limitで制限
	if limit > 0 && len(stats) > limit {
		stats = stats[:limit]
	}

	return stats, nil
}

// getContentStatsByDomain は指定ドメインのコンテンツ統計を取得
func getContentStatsByDomain(db *sql.DB, domain string, limit int) ([]ContentStats, int, error) {
	// URLとvisit_count、最新タイトルを取得
	query := `
		SELECT hi.url, hi.visit_count,
			COALESCE((SELECT hv.title FROM history_visits hv
				WHERE hv.history_item = hi.id
				ORDER BY hv.visit_time DESC LIMIT 1), '') as latest_title
		FROM history_items hi`

	rows, err := db.Query(query)
	if err != nil {
		return nil, 0, fmt.Errorf("コンテンツ統計の取得に失敗: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var contents []ContentStats
	total := 0

	for rows.Next() {
		var url string
		var visitCount int
		var title string
		if err := rows.Scan(&url, &visitCount, &title); err != nil {
			return nil, 0, fmt.Errorf("行の読み取りに失敗: %w", err)
		}

		urlDomain := extractDomain(url)
		if urlDomain == "" {
			continue
		}
		baseDomain := extractBaseDomain(urlDomain)

		// 指定ドメインのみ
		if baseDomain != domain {
			continue
		}

		path := extractPath(url)
		contents = append(contents, ContentStats{
			URL:        url,
			Title:      title,
			Path:       path,
			VisitCount: visitCount,
		})
		total += visitCount
	}

	// 訪問数でソート
	sort.Slice(contents, func(i, j int) bool {
		return contents[i].VisitCount > contents[j].VisitCount
	})

	// limitで制限
	if limit > 0 && len(contents) > limit {
		contents = contents[:limit]
	}

	return contents, total, nil
}

// 訪問時刻取得用のベースクエリ
const visitTimeBaseQuery = `
	SELECT hv.visit_time FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// getHourlyStats は時間帯別の訪問統計を取得
func getHourlyStats(db *sql.DB, filter SearchFilter) ([]HourlyStats, error) {
	qb := NewQueryBuilder(visitTimeBaseQuery).WithFilter(filter)
	query, args := qb.Build()

	rows, err := db.Query(query, args...)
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

	var stats []HourlyStats
	for hour := 0; hour < 24; hour++ {
		stats = append(stats, HourlyStats{
			Hour:       hour,
			VisitCount: hourCounts[hour],
		})
	}
	return stats, nil
}

// getDailyStats は日別の訪問統計を取得（過去N日間）
func getDailyStats(db *sql.DB, days int, filter SearchFilter) ([]DailyStats, error) {
	qb := NewQueryBuilder(visitTimeBaseQuery).WithFilter(filter)
	query, args := qb.Build()

	rows, err := db.Query(query, args...)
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

// getTotalVisits は総訪問数を取得
func getTotalVisits(db *sql.DB) (int, error) {
	var count int
	err := db.QueryRow("SELECT COUNT(*) FROM history_visits").Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("総訪問数の取得に失敗: %w", err)
	}
	return count, nil
}

// writeCSV はCSV/TSV形式で結果を出力
func writeCSV(w io.Writer, result AnalysisResult, showHistory, showDomains, showHourly, showDaily bool, delimiter rune) error {
	writer := csv.NewWriter(w)
	writer.Comma = delimiter
	defer writer.Flush()

	// 履歴一覧
	if showHistory && len(result.RecentVisits) > 0 {
		if err := writer.Write([]string{"visit_time", "title", "domain", "url"}); err != nil {
			return err
		}
		for _, v := range result.RecentVisits {
			record := []string{
				v.VisitTime.Format(TimeFormatFull),
				v.Title,
				v.Domain,
				v.URL,
			}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
	}

	// ドメイン統計
	if showDomains && len(result.DomainStats) > 0 {
		if showHistory && len(result.RecentVisits) > 0 {
			if err := writer.Write([]string{}); err != nil {
				return err
			}
		}
		if err := writer.Write([]string{"domain", "visit_count"}); err != nil {
			return err
		}
		for _, s := range result.DomainStats {
			record := []string{s.Domain, fmt.Sprintf("%d", s.VisitCount)}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
	}

	// 時間帯統計
	if showHourly && len(result.HourlyStats) > 0 {
		if (showHistory && len(result.RecentVisits) > 0) || (showDomains && len(result.DomainStats) > 0) {
			if err := writer.Write([]string{}); err != nil {
				return err
			}
		}
		if err := writer.Write([]string{"hour", "visit_count"}); err != nil {
			return err
		}
		for _, s := range result.HourlyStats {
			record := []string{fmt.Sprintf("%02d:00", s.Hour), fmt.Sprintf("%d", s.VisitCount)}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
	}

	// 日別統計
	if showDaily && len(result.DailyStats) > 0 {
		if (showHistory && len(result.RecentVisits) > 0) || (showDomains && len(result.DomainStats) > 0) || (showHourly && len(result.HourlyStats) > 0) {
			if err := writer.Write([]string{}); err != nil {
				return err
			}
		}
		if err := writer.Write([]string{"date", "visit_count"}); err != nil {
			return err
		}
		for _, s := range result.DailyStats {
			record := []string{s.Date, fmt.Sprintf("%d", s.VisitCount)}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
	}

	// ページ別ランキング（-top-pages のときだけ結果に入る）
	if len(result.TopPages) > 0 {
		if (showHistory && len(result.RecentVisits) > 0) || (showDomains && len(result.DomainStats) > 0) || (showHourly && len(result.HourlyStats) > 0) || (showDaily && len(result.DailyStats) > 0) {
			if err := writer.Write([]string{}); err != nil {
				return err
			}
		}
		if err := writer.Write([]string{"title", "url", "domain", "visit_count", "last_visit"}); err != nil {
			return err
		}
		for _, p := range result.TopPages {
			record := []string{p.Title, p.URL, p.Domain, fmt.Sprintf("%d", p.VisitCount), p.LastVisit.Format(TimeFormatFull)}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
	}

	return nil
}

// printTextOutput はテキスト形式で結果を出力
func printTextOutput(result AnalysisResult, showHistory, showDomains, showHourly, showDaily bool) {
	fmt.Printf("\n📊 %s 履歴分析結果\n", result.browserName)
	fmt.Printf("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n")
	fmt.Printf("総訪問数: %d\n\n", result.TotalVisits)

	if showHistory && len(result.RecentVisits) > 0 {
		fmt.Printf("📝 最近の訪問履歴\n")
		fmt.Printf("─────────────────────────────────────────\n")
		for _, v := range result.RecentVisits {
			title := v.Title
			if title == "" {
				title = "(タイトルなし)"
			}
			title = truncateText(title, TitleTruncateLength)
			fmt.Printf("  %s  %s\n", v.VisitTime.Format(TimeFormatDateTime), title)
			if v.Domain != "" {
				fmt.Printf("              📍 %s\n", v.Domain)
			}
		}
		fmt.Println()
	}

	if showDomains && len(result.DomainStats) > 0 {
		fmt.Printf("🌐 ドメイン別訪問数 (Top %d)\n", len(result.DomainStats))
		fmt.Printf("─────────────────────────────────────────\n")
		maxCount := result.DomainStats[0].VisitCount
		for _, s := range result.DomainStats {
			barLen := int(float64(s.VisitCount) / float64(maxCount) * BarChartWidth)
			bar := strings.Repeat("█", barLen)
			fmt.Printf("  %-20s %s %d\n", s.Domain, bar, s.VisitCount)
		}
		fmt.Println()
	}

	if showHourly && len(result.HourlyStats) > 0 {
		fmt.Printf("⏰ 時間帯別訪問数\n")
		fmt.Printf("─────────────────────────────────────────\n")
		maxCount := 0
		for _, s := range result.HourlyStats {
			if s.VisitCount > maxCount {
				maxCount = s.VisitCount
			}
		}
		for _, s := range result.HourlyStats {
			barLen := 0
			if maxCount > 0 {
				barLen = int(float64(s.VisitCount) / float64(maxCount) * BarChartWidth)
			}
			bar := strings.Repeat("█", barLen)
			fmt.Printf("  %02d:00  %s %d\n", s.Hour, bar, s.VisitCount)
		}
		fmt.Println()
	}

	if showDaily && len(result.DailyStats) > 0 {
		fmt.Printf("📅 日別訪問数 (過去%d日間)\n", len(result.DailyStats))
		fmt.Printf("─────────────────────────────────────────\n")
		maxCount := 0
		for _, s := range result.DailyStats {
			if s.VisitCount > maxCount {
				maxCount = s.VisitCount
			}
		}
		for _, s := range result.DailyStats {
			barLen := 0
			if maxCount > 0 {
				barLen = int(float64(s.VisitCount) / float64(maxCount) * BarChartWidth)
			}
			bar := strings.Repeat("█", barLen)
			fmt.Printf("  %s  %s %d\n", s.Date, bar, s.VisitCount)
		}
		fmt.Println()
	}

	if len(result.TopPages) > 0 {
		fmt.Printf("⭐ よく見るページ (Top %d)\n", len(result.TopPages))
		fmt.Printf("─────────────────────────────────────────\n")
		for i, p := range result.TopPages {
			title := p.Title
			if title == "" {
				title = "(タイトルなし)"
			}
			fmt.Printf("  %2d. %s\n", i+1, truncateText(title, TitleTruncateLength))
			fmt.Printf("      %d回  最後に見た日時: %s\n", p.VisitCount, p.LastVisit.Format(TimeFormatDateTime))
			fmt.Printf("      %s\n", p.URL)
		}
		fmt.Println()
	}
}

// isFlagSet はフラグがコマンドラインで明示的に指定されたかを返す
func isFlagSet(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// parseFlags はコマンドラインフラグを解析してConfigを返す
func parseFlags() Config {
	// コマンドラインフラグの定義
	jsonOutput := flag.Bool("json", false, "JSON形式で出力")
	limit := flag.Int("limit", DefaultHistoryLimit, "表示する履歴とよく見るページの件数")
	domainLimit := flag.Int("domains", DefaultDomainLimit, "表示するドメイン統計の件数")
	days := flag.Int("days", DefaultDailyDays, "日別統計の対象日数")

	showHistory := flag.Bool("history", false, "履歴一覧を表示")
	showDomains := flag.Bool("domain-stats", false, "ドメイン別統計を表示")
	showHourly := flag.Bool("hourly", false, "時間帯別統計を表示")
	showDaily := flag.Bool("daily", false, "日別統計を表示")
	showTopPages := flag.Bool("top-pages", false, "よく見るページのランキングを表示")
	report := flag.String("report", "", "ふりかえりレポートをMarkdownで出力（week または month）")
	showAll := flag.Bool("all", false, "全ての分析結果を表示")

	// 検索・フィルタオプション
	search := flag.String("search", "", "キーワード検索（URL・タイトル）")
	domain := flag.String("domain", "", "ドメインでフィルタ")
	fromDate := flag.String("from", "", "開始日（YYYY-MM-DD）")
	toDate := flag.String("to", "", "終了日（YYYY-MM-DD）")
	today := flag.Bool("today", false, "今日の履歴に絞る")
	yesterday := flag.Bool("yesterday", false, "昨日の履歴に絞る")
	since := flag.String("since", "", "現在からさかのぼる期間（例: 12h、7d、2w）")

	// エクスポートオプション
	csvOutput := flag.Bool("csv", false, "CSV形式で出力")
	tsvOutput := flag.Bool("tsv", false, "TSV形式で出力")
	outputFile := flag.String("output", "", "出力ファイルパス")

	// インタラクティブモード
	interactive := flag.Bool("interactive", false, "インタラクティブモードで起動")
	flag.BoolVar(interactive, "i", false, "インタラクティブモードで起動（-interactiveの短縮形）")

	// Webサーバーモード
	serve := flag.Bool("serve", false, "Webサーバーモードで起動")
	host := flag.String("host", DefaultWebHost, "Webサーバーの待ち受けアドレス")
	port := flag.Int("port", DefaultWebPort, "Webサーバーのポート番号")

	// 履歴の取得元
	browser := flag.String("browser", DefaultBrowser, "見るブラウザ（chrome または safari）")
	profile := flag.String("profile", "", "Chromeのプロファイルのフォルダ名（省略時は "+DefaultChromeProfile+"）")

	// 保存した履歴の管理
	importOnly := flag.Bool("import", false, "Chromeの履歴を保存先に取り込むだけで終了")
	deleteVisits := flag.Bool("delete", false, "条件に合う履歴を、histの保存先から削除（Chrome側は変更しない）")
	assumeYes := flag.Bool("yes", false, "-delete の確認を省略")

	// イグノアリスト管理
	ignoreAdd := flag.String("ignore-add", "", "ドメインをイグノアリストに追加")
	ignoreRemove := flag.String("ignore-remove", "", "ドメインをイグノアリストから削除")
	ignoreList := flag.Bool("ignore-list", false, "イグノアリストを表示")
	noIgnore := flag.Bool("no-ignore", false, "イグノアリストを無視して実行")

	showVersion := flag.Bool("version", false, "バージョンを表示")

	flag.Parse()

	if *showVersion {
		fmt.Println(versionString())
		os.Exit(0)
	}

	// イグノアリスト管理コマンドの処理
	if *ignoreList {
		if err := PrintIgnoreList(); err != nil {
			exitWithError("エラー: %v\n", err)
		}
		os.Exit(0)
	}
	if *ignoreAdd != "" {
		if err := AddToIgnoreList(*ignoreAdd); err != nil {
			exitWithError("エラー: %v\n", err)
		}
		fmt.Printf("イグノアリストに追加しました: %s\n", *ignoreAdd)
		os.Exit(0)
	}
	if *ignoreRemove != "" {
		if err := RemoveFromIgnoreList(*ignoreRemove); err != nil {
			exitWithError("エラー: %v\n", err)
		}
		fmt.Printf("イグノアリストから削除しました: %s\n", *ignoreRemove)
		os.Exit(0)
	}

	// フィルタ条件を構築
	var filter SearchFilter
	filter.Keyword = *search
	filter.Domain = *domain

	now := time.Now()
	from, to, err := periodOptions{
		From:      *fromDate,
		To:        *toDate,
		Today:     *today,
		Yesterday: *yesterday,
		Since:     *since,
	}.resolve(now)
	if err != nil {
		exitWithError("エラー: %v\n", err)
	}
	filter.From = from
	filter.To = to

	if *report != "" {
		if _, ok := reportKinds[*report]; !ok {
			exitWithError("エラー: -report には week または month を指定してください: %q\n", *report)
		}
		if !from.IsZero() {
			exitWithError("エラー: -report の期間は、最終日を -to で指定してください\n")
		}
		if *jsonOutput || *csvOutput || *tsvOutput {
			exitWithError("エラー: -report はMarkdownだけに対応しています\n")
		}
	}

	// 期間の指定があり -days の指定がなければ、日別統計もその期間全体を対象にする
	if !from.IsZero() && !isFlagSet("days") {
		*days = daysCovering(from, now)
	}

	// イグノアリストを読み込み
	if !*noIgnore {
		ignoreDomains, err := LoadIgnoreList()
		if err != nil {
			exitWithError("エラー: イグノアリストの読み込みに失敗: %v\n", err)
		}
		filter.IgnoreDomains = ignoreDomains
	}

	// 表示オプションの正規化
	history := *showHistory
	domains := *showDomains
	hourly := *showHourly
	daily := *showDaily
	topPages := *showTopPages

	// -all が指定された場合は全て表示
	if *showAll {
		history = true
		domains = true
		hourly = true
		daily = true
		topPages = true
	}

	// 何も指定されていない場合はデフォルトで履歴を表示
	if !history && !domains && !hourly && !daily && !topPages {
		history = true
	}

	config := Config{
		Limit:        *limit,
		DomainLimit:  *domainLimit,
		Days:         *days,
		ShowHistory:  history,
		ShowDomains:  domains,
		ShowHourly:   hourly,
		ShowDaily:    daily,
		ShowTopPages: topPages,
		Report:       *report,
		Filter:       filter,
		JSONOutput:   *jsonOutput,
		CSVOutput:    *csvOutput,
		TSVOutput:    *tsvOutput,
		OutputFile:   *outputFile,
		Interactive:  *interactive,
		Serve:        *serve,
		Host:         *host,
		Port:         *port,
		Browser:      *browser,
		Profile:      *profile,
		ImportOnly:   *importOnly,
		Delete:       *deleteVisits,
		AssumeYes:    *assumeYes,
	}
	if err := config.normalizeBrowser(); err != nil {
		exitWithError("エラー: %v\n", err)
	}
	return config
}

// setupDatabase はデータベース接続を確立する
func setupDatabase() (*sql.DB, error) {
	dbPath, err := getDBPath()
	if err != nil {
		return nil, err
	}
	return openDB(dbPath)
}

// runInteractiveOrWebMode はインタラクティブまたはWebモードを実行する
func runInteractiveOrWebMode(source *historySource, config Config) error {
	if config.Interactive {
		return runInteractiveMode(source, config.Filter)
	}
	if config.Serve {
		server, err := NewWebServer(source, config.Host, config.Port)
		if err != nil {
			return err
		}
		return server.Start()
	}
	return nil
}

// runCLIMode はCLIモードで分析を実行する
func runCLIMode(source *historySource, config Config) error {
	db := source.db
	if config.Report != "" {
		return runReport(db, config)
	}

	result := AnalysisResult{browserName: source.name}
	var err error

	// 条件に合う総訪問数を取得
	result.TotalVisits, err = getFilteredVisitCount(db, config.Filter)
	if err != nil {
		return fmt.Errorf("総訪問数の取得に失敗: %w", err)
	}

	// 各種統計を取得
	if config.ShowHistory {
		result.RecentVisits, err = getRecentVisits(db, config.Limit, config.Filter)
		if err != nil {
			return fmt.Errorf("履歴の取得に失敗: %w", err)
		}
	}

	if config.ShowDomains {
		result.DomainStats, err = getDomainStats(db, config.DomainLimit, config.Filter)
		if err != nil {
			return fmt.Errorf("ドメイン統計の取得に失敗: %w", err)
		}
	}

	if config.ShowHourly {
		result.HourlyStats, err = getHourlyStats(db, config.Filter)
		if err != nil {
			return fmt.Errorf("時間帯統計の取得に失敗: %w", err)
		}
	}

	if config.ShowDaily {
		result.DailyStats, err = getDailyStats(db, config.Days, config.Filter)
		if err != nil {
			return fmt.Errorf("日別統計の取得に失敗: %w", err)
		}
	}

	if config.ShowTopPages {
		result.TopPages, err = getTopPages(db, config.Limit, config.Filter)
		if err != nil {
			return fmt.Errorf("ページ別統計の取得に失敗: %w", err)
		}
	}

	// 出力処理
	return outputResult(result, config)
}

// outputResult は結果を指定された形式で出力する
func outputResult(result AnalysisResult, config Config) error {
	// 出力先を決定
	var output io.Writer = os.Stdout
	if config.OutputFile != "" {
		f, err := os.Create(config.OutputFile)
		if err != nil {
			return fmt.Errorf("ファイル作成エラー: %w", err)
		}
		defer func() { _ = f.Close() }()
		output = f
	}

	// 出力形式に応じて出力
	switch {
	case config.JSONOutput:
		encoder := json.NewEncoder(output)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(result); err != nil {
			return fmt.Errorf("JSON出力エラー: %w", err)
		}
	case config.CSVOutput:
		if err := writeCSV(output, result, config.ShowHistory, config.ShowDomains, config.ShowHourly, config.ShowDaily, ','); err != nil {
			return fmt.Errorf("CSV出力エラー: %w", err)
		}
	case config.TSVOutput:
		if err := writeCSV(output, result, config.ShowHistory, config.ShowDomains, config.ShowHourly, config.ShowDaily, '\t'); err != nil {
			return fmt.Errorf("TSV出力エラー: %w", err)
		}
	default:
		printTextOutput(result, config.ShowHistory, config.ShowDomains, config.ShowHourly, config.ShowDaily)
	}

	return nil
}

func main() {
	config := parseFlags()

	// 保存した履歴の管理だけを行うモード
	if config.ImportOnly || config.Delete {
		if err := runArchiveCommand(config, os.Stdin, os.Stdout); err != nil {
			exitWithError("エラー: %v\n", err)
		}
		return
	}

	source, err := openHistorySource(config)
	if err != nil {
		exitWithError("エラー: %v\n", err)
	}
	defer func() { _ = source.Close() }()

	// インタラクティブまたはWebモード
	if config.Interactive || config.Serve {
		if err := runInteractiveOrWebMode(source, config); err != nil {
			exitWithError("エラー: %v\n", err)
		}
		return
	}

	// CLIモード
	if err := runCLIMode(source, config); err != nil {
		exitWithError("エラー: %v\n", err)
	}
}
