package main

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func assertNotContains(t *testing.T, name, text string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(text, u) {
			t.Errorf("%s に %q が出ている", name, u)
		}
	}
}

// postForm はhist自身の画面から送ったフォームとして送信する
func postForm(handler http.Handler, path string, form url.Values, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Host = "localhost:8080"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

var sameOrigin = map[string]string{"Sec-Fetch-Site": "same-origin"}

// TestIgnoreURLsFilter は、URLが完全に同じページだけが、どの集計からも外れることのテスト
func TestIgnoreURLsFilter(t *testing.T) {
	db := setupTestDB(t)
	db.SetMaxOpenConns(1)
	defer func() { _ = db.Close() }()
	now := time.Now()
	insertTestVisits(t, db,
		testVisits{`https://a.example/page?q=<&>"'`, nil, "外すページ", 5, now},
		testVisits{"https://a.example/page", nil, "残すページ", 2, now},
		testVisits{"https://only.example/", nil, "唯一のページ", 1, now})
	filter := SearchFilter{IgnoreURLs: []string{`https://a.example/page?q=<&>"'`, "https://only.example/"}}

	if n, err := getFilteredVisitCount(db, filter); err != nil || n != 2 {
		t.Errorf("訪問数 = %d, %v, want 2", n, err)
	}
	if visits, err := getRecentVisits(db, 2, filter); err != nil || len(visits) != 2 {
		t.Errorf("履歴 = %+v, %v", visits, err)
	}
	if stats, err := getDomainStats(db, 10, filter); err != nil || len(stats) != 1 || stats[0].VisitCount != 2 {
		t.Errorf("ドメイン別 = %+v, %v", stats, err)
	}
	if pages, err := getTopPages(db, 10, filter); err != nil || len(pages) != 1 || pages[0].Title != "残すページ" {
		t.Errorf("よく見るページ = %+v, %v", pages, err)
	}
	if domains, err := getAllDomains(db, filter); err != nil || len(domains) != 1 || domains[0] != "a.example" {
		t.Errorf("ドメインの候補 = %v, %v", domains, err)
	}
}

func TestIgnoredURLsStorage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hist", archiveFileName)

	// 読むだけでは保存先を作らない
	if pages, err := loadIgnoredURLs(path); err != nil || len(pages) != 0 {
		t.Fatalf("保存先がないとき = %+v, %v", pages, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("読んだだけで保存先ができている")
	}

	at := time.Unix(1800000000, 0)
	first := []IgnoredURL{{URL: "https://a.example/", Title: "A", AddedAt: at}, {URL: "https://b.example/", AddedAt: at.Add(time.Hour)}}
	if err := addIgnoredURLs(path, first); err != nil {
		t.Fatal(err)
	}
	// 追加し直しても、最初の内容のまま増えない
	if err := addIgnoredURLs(path, []IgnoredURL{{URL: "https://a.example/", Title: "別", AddedAt: at.Add(2 * time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	pages, err := loadIgnoredURLs(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0].URL != "https://b.example/" || pages[1].Title != "A" || !pages[1].AddedAt.Equal(at) {
		t.Errorf("保存した内容 = %+v", pages)
	}
	if n, err := removeIgnoredURLs(path, []string{"https://a.example/", "https://none.example/"}); err != nil || n != 1 {
		t.Errorf("外した数 = %d, %v, want 1", n, err)
	}
	if pages, _ := loadIgnoredURLs(path); len(pages) != 1 {
		t.Errorf("外したあと = %+v", pages)
	}
}

// TestMigrateArchiveKeepsHistory は、前のバージョンの保存先にためた履歴が、更新しても残ることのテスト
func TestMigrateArchiveKeepsHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), archiveFileName)
	old, err := sql.Open(SQLiteDriver, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(archiveSchemaHistory + `PRAGMA user_version = 1;
		INSERT INTO pages (id, url, title, domain) VALUES (1, 'https://old.example/', '前からある', 'old');
		INSERT INTO visits (page_id, browser, profile, visited_at, transition) VALUES (1, 'chrome', 'Default', 1, 0x30000000);
		INSERT INTO deleted_visits VALUES ('chrome', 'Default', 2);`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	// 更新前の保存先も、エラーにせず空として読む
	if pages, err := loadIgnoredURLs(path); err != nil || len(pages) != 0 {
		t.Errorf("更新前のイグノアリスト = %+v, %v", pages, err)
	}
	if err := addIgnoredURLs(path, []IgnoredURL{{URL: "https://x.example/", AddedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	if visits := archivedVisits(t, path, SearchFilter{}); len(visits) != 1 || visits[0].Title != "前からある" {
		t.Errorf("更新後の履歴 = %+v", visits)
	}
	db, err := openArchive(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var version, deleted int
	if err := db.QueryRow(`SELECT (SELECT user_version FROM pragma_user_version), (SELECT COUNT(*) FROM deleted_visits)`).Scan(&version, &deleted); err != nil {
		t.Fatal(err)
	}
	if version != len(archiveMigrations) || deleted != 1 {
		t.Errorf("version = %d, deleted_visits = %d件", version, deleted)
	}
}

func TestWebIgnore(t *testing.T) {
	now := time.Now()
	const secret = `https://www.example.com/x?a=1&b="2"`
	handler, _ := newTestServer(t, []string{"blocked.example"},
		testVisits{secret, nil, "外すページ", 3, now},
		testVisits{"https://www.example.com/keep", nil, "残すページ", 2, now})

	assertContains(t, "空のリスト", pageText(get(t, handler, "/ignore", 200)), "ページ（0件）", "blocked.example")
	assertContains(t, "コンテンツ一覧", get(t, handler, "/domain?d=example.com", 200).Body.String(),
		`name="url" value="https://www.example.com/x?a=1&amp;b=&#34;2&#34;"`)

	// 履歴にないURLは登録しない
	rec := postForm(handler, "/ignore", url.Values{
		"url": {secret, "https://unknown.example/"}, "d": {"example.com"}, "period": {"7d"}}, sameOrigin)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/domain?d=example.com&ignored=1&period=7d" {
		t.Fatalf("追加後: status = %d, Location = %q", rec.Code, loc)
	}
	text := pageText(get(t, handler, rec.Header().Get("Location"), 200))
	assertContains(t, "追加後のドメイン詳細", text, "1件をイグノアリストに追加しました", "総訪問数: 2", "残すページ")
	assertNotContains(t, "追加後のドメイン詳細", text, "外すページ")

	for _, path := range []string{"/", "/history", "/history/export?format=csv", "/api/history"} {
		assertNotContains(t, path, get(t, handler, path, 200).Body.String(), "外すページ")
	}
	assertContains(t, "統計のAPI", get(t, handler, "/api/stats", 200).Body.String(), `"total_visits":2`)
	assertContains(t, "リスト", pageText(get(t, handler, "/ignore", 200)), "ページ（1件）", "外すページ")

	// 何も選ばずに送っても、何も変わらない
	rec = postForm(handler, "/ignore", url.Values{"d": {"example.com"}}, sameOrigin)
	if loc := rec.Header().Get("Location"); loc != "/domain?d=example.com" {
		t.Errorf("選ばずに送ったときの移動先 = %q", loc)
	}

	rec = postForm(handler, "/ignore/remove", url.Values{"url": {secret}}, sameOrigin)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != "/ignore" {
		t.Fatalf("解除後: status = %d, Location = %q", rec.Code, loc)
	}
	assertContains(t, "解除後の履歴", get(t, handler, "/history", 200).Body.String(), "外すページ")
}

// TestWebIgnoreRejectsOtherSites は、ほかのサイトからリストを変えられないことのテスト
func TestWebIgnoreRejectsOtherSites(t *testing.T) {
	handler, _ := newTestServer(t, nil, testVisits{"https://example.com/", nil, "ページ", 1, time.Now()})
	form := url.Values{"url": {"https://example.com/"}, "d": {"example.com"}}
	for name, headers := range map[string]map[string]string{
		"別のサイト": {"Sec-Fetch-Site": "cross-site"},
		"別のサイト（Originだけを送るブラウザ）": {"Origin": "https://evil.example"},
		"送信元を隠したサイト":             {"Origin": "null"},
	} {
		for _, path := range []string{"/ignore", "/ignore/remove"} {
			if rec := postForm(handler, path, form, headers); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s: status = %d, want 403", name, path, rec.Code)
			}
		}
	}
	assertContains(t, "リスト", pageText(get(t, handler, "/ignore", 200)), "ページ（0件）")

	// Origin だけを送るブラウザでも、自分の画面からは使える
	if rec := postForm(handler, "/ignore", form, map[string]string{"Origin": "http://localhost:8080"}); rec.Code != http.StatusSeeOther {
		t.Errorf("自分の画面から: status = %d", rec.Code)
	}
}

// TestWebNoIgnore は -no-ignore のとき、リストは見られるが絞り込みには使わないことのテスト
func TestWebNoIgnore(t *testing.T) {
	_, db := newTestServer(t, nil, testVisits{"https://example.com/", nil, "ページ", 1, time.Now()})
	server, err := NewWebServer(&historySource{db: db, name: "Safari"}, Config{Host: DefaultWebHost, NoIgnore: true})
	if err != nil {
		t.Fatal(err)
	}
	handler := server.handler()
	postForm(handler, "/ignore", url.Values{"url": {"https://example.com/"}, "d": {"example.com"}}, sameOrigin)
	assertContains(t, "リスト", pageText(get(t, handler, "/ignore", 200)), "ページ（1件）", "-no-ignore")
	assertContains(t, "履歴", pageText(get(t, handler, "/history", 200)), "1件（ページ 1 / 1）")
}

func TestRunIgnoreCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	output := func(add, remove string) string {
		t.Helper()
		stdout := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		runErr := runIgnoreCommand(add, remove)
		os.Stdout = stdout
		_ = w.Close()
		out, _ := io.ReadAll(r)
		if runErr != nil {
			t.Fatal(runErr)
		}
		return string(out)
	}

	assertContains(t, "空のとき", output("", ""), "イグノアリストは空です")
	output("youtube", "")
	output("https://example.com/page", "")
	assertContains(t, "一覧", output("", ""), "  - youtube", "  - https://example.com/page")
	if domains, err := LoadIgnoreList(); err != nil || len(domains) != 1 {
		t.Errorf("ドメインのリスト = %v, %v", domains, err)
	}
	output("", "https://example.com/page")
	assertNotContains(t, "外したあと", output("", ""), "https://example.com/page", "空です")
	if err := runIgnoreCommand("", "https://example.com/page"); err == nil {
		t.Error("リストにないページを外してもエラーにならない")
	}
}

// TestDeleteIncludesIgnoredURLs は、イグノアリストに入れたページの履歴も消せることのテスト
func TestDeleteIncludesIgnoredURLs(t *testing.T) {
	setupChromeHome(t, chromeVisit{url: "https://a.example/", title: "A", at: time.Now(), transition: chromeLink})
	path, _ := importForTest(t)
	config := chromeConfig()
	config.Delete, config.AssumeYes = true, true
	config.Filter = SearchFilter{Keyword: "a.example", IgnoreURLs: []string{"https://a.example/"}}
	if err := runArchiveCommand(config, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
	if visits := archivedVisits(t, path, SearchFilter{}); len(visits) != 0 {
		t.Errorf("消したあとの履歴 = %+v", visits)
	}
}
