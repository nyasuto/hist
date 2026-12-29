package main

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// newTestServer はダミーの履歴を使うWebサーバーのハンドラーを返す
func newTestServer(t *testing.T, ignore []string, visits ...testVisits) (http.Handler, *sql.DB) {
	t.Helper()
	// イグノアリストのページの保存先を、一時フォルダにする
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	db := setupTestDB(t)
	// メモリ上のDBは接続ごとに別物になるため、接続を1つに限る
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	insertTestVisits(t, db, visits...)
	server, err := NewWebServer(&historySource{db: db, name: "Safari"},
		Config{Host: DefaultWebHost, Port: DefaultWebPort, Filter: SearchFilter{IgnoreDomains: ignore}})
	if err != nil {
		t.Fatal(err)
	}
	return server.handler(), db
}

// get はページを取得し、ステータスを確かめる
func get(t *testing.T, handler http.Handler, path string, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "localhost"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s: status = %d, want %d: %s", path, rec.Code, wantStatus, rec.Body)
	}
	return rec
}

var tagPattern = regexp.MustCompile(`<[^>]*>`)

// pageText はタグを除いた本文を、空白を1つにまとめて返す
func pageText(rec *httptest.ResponseRecorder) string {
	return strings.Join(strings.Fields(tagPattern.ReplaceAllString(rec.Body.String(), " ")), " ")
}

func assertContains(t *testing.T, name, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s に %q がない", name, w)
		}
	}
}

// manySites はドメインの違うサイトを1件ずつ訪問した履歴を返す
func manySites(n int, latest time.Time) []testVisits {
	var visits []testVisits
	for i := range n {
		visits = append(visits, testVisits{fmt.Sprintf("https://site%02d.example%02d.com/", i, i), nil, fmt.Sprintf("サイト%02d", i), 1, latest})
	}
	return visits
}

func TestDashboard(t *testing.T) {
	now := time.Now()
	visits := append(manySites(15, now), testVisits{"https://old.example/", nil, "古いページ", 5, now.AddDate(0, 0, -60)})
	handler, _ := newTestServer(t, []string{"example00.com"}, visits...)

	// 上位10件に絞る前のドメイン数を出し、除外したドメインは数えない
	assertContains(t, "全期間", pageText(get(t, handler, "/", 200)), "総訪問数 19", "ドメイン数 15", "トップドメイン old.example")

	rec := get(t, handler, "/?period=7d", 200)
	text := pageText(rec)
	assertContains(t, "7日間", text, "総訪問数 14", "ドメイン数 14")
	if strings.Contains(text, "old.example") || strings.Contains(text, "古いページ") {
		t.Error("期間外の訪問が出ている")
	}
	// 移動先にも期間を引き継ぐ
	assertContains(t, "7日間", rec.Body.String(), `href="/history?period=7d"`, `href="/stats?period=7d"`, `href="/domain?d=example01.com&amp;period=7d"`)
}

func TestDashboardEmpty(t *testing.T) {
	handler, _ := newTestServer(t, nil)
	assertContains(t, "履歴なし", pageText(get(t, handler, "/", 200)), "総訪問数 0", "ドメイン数 0", "トップドメイン -", "この期間の訪問はありません")
}

func TestDomainDetail(t *testing.T) {
	now := time.Now()
	handler, _ := newTestServer(t, nil,
		testVisits{"https://www.example.com/new", nil, "新しいページ", 2, now},
		testVisits{"https://www.example.com/old", nil, "古いページ", 3, now.AddDate(0, 0, -60)})

	assertContains(t, "全期間", pageText(get(t, handler, "/domain?d=example.com", 200)), "総訪問数: 5", "新しいページ", "古いページ")
	text := pageText(get(t, handler, "/domain?d=example.com&period=30d", 200))
	assertContains(t, "30日間", text, "総訪問数: 2", "新しいページ")
	if strings.Contains(text, "古いページ") {
		t.Error("期間外のページが出ている")
	}
	if loc := get(t, handler, "/domain", http.StatusFound).Header().Get("Location"); loc != "/" {
		t.Errorf("ドメインの指定がないときの移動先 = %q", loc)
	}
}

