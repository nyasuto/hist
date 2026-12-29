package main

import (
	"bytes"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web/templates/*.html
var templatesFS embed.FS

//go:embed web/static/*
var staticFS embed.FS

// webFS は /static/... のURLと対応するよう、web/ を起点にした静的ファイル
var webFS = func() fs.FS {
	sub, err := fs.Sub(staticFS, "web")
	if err != nil {
		panic(err)
	}
	return sub
}()

// テンプレート関数
var templateFuncs = template.FuncMap{
	"formatTime": func(t time.Time) string {
		return t.Format(TimeFormatFull)
	},
	"formatDate": func(t time.Time) string {
		return t.Format(TimeFormatDate)
	},
	"truncate": func(s string, length int) string {
		return truncateText(s, length)
	},
	"percentage": func(count, max int) float64 {
		if max == 0 {
			return 0
		}
		return float64(count) / float64(max) * 100
	},
	"contains": slices.Contains[[]string],
	"bar":      newBar,
	"pageLink": newPageLink,
	"periods":  func() []webPeriod { return webPeriods },
}

// barData は棒グラフ1本分の表示内容
type barData struct {
	Percent float64
	Color   string
}

// newBar は最大値に対する割合で棒の長さを決める
func newBar(count, max int, color string) barData {
	if max == 0 {
		return barData{Color: color}
	}
	return barData{Percent: float64(count) / float64(max) * 100, Color: color}
}

// pageLinkData は元のページへのリンクの表示内容
type pageLinkData struct {
	URL   string // 開けないURL（javascript: など）では空
	Label string
}

// newPageLink は元のページへのリンクを作る。タイトルがなければ fallback を表示する
func newPageLink(pageURL, title, fallback string) pageLinkData {
	link := pageLinkData{Label: title}
	if title == "" {
		link.Label = fallback
	}
	// 履歴には javascript: などのURLも入りうるので、Webページだけを開けるようにする
	if u, err := url.Parse(pageURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		link.URL = pageURL
	}
	return link
}

// pageBase は全ページに共通の表示内容
type pageBase struct {
	Title  string // タブに出すページ名
	Active string // メニューで選択中にする項目
	Period string // ページを移っても引き継ぐ期間
}

// WebServer はWebサーバーの構造体
type WebServer struct {
	db            *sql.DB
	source        *historySource
	templates     *template.Template
	host          string
	port          int
	ignoreDomains []string
	noIgnore      bool
	archivePath   string // イグノアリストのページの保存先

	ignoreMu   sync.RWMutex
	ignoreURLs []string
}

// NewWebServer は新しいWebServerを作成
func NewWebServer(source *historySource, config Config) (*WebServer, error) {
	tmpl, err := template.New("").Funcs(templateFuncs).Funcs(template.FuncMap{
		"browserName": func() string { return source.name },
	}).ParseFS(templatesFS, "web/templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("テンプレートの解析に失敗: %w", err)
	}

	archivePath, err := getArchivePath()
	if err != nil {
		return nil, err
	}

	return &WebServer{
		db:            source.db,
		source:        source,
		templates:     tmpl,
		host:          config.Host,
		port:          config.Port,
		ignoreDomains: config.Filter.IgnoreDomains,
		noIgnore:      config.NoIgnore,
		archivePath:   archivePath,
		ignoreURLs:    config.Filter.IgnoreURLs,
	}, nil
}

// isLoopbackHost はこの端末自身を指すホスト名・IPアドレスかを判定する
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// requireLoopbackHost はHostヘッダーがこの端末以外を指すリクエストを拒否する
// 外部サイトがDNSを書き換えてブラウザ経由で履歴を読み取る攻撃（DNSリバインディング）を防ぐ
func requireLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if !isLoopbackHost(strings.Trim(host, "[]")) {
			http.Error(w, "許可されていないホストです", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy は、hist自身が配るファイルだけを使えるようにする指定
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
	"form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// securityHeaders は外部のスクリプトの実行や、履歴の画面の埋め込みを防ぐヘッダーを付ける
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// 外部には送らない。no-referrer だと、hist自身のフォームの送信元（Origin）も分からなくなる
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// handler はルーティングを設定したハンドラーを返す
func (s *WebServer) handler() http.Handler {
	mux := http.NewServeMux()

	// ページハンドラー
	mux.HandleFunc("/", s.handleDashboard)
	mux.HandleFunc("/domain", s.handleDomainDetail)
	mux.HandleFunc("/history", s.handleHistory)
	mux.HandleFunc("/history/export", s.handleExport)
	mux.HandleFunc("/stats", s.handleStatsPage)
	mux.HandleFunc("GET /ignore", s.handleIgnoreList)
	mux.HandleFunc("POST /ignore", s.handleIgnoreAdd)
	mux.HandleFunc("POST /ignore/remove", s.handleIgnoreRemove)

	// APIハンドラー
	mux.HandleFunc("/api/stats", s.handleAPIStats)
	mux.HandleFunc("/api/stats/hourly", s.handleAPIStatsHourly)
	mux.HandleFunc("/api/stats/daily", s.handleAPIStatsDaily)
	mux.HandleFunc("/api/history", s.handleAPIHistory)
	mux.HandleFunc("/api/domains", s.handleAPIDomains)

	// 静的ファイル
	mux.Handle("/static/", http.FileServer(http.FS(webFS)))

	// ほかのサイトのページから、イグノアリストを変えられないようにする
	handler := securityHeaders(http.NewCrossOriginProtection().Handler(s.refreshHistory(mux)))
	if isLoopbackHost(s.host) {
		return requireLoopbackHost(handler)
	}
	return handler
}

// refreshHistory はページを開いたとき、前回から時間がたっていれば最新の履歴を取り込む
func (s *WebServer) refreshHistory(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			// 取り込めなくても、保存済みの履歴は表示する
			if err := s.source.refresh(refreshInterval); err != nil {
				log.Printf("警告: 新しい履歴を取り込めませんでした: %v", err)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// Start はWebサーバーを起動
func (s *WebServer) Start() error {
	addr := net.JoinHostPort(s.host, strconv.Itoa(s.port))
	if isLoopbackHost(s.host) {
		log.Printf("Web server starting at http://localhost:%d", s.port)
	} else {
		log.Printf("Web server starting at %s", addr)
		log.Printf("警告: 同じネットワークのほかの端末からも、認証なしで閲覧履歴を見たり、イグノアリストを変えたりできます")
	}
	return http.ListenAndServe(addr, s.handler())
}

// render はページを組み立ててから返す。途中で失敗したときに、書きかけのページを返さない
func (s *WebServer) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.templates.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("エラー: ページの表示に失敗: %v", err)
		http.Error(w, "ページの表示に失敗しました", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// ErrorPageData はエラーページ用のデータ
type ErrorPageData struct {
	pageBase
	Message string
	Detail  string
}

// renderError は読み込みに失敗したことをページで伝える
func (s *WebServer) renderError(w http.ResponseWriter, err error) {
	log.Printf("エラー: %v", err)
	s.render(w, http.StatusInternalServerError, "error.html", ErrorPageData{
		pageBase: pageBase{Title: "エラー"},
		Message:  "履歴を読み込めませんでした",
		Detail:   err.Error(),
	})
}

// writeJSON は値をJSONで返す
func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("エラー: JSONの出力に失敗: %v", err)
	}
}

// positiveParam はURLの正の整数の指定を読む。ないときや正しくないときは fallback を返す
func positiveParam(r *http.Request, key string, fallback int) int {
	if n, err := strconv.Atoi(r.URL.Query().Get(key)); err == nil && n > 0 {
		return n
	}
	return fallback
}

// DashboardData はダッシュボード用のデータ
type DashboardData struct {
	pageBase
	TotalVisits     int
	DomainCount     int
	DomainPathStats []DomainPathStats
	RecentVisits    []HistoryVisit
	MaxDomainHits   int
}

// DomainDetailData はドメイン詳細ページ用のデータ
type DomainDetailData struct {
	pageBase
	Domain      string
	TotalVisits int
	Contents    []ContentStats
	MaxHits     int
	Ignored     int // 直前にイグノアリストへ追加した数
}

// periodFilter はURLの period に合わせた絞り込み条件を返す
func (s *WebServer) periodFilter(r *http.Request) (webPeriod, SearchFilter) {
	period := parseWebPeriod(r.URL.Query().Get("period"))
	filter := s.newFilter()
	filter.From = period.start(time.Now())
	return period, filter
}

// formatFilterDate は日付の条件を入力欄の形式にする。指定がなければ空
func formatFilterDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(TimeFormatDate)
}

// handleDashboard はダッシュボードページを表示
func (s *WebServer) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		s.render(w, http.StatusNotFound, "error.html", ErrorPageData{
			pageBase: pageBase{Title: "ページがありません"},
			Message:  "ページが見つかりません",
		})
		return
	}

	period, filter := s.periodFilter(r)
	total, err := getFilteredVisitCount(s.db, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	domainPathStats, err := getDomainPathStats(s.db, 0, DefaultPathLimit, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	recentVisits, err := getRecentVisitsWithOffset(s.db, WebDashboardRecentVisits, 0, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	data := DashboardData{
		pageBase:        pageBase{Title: "ダッシュボード", Active: "dashboard", Period: period.Value},
		TotalVisits:     total,
		DomainCount:     len(domainPathStats),
		DomainPathStats: domainPathStats[:min(len(domainPathStats), DefaultDomainLimit)],
		RecentVisits:    recentVisits,
	}
	if len(domainPathStats) > 0 {
		data.MaxDomainHits = domainPathStats[0].TotalCount
	}
	s.render(w, http.StatusOK, "dashboard.html", data)
}

// handleDomainDetail はドメイン詳細ページを表示
func (s *WebServer) handleDomainDetail(w http.ResponseWriter, r *http.Request) {
	domain := r.URL.Query().Get("d")
	if domain == "" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	period, filter := s.periodFilter(r)
	contents, total, err := getContentStatsByDomain(s.db, domain, WebDomainContents, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	data := DomainDetailData{
		pageBase:    pageBase{Title: domain, Active: "dashboard", Period: period.Value},
		Domain:      domain,
		TotalVisits: total,
		Contents:    contents,
		Ignored:     positiveParam(r, "ignored", 0),
	}
	if len(contents) > 0 {
		data.MaxHits = contents[0].VisitCount
	}
	s.render(w, http.StatusOK, "domain.html", data)
}

// HistoryPageData は履歴ページ用のデータ
type HistoryPageData struct {
	pageBase
	Visits      []HistoryVisit
	Total       int
	CurrentPage int
	TotalPages  int
	HasPrev     bool
	HasNext     bool
	// フィルタ
	Search  string
	Domain  string
	From    string
	To      string
	Domains []string
}

// query は今の絞り込み条件をURLのクエリにする
func (d HistoryPageData) query() url.Values {
	q := url.Values{}
	for key, value := range map[string]string{
		"search": d.Search, "domain": d.Domain, "to": d.To, "period": d.Period,
	} {
		if value != "" {
			q.Set(key, value)
		}
	}
	// 期間を選んだまま開始日を空にした状態も、次のページへ引き継ぐ
	if d.From != "" || d.Period != "" {
		q.Set("from", d.From)
	}
	return q
}

// PrevURL は前のページのURLを返す
func (d HistoryPageData) PrevURL() string { return d.pageURL(d.CurrentPage - 1) }

// NextURL は次のページのURLを返す
func (d HistoryPageData) NextURL() string { return d.pageURL(d.CurrentPage + 1) }

func (d HistoryPageData) pageURL(page int) string {
	q := d.query()
	q.Set("page", strconv.Itoa(page))
	return "/history?" + q.Encode()
}

// ExportURL は今の絞り込み条件で書き出すURLを返す
func (d HistoryPageData) ExportURL(format string) string {
	q := d.query()
	q.Del("period")
	q.Set("format", format)
	return "/history/export?" + q.Encode()
}

// historyFilter は履歴一覧の絞り込み条件をURLから読む
// 日付の指定がなければ、ダッシュボードで選んだ期間を引き継ぐ
func (s *WebServer) historyFilter(r *http.Request) SearchFilter {
	q := r.URL.Query()
	filter := s.newFilter()
	filter.Keyword = q.Get("search")
	filter.Domain = q.Get("domain")
	if !q.Has("from") && !q.Has("to") {
		filter.From = parseWebPeriod(q.Get("period")).start(time.Now())
		return filter
	}
	if t, err := parseDate(q.Get("from")); err == nil {
		filter.From = t
	}
	if t, err := parseDate(q.Get("to")); err == nil {
		filter.To = t
	}
	return filter
}

// handleHistory は履歴一覧ページを表示
func (s *WebServer) handleHistory(w http.ResponseWriter, r *http.Request) {
	filter := s.historyFilter(r)

	total, err := getFilteredVisitCount(s.db, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}
	totalPages := max(1, (total+WebPageSize-1)/WebPageSize)
	page := min(positiveParam(r, "page", 1), totalPages)

	visits, err := getRecentVisitsWithOffset(s.db, WebPageSize, (page-1)*WebPageSize, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	domains, err := getAllDomains(s.db, s.newFilter())
	if err != nil {
		s.renderError(w, err)
		return
	}

	s.render(w, http.StatusOK, "history.html", HistoryPageData{
		pageBase:    pageBase{Title: "履歴一覧", Active: "history", Period: parseWebPeriod(r.URL.Query().Get("period")).Value},
		Visits:      visits,
		Total:       total,
		CurrentPage: page,
		TotalPages:  totalPages,
		HasPrev:     page > 1,
		HasNext:     page < totalPages,
		Search:      filter.Keyword,
		Domain:      filter.Domain,
		From:        formatFilterDate(filter.From),
		To:          formatFilterDate(filter.To),
		Domains:     domains,
	})
}

// handleExport は絞り込んだ履歴をすべて、CSVまたはTSVのファイルで返す
func (s *WebServer) handleExport(w http.ResponseWriter, r *http.Request) {
	format, delimiter := r.URL.Query().Get("format"), ','
	switch format {
	case "csv":
	case "tsv":
		delimiter = '\t'
	default:
		http.Error(w, "format には csv か tsv を指定してください", http.StatusBadRequest)
		return
	}

	// SQLiteのLIMITは、負の値で無制限になる
	visits, err := getRecentVisitsWithOffset(s.db, -1, 0, s.historyFilter(r))
	if err != nil {
		s.renderError(w, err)
		return
	}

	var buf bytes.Buffer
	if err := writeCSV(&buf, AnalysisResult{RecentVisits: visits}, true, false, false, false, delimiter); err != nil {
		s.renderError(w, err)
		return
	}
	contentType := "text/csv; charset=utf-8"
	if format == "tsv" {
		contentType = "text/tab-separated-values; charset=utf-8"
	}
	filename := fmt.Sprintf("hist-%s.%s", time.Now().Format("20060102-150405"), format)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	_, _ = buf.WriteTo(w)
}

// handleAPIStats は統計データをJSONで返す
func (s *WebServer) handleAPIStats(w http.ResponseWriter, r *http.Request) {
	filter := s.newFilter()
	total, err := getFilteredVisitCount(s.db, filter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	domainStats, err := getDomainStats(s.db, DefaultDomainLimit, filter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	hourlyStats, err := getHourlyStats(s.db, filter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, AnalysisResult{
		TotalVisits: total,
		DomainStats: domainStats,
		HourlyStats: hourlyStats,
	})
}

// handleAPIHistory は履歴データをJSONで返す
func (s *WebServer) handleAPIHistory(w http.ResponseWriter, r *http.Request) {
	limit := positiveParam(r, "limit", WebPageSize)
	visits, err := getRecentVisitsWithOffset(s.db, limit, 0, s.newFilter())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, visits)
}

// getRecentVisitsWithOffset はオフセット付きで履歴を取得
func getRecentVisitsWithOffset(db *sql.DB, limit, offset int, filter SearchFilter) ([]HistoryVisit, error) {
	qb := NewQueryBuilder(historyBaseQuery).
		WithFilter(filter).
		OrderByDesc("hv.visit_time").
		Limit(limit).
		Offset(offset)

	query, args := qb.Build()
	return executeHistoryQuery(db, query, args)
}

// カウント取得用のベースクエリ
const countBaseQuery = `
	SELECT COUNT(*)
	FROM history_visits hv
	JOIN history_items hi ON hv.history_item = hi.id
	WHERE 1=1`

// getFilteredVisitCount はフィルタ条件に一致する訪問数を取得
func getFilteredVisitCount(db *sql.DB, filter SearchFilter) (int, error) {
	qb := NewQueryBuilder(countBaseQuery).WithFilter(filter)
	query, args := qb.Build()

	var count int
	err := db.QueryRow(query, args...).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("訪問数の取得に失敗: %w", err)
	}
	return count, nil
}

// StatsPageData は統計ページ用のデータ
type StatsPageData struct {
	pageBase
	HourlyStats []HourlyStats
	DailyStats  []DailyStats
	DomainStats []DomainStats
	Domains     []string
	Domain      string
	Days        int
}

// handleStatsPage は統計ページを表示
func (s *WebServer) handleStatsPage(w http.ResponseWriter, r *http.Request) {
	domainQuery := r.URL.Query().Get("domain")
	days := positiveParam(r, "days", WebDefaultDays)

	filter := s.newFilter()
	filter.Domain = domainQuery

	hourlyStats, err := getHourlyStats(s.db, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	dailyStats, err := getDailyStats(s.db, days, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	domainStats, err := getDomainStats(s.db, DefaultDomainLimit, filter)
	if err != nil {
		s.renderError(w, err)
		return
	}

	domains, err := getAllDomains(s.db, s.newFilter())
	if err != nil {
		s.renderError(w, err)
		return
	}

	s.render(w, http.StatusOK, "stats.html", StatsPageData{
		pageBase:    pageBase{Title: "統計", Active: "stats", Period: parseWebPeriod(r.URL.Query().Get("period")).Value},
		HourlyStats: hourlyStats,
		DailyStats:  dailyStats,
		DomainStats: domainStats,
		Domains:     domains,
		Domain:      domainQuery,
		Days:        days,
	})
}

// handleAPIStatsHourly は時間帯別統計をJSONで返す
func (s *WebServer) handleAPIStatsHourly(w http.ResponseWriter, r *http.Request) {
	domainQuery := r.URL.Query().Get("domain")
	filter := s.newFilter()
	filter.Domain = domainQuery

	hourlyStats, err := getHourlyStats(s.db, filter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, hourlyStats)
}

// handleAPIStatsDaily は日別統計をJSONで返す
func (s *WebServer) handleAPIStatsDaily(w http.ResponseWriter, r *http.Request) {
	domainQuery := r.URL.Query().Get("domain")
	days := positiveParam(r, "days", WebDefaultDays)

	filter := s.newFilter()
	filter.Domain = domainQuery
	dailyStats, err := getDailyStats(s.db, days, filter)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, dailyStats)
}

// handleAPIDomains はドメイン一覧をJSONで返す
func (s *WebServer) handleAPIDomains(w http.ResponseWriter, r *http.Request) {
	domains, err := getAllDomains(s.db, s.newFilter())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, domains)
}
