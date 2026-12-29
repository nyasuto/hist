package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func chromeConfig() Config {
	return Config{Browser: BrowserChrome, Profile: DefaultChromeProfile}
}

// importForTest はChromeの履歴を取り込み、保存先のパスと増えた数を返す
func importForTest(t *testing.T) (string, int) {
	t.Helper()
	path, err := getArchivePath()
	if err != nil {
		t.Fatal(err)
	}
	added, err := importChromeProfile(path, DefaultChromeProfile)
	if err != nil {
		t.Fatal(err)
	}
	return path, added
}

func archivedVisits(t *testing.T, path string, filter SearchFilter) []HistoryVisit {
	t.Helper()
	db := openArchiveView(path, BrowserChrome, DefaultChromeProfile, visibleVisits)
	defer func() { _ = db.Close() }()
	visits, err := newSQLiteRepository(db).RecentVisits(100, 0, filter)
	if err != nil {
		t.Fatal(err)
	}
	return visits
}

func TestImportChromeHistory(t *testing.T) {
	setLocalTimezone(t, "JST", 9)
	at := time.Date(2026, 12, 1, 8, 30, 0, 123456000, time.Local)
	first := []chromeVisit{
		{url: "https://www.youtube.com/watch", title: "動画", at: at, transition: chromeLink},
		{url: "https://www.youtube.com/watch", title: "動画", at: at.Add(time.Minute), transition: chromeReload},
		{url: "http://youtube.com/", at: at.Add(2 * time.Minute), transition: chromeRedirectStart},
		{url: "https://www.youtube.com/", title: "トップ", at: at.Add(2 * time.Minute), transition: chromeLink},
		{url: "https://ads.example/", at: at.Add(3 * time.Minute), transition: chromeSubframe},
		{url: "https://docs.google.co.jp/", title: "資料", at: at.Add(4 * time.Minute), transition: chromeLink, device: "phone"},
	}
	src := setupChromeHome(t, first...)

	path, added := importForTest(t)
	if added != 6 {
		t.Errorf("取り込んだ数 = %d, want 6", added)
	}
	if _, added := importForTest(t); added != 0 {
		t.Errorf("2回目に増えた数 = %d, want 0", added)
	}

	visits := archivedVisits(t, path, SearchFilter{})
	if len(visits) != 4 {
		t.Fatalf("履歴画面と同じ4件のはずが%d件: %+v", len(visits), visits)
	}
	if got := visits[0]; got.Title != "資料" || got.Domain != "docs.google" {
		t.Errorf("最新の訪問 = %+v", got)
	}
	if got := visits[3].VisitTime.Sub(at).Abs(); got > time.Microsecond {
		t.Errorf("訪問時刻のずれ = %v", got)
	}
	if got := archivedVisits(t, path, SearchFilter{Domain: "youtube"}); len(got) != 3 {
		t.Errorf("-domain youtube = %d件, want 3", len(got))
	}

	t.Run("Chromeで消えた訪問は残り、作り直されたDBからは新しい分だけ増える", func(t *testing.T) {
		writeChromeHistory(t, src,
			chromeVisit{url: "https://late.example/", title: "後から同期", at: at.Add(-time.Hour), transition: chromeLink, device: "tablet"},
			chromeVisit{url: "https://docs.google.co.jp/", title: "資料（改題）", at: at.Add(4 * time.Minute), transition: chromeLink},
		)
		if _, added := importForTest(t); added != 1 {
			t.Errorf("増えた数 = %d, want 1", added)
		}
		visits := archivedVisits(t, path, SearchFilter{})
		if len(visits) != 5 || visits[0].Title != "資料（改題）" || visits[4].Title != "後から同期" {
			t.Errorf("取り込み後の履歴 = %+v", visits)
		}
	})

	t.Run("集計", func(t *testing.T) {
		db := openArchiveView(path, BrowserChrome, DefaultChromeProfile, visibleVisits)
		defer func() { _ = db.Close() }()
		stats, err := newSQLiteRepository(db).DomainStats(10, SearchFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(stats) != 3 || stats[0] != (DomainStats{Domain: "www.youtube.com", VisitCount: 3}) {
			t.Errorf("ドメイン別 = %+v", stats)
		}
		hourly, err := newSQLiteRepository(db).HourlyStats(SearchFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if hourly[8].VisitCount != 4 || hourly[7].VisitCount != 1 {
			t.Errorf("時間帯別 7時=%d 8時=%d", hourly[7].VisitCount, hourly[8].VisitCount)
		}
		if _, err := db.Exec("DELETE FROM main.visits"); err == nil {
			t.Error("表示用の接続で書き込めてしまう")
		}
	})
}

func TestImportOldChromeSchema(t *testing.T) {
	src := setupChromeHome(t, chromeVisit{url: "https://example.com/", at: time.Now(), transition: chromeLink})
	db := openRawForTest(t, src)
	if _, err := db.Exec("ALTER TABLE visits DROP COLUMN originator_cache_guid"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, added := importForTest(t); added != 1 {
		t.Errorf("取り込んだ数 = %d, want 1", added)
	}
}

func TestArchivePermissions(t *testing.T) {
	setupChromeHome(t)
	path, _ := importForTest(t)
	for name, want := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s の権限 = %o, want %o", name, got, want)
		}
	}
}

func TestDeleteArchivedVisits(t *testing.T) {
	now := time.Now()
	setupChromeHome(t,
		chromeVisit{url: "http://secret.example/", at: now, transition: chromeRedirectStart},
		chromeVisit{url: "https://www.secret.example/", title: "ひみつ", at: now, transition: chromeLink},
		chromeVisit{url: "https://keep.example/", title: "残す", at: now.Add(-time.Minute), transition: chromeLink},
	)
	path, _ := importForTest(t)
	config := chromeConfig()
	config.Delete = true
	config.Filter = SearchFilter{Domain: "secret", IgnoreDomains: []string{"secret"}}

	var out bytes.Buffer
	if err := runArchiveCommand(config, strings.NewReader("\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "中止") || len(archivedVisits(t, path, SearchFilter{})) != 2 {
		t.Fatalf("確認に答えなければ消さないはず: %s", out.String())
	}

	out.Reset()
	if err := runArchiveCommand(config, strings.NewReader("y\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2件の訪問を消しました") {
		t.Errorf("出力 = %s", out.String())
	}

	// Chromeにはまだ残っていても、もう一度取り込まれない
	if _, added := importForTest(t); added != 0 {
		t.Errorf("消した訪問が%d件戻った", added)
	}
	if visits := archivedVisits(t, path, SearchFilter{}); len(visits) != 1 || visits[0].Title != "残す" {
		t.Errorf("残った履歴 = %+v", visits)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("secret.example")) || bytes.Contains(data, []byte("ひみつ")) {
		t.Error("消した内容がファイルに残っている")
	}
}

func TestOpenHistorySourceFallsBackToArchive(t *testing.T) {
	src := setupChromeHome(t, chromeVisit{url: "https://example.com/", title: "例", at: time.Now(), transition: chromeLink})

	source, err := openHistorySource(chromeConfig())
	if err != nil {
		t.Fatal(err)
	}
	_ = source.Close()

	// Chromeの履歴が読めなくなっても、保存済みの分は見られる
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	source, err = openHistorySource(chromeConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	if total, err := source.repo.VisitCount(SearchFilter{}); err != nil || total != 1 {
		t.Errorf("総訪問数 = %d, %v", total, err)
	}

	config := chromeConfig()
	config.Profile = "Profile 1"
	if _, err := openHistorySource(config); err == nil {
		t.Error("保存済みの履歴もなければエラーになるはず")
	}
}

func TestNormalizeBrowser(t *testing.T) {
	keyword := SearchFilter{Keyword: "x"}
	tests := []struct {
		name        string
		config      Config
		wantBrowser string
		wantProfile string
		wantErr     bool
	}{
		{"Safari", Config{Browser: BrowserSafari}, BrowserSafari, "", false},
		{"Chrome", Config{Browser: BrowserChrome}, BrowserChrome, DefaultChromeProfile, false},
		{"プロファイル指定", Config{Browser: BrowserChrome, Profile: "Profile 1"}, BrowserChrome, "Profile 1", false},
		{"Safariでプロファイル指定", Config{Browser: BrowserSafari, Profile: "Profile 1"}, "", "", true},
		{"未対応のブラウザ", Config{Browser: "firefox"}, "", "", true},
		{"取り込みだけ", Config{Browser: DefaultBrowser, ImportOnly: true}, BrowserChrome, DefaultChromeProfile, false},
		{"範囲のある削除", Config{Browser: DefaultBrowser, Delete: true, Filter: keyword}, BrowserChrome, DefaultChromeProfile, false},
		{"Safariで取り込み", Config{Browser: BrowserSafari, ImportOnly: true}, "", "", true},
		{"Safariで削除", Config{Browser: BrowserSafari, Delete: true, Filter: keyword}, "", "", true},
		{"範囲のない削除", Config{Browser: BrowserChrome, Delete: true}, "", "", true},
		{"取り込みと削除", Config{Browser: BrowserChrome, ImportOnly: true, Delete: true, Filter: keyword}, "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.normalizeBrowser()
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && (tt.config.Browser != tt.wantBrowser || tt.config.Profile != tt.wantProfile) {
				t.Errorf("browser=%q profile=%q", tt.config.Browser, tt.config.Profile)
			}
		})
	}
}

func TestDomainLabel(t *testing.T) {
	for url, want := range map[string]string{
		"https://www.youtube.com/watch":    "youtube",
		"https://learn.microsoft.com/ja":   "learn.microsoft",
		"https://docs.google.co.jp/":       "docs.google",
		"http://localhost:8080/":           "localhost",
		"http://192.168.0.1/":              "",
		"chrome-extension://abcdef/a.html": "abcdef",
		"about:blank":                      "",
	} {
		if got := domainLabel(url); got != want {
			t.Errorf("domainLabel(%q) = %q, want %q", url, got, want)
		}
	}
}

// TestInteractiveReloadImportsLatest は対話画面の r キーで、最新の履歴を取り込むことのテスト
func TestInteractiveReloadImportsLatest(t *testing.T) {
	now := time.Now()
	visit := chromeVisit{url: "https://example.com/", title: "最初", at: now, transition: chromeLink}
	src := setupChromeHome(t, visit)
	source, err := openHistorySource(chromeConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()

	m := newInteractiveModel(source)
	writeChromeHistory(t, src, visit, chromeVisit{url: "https://new.example/", title: "新しい", at: now.Add(time.Minute), transition: chromeLink})

	model, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	if cmd == nil {
		t.Fatal("読み込みが始まらない")
	}
	model, _ = model.Update(cmd())
	got := model.(interactiveModel)
	if got.err != nil || len(got.visits) != 2 || got.visits[0].Title != "新しい" {
		t.Errorf("読み込み直した履歴 = %+v, %v", got.visits, got.err)
	}
	if view := got.View(); !strings.Contains(view, "Chrome 履歴ブラウザ") {
		t.Error("見出しがChromeになっていない")
	}
}