func TestHistoryPagination(t *testing.T) {
	handler, _ := newTestServer(t, nil, testVisits{"https://example.com/", "example", "ページ", 120, time.Now()})
	for path, want := range map[string]string{
		"/history":             "120件（ページ 1 / 3）",
		"/history?page=2":      "120件（ページ 2 / 3）",
		"/history?page=999":    "120件（ページ 3 / 3）",
		"/history?page=0":      "120件（ページ 1 / 3）",
		"/history?page=abc":    "120件（ページ 1 / 3）",
		"/history?search=none": "0件（ページ 1 / 1）",
	} {
		assertContains(t, path, pageText(get(t, handler, path, 200)), want)
	}
	if n := strings.Count(get(t, handler, "/history?page=3", 200).Body.String(), "data-visit"); n != 20 {
		t.Errorf("最後のページの件数 = %d, want 20", n)
	}
	if strings.Contains(get(t, handler, "/history?search=none", 200).Body.String(), "/history/export") {
		t.Error("0件のときも書き出しのボタンが出ている")
	}
}

func TestHistoryFilters(t *testing.T) {
	now := time.Now()
	handler, _ := newTestServer(t, []string{"secret.example"},
		testVisits{"https://example.com/a", "example", "A & B", 60, now},
		testVisits{"https://example.com/old", "example", "A & B", 1, now.AddDate(0, 0, -60)},
		testVisits{"https://secret.example/", "secret", "A & B", 1, now})

	body := get(t, handler, "/history?search=A+%26+B&domain=example&period=7d", 200).Body.String()
	from := parseWebPeriod(WebPeriod7Days).start(time.Now()).Format(TimeFormatDate)
	assertContains(t, "期間を引き継いだ履歴", body, "60件", `value="`+from+`"`, `<option value="example" selected>`)

	// 次のページと書き出しのリンクは、同じ条件を保つ
	for _, pattern := range []string{`href="(/history\?[^"]*page=2[^"]*)"`, `href="(/history/export\?[^"]*format=csv[^"]*)"`} {
		m := regexp.MustCompile(pattern).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("リンクがない: %s", pattern)
		}
		link, err := url.Parse(html.UnescapeString(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		q := link.Query()
		if q.Get("search") != "A & B" || q.Get("domain") != "example" || q.Get("from") != from {
			t.Errorf("条件が引き継がれていない: %s", link)
		}
	}

	// 開始日を空にして検索し直したら、期間では絞り込まない
	assertContains(t, "開始日なし", get(t, handler, "/history?period=7d&from=&to=", 200).Body.String(), "61件")
	// 候補にないドメインで絞り込んでいるときも、選択中のドメインを表示する
	assertContains(t, "候補外のドメイン", get(t, handler, "/history?domain=example.com", 200).Body.String(), `<option value="example.com" selected>`, "61件")
}

func TestExport(t *testing.T) {
	now := time.Now()
	handler, _ := newTestServer(t, []string{"secret.example"},
		testVisits{"https://example.com/a", "example", "カンマ, と \"引用符\"", 60, now},
		testVisits{"https://other.example/", nil, "その他", 1, now},
		testVisits{"https://secret.example/", "secret", "除外", 1, now})

	for format, delimiter := range map[string]rune{"csv": ',', "tsv": '\t'} {
		rec := get(t, handler, "/history/export?domain=example&format="+format, 200)
		if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "."+format) {
			t.Errorf("Content-Disposition = %q", cd)
		}
		reader := csv.NewReader(rec.Body)
		reader.Comma = delimiter
		records, err := reader.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		// 1ページの件数（50件）で切れず、見出しと60件がそろう
		if len(records) != 61 || records[1][1] != "カンマ, と \"引用符\"" {
			t.Errorf("%s: %d行, 先頭 = %v", format, len(records), records[:2])
		}
	}
	all := get(t, handler, "/history/export?format=csv", 200).Body.String()
	if !strings.Contains(all, "other.example") || strings.Contains(all, "secret.example") {
		t.Error("イグノアリストが書き出しに反映されていない")
	}
	get(t, handler, "/history/export?format=xlsx", http.StatusBadRequest)
}

func TestStatsPage(t *testing.T) {
	handler, _ := newTestServer(t, nil, testVisits{"https://example.com/a", "example", "A", 3, time.Now()})
	assertContains(t, "統計", pageText(get(t, handler, "/stats", 200)), "過去30日間", time.Now().Format(TimeFormatDate)+" 3")
	assertContains(t, "統計", get(t, handler, "/stats?days=7&domain=example", 200).Body.String(), `<option value="7" selected>`, `<option value="example" selected>`)
	assertContains(t, "不正な日数", pageText(get(t, handler, "/stats?days=-1", 200)), "過去30日間")
}

func TestAPI(t *testing.T) {
	visits := []testVisits{
		{"https://github.com/a", "github", "A", 60, time.Now()},
		{"https://null.example/", nil, "", 2, time.Now()},
		{"https://www.youtube.com/", "youtube", "V", 3, time.Now()},
	}
	decode := func(handler http.Handler, path string, v any) {
		t.Helper()
		rec := get(t, handler, path, 200)
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("%s: Content-Type = %q", path, ct)
		}
		if err := json.NewDecoder(rec.Body).Decode(v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}

	for name, tt := range map[string]struct {
		ignore      []string
		total       int
		withYouTube bool
	}{
		"イグノアリストあり":  {[]string{"youtube.com"}, 62, false},
		"-no-ignore": {nil, 65, true},
	} {
		t.Run(name, func(t *testing.T) {
			handler, _ := newTestServer(t, tt.ignore, visits...)

			var history []HistoryVisit
			decode(handler, "/api/history?limit=100", &history)
			if len(history) != tt.total {
				t.Errorf("履歴 = %d件, want %d", len(history), tt.total)
			}
			var stats AnalysisResult
			decode(handler, "/api/stats", &stats)
			if stats.TotalVisits != tt.total || len(stats.HourlyStats) != 24 {
				t.Errorf("総訪問数 = %d, 時間帯 = %d", stats.TotalVisits, len(stats.HourlyStats))
			}
			var domains []string
			decode(handler, "/api/domains", &domains)
			if got := strings.Contains(strings.Join(domains, " "), "youtube"); got != tt.withYouTube || !strings.Contains(strings.Join(domains, " "), "null.example") {
				t.Errorf("ドメインの候補 = %v", domains)
			}
		})
	}

	handler, _ := newTestServer(t, nil, visits...)
	for path, want := range map[string]int{"/api/history": 50, "/api/history?limit=5": 5, "/api/history?limit=x": 50, "/api/history?limit=-1": 50} {
		var history []HistoryVisit
		decode(handler, path, &history)
		if len(history) != want {
			t.Errorf("%s = %d件, want %d", path, len(history), want)
		}
	}
	var hourly []HourlyStats
	decode(handler, "/api/stats/hourly?domain=github", &hourly)
	sum := 0
	for _, h := range hourly {
		sum += h.VisitCount
	}
	if sum != 60 {
		t.Errorf("githubの時間帯別の合計 = %d, want 60", sum)
	}
	var daily []DailyStats
	decode(handler, "/api/stats/daily?days=7", &daily)
	if len(daily) == 0 {
		t.Error("日別統計が空")
	}
}

func TestWebErrors(t *testing.T) {
	handler, db := newTestServer(t, nil)
	assertContains(t, "404", pageText(get(t, handler, "/nothing", http.StatusNotFound)), "ページが見つかりません")

	_ = db.Close()
	for _, path := range []string{"/", "/domain?d=example.com", "/history", "/history/export?format=csv", "/stats"} {
		assertContains(t, path, pageText(get(t, handler, path, http.StatusInternalServerError)), "履歴を読み込めませんでした")
	}
	for _, path := range []string{"/api/stats", "/api/stats/hourly", "/api/stats/daily", "/api/history", "/api/domains"} {
		get(t, handler, path, http.StatusInternalServerError)
	}
}

// TestWebEscaping は履歴に入った文字列が、画面でスクリプトとして動かないことのテスト
func TestWebEscaping(t *testing.T) {
	handler, _ := newTestServer(t, nil,
		testVisits{"javascript:alert(1)", nil, `</script><script>alert(1)</script>"'`, 1, time.Now()},
		testVisits{"https://example.com/%E3%81%82?q=\"x\"", nil, "日本語", 1, time.Now()})
	body := get(t, handler, "/history", 200).Body.String()
	if strings.Contains(body, "<script>alert") || strings.Contains(body, `href="javascript:`) {
		t.Error("履歴の文字列がそのまま埋め込まれている")
	}
	// 詳細に出すURLが、変換されずに届く
	assertContains(t, "履歴", body, `data-address="javascript:alert(1)"`, `data-address="https://example.com/%E3%81%82?q=&#34;x&#34;"`)
}

// TestPageLinks は一覧のタイトルから、元のページを新しいタブで直接開けることのテスト
func TestPageLinks(t *testing.T) {
	now := time.Now()
	handler, _ := newTestServer(t, nil,
		testVisits{"https://www.example.com/watch?v=1&t=2", nil, "よく見る動画", 3, now},
		testVisits{"https://www.example.com/watch?v=2", nil, "別の動画", 1, now},
		testVisits{"https://www.example.com/other", nil, "", 1, now},
		testVisits{"javascript://www.example.com/%0aalert(1)", nil, "開けないページ", 1, now})

	const newTab = ` target="_blank" rel="noopener noreferrer"`
	link := func(u string) string { return `<a href="` + u + `"` + newTab }
	dashboard := get(t, handler, "/", 200).Body.String()
	detail := get(t, handler, "/domain?d=example.com", 200).Body.String()

	// ダッシュボードでは、同じパスのうち最もよく見たURLを開く。訪問数からは履歴を見られる
	assertContains(t, "ダッシュボード", dashboard, link("https://www.example.com/watch?v=1&amp;t=2"), link("https://www.example.com/other"),
		`href="/history?search=example.com%2fwatch"`)
	assertContains(t, "ドメイン詳細", detail, link("https://www.example.com/watch?v=1&amp;t=2"), link("https://www.example.com/watch?v=2"), "(タイトルなし)</a>")
	for name, body := range map[string]string{"ダッシュボード": dashboard, "ドメイン詳細": detail} {
		assertContains(t, name, body, ">開けないページ</span>")
		if strings.Contains(body, `href="javascript:`) || strings.Contains(body, "ZgotmplZ") {
			t.Errorf("%s: Webページ以外へのリンクがある", name)
		}
	}
}

// TestNoExternalResources は、どのページも外部のファイルやインラインのスクリプトに頼らないことのテスト
func TestNoExternalResources(t *testing.T) {
	handler, _ := newTestServer(t, nil, testVisits{"https://example.com/a", "example", "A", 60, time.Now()})
	resource := regexp.MustCompile(`<(?:script|link|img)[^>]*(?:src|href)="([^"]*)"`)
	inline := regexp.MustCompile(`<style|<script>|\son[a-z]+="|\sstyle="`)

	for _, path := range []string{"/", "/domain?d=example.com", "/history", "/stats", "/ignore", "/nothing"} {
		status := 200
		if path == "/nothing" {
			status = 404
		}
		rec := get(t, handler, path, status)
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
			t.Errorf("%s: CSP = %q", path, csp)
		}
		body := rec.Body.String()
		if m := inline.FindString(body); m != "" {
			t.Errorf("%s: CSPで動かないインラインの指定がある: %q", path, m)
		}
		resources := resource.FindAllStringSubmatch(body, -1)
		if len(resources) == 0 {
			t.Errorf("%s: CSSが読み込まれていない", path)
		}
		for _, m := range resources {
			if !strings.HasPrefix(m[1], "/static/") {
				t.Errorf("%s: 外部のファイルを読み込んでいる: %s", path, m[1])
				continue
			}
			if get(t, handler, m[1], 200).Body.Len() == 0 {
				t.Errorf("%s が空", m[1])
			}
		}
	}
}

// TestCSSIsUpToDate は、テンプレートで使うクラスがすべて生成済みのCSSにあることのテスト
func TestCSSIsUpToDate(t *testing.T) {
	css, err := staticFS.ReadFile("web/static/style.css")
	if err != nil {
		t.Fatal(err)
	}
	selectors := strings.ReplaceAll(string(css), `\`, "")
	files, err := fs.Glob(templatesFS, "web/templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	classAttr := regexp.MustCompile(`class="((?:[^"{]|\{\{.*?\}\})*)"`)
	action := regexp.MustCompile(`\{\{.*?\}\}`)
	barColor := regexp.MustCompile(`"(fill-[a-z]+-\d+)"`)
	for _, file := range files {
		content, err := templatesFS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var classes []string
		for _, m := range classAttr.FindAllStringSubmatch(string(content), -1) {
			classes = append(classes, strings.Fields(action.ReplaceAllString(m[1], " "))...)
		}
		for _, m := range barColor.FindAllStringSubmatch(string(content), -1) {
			classes = append(classes, m[1])
		}
		for _, class := range classes {
			// group は子要素の指定のための目印で、CSSには出ない
			if class != "group" && !strings.Contains(selectors, "."+class) {
				t.Errorf("%s の %q がCSSにない。make css を実行してください", file, class)
			}
		}
	}
}

// TestWebServerIntegration は実際のHTTP通信でページと静的ファイルを取得するテスト
func TestWebServerIntegration(t *testing.T) {
	handler, _ := newTestServer(t, nil, testVisits{"https://example.com/a", "example", "ページA", 1, time.Now()})
	server := httptest.NewServer(handler)
	defer server.Close()
	for path, contentType := range map[string]string{
		"/":                          "text/html; charset=utf-8",
		"/history/export?format=tsv": "text/tab-separated-values; charset=utf-8",
		"/static/style.css":          "text/css; charset=utf-8",
		"/static/favicon.ico":        "image/",
	} {
		res, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || len(body) == 0 || !strings.HasPrefix(res.Header.Get("Content-Type"), contentType) {
			t.Errorf("%s: status = %d, %d bytes, Content-Type = %q", path, res.StatusCode, len(body), res.Header.Get("Content-Type"))
		}
	}
}
