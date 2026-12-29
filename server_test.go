package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWebServerHostCheck(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	tests := []struct {
		name       string
		listenHost string
		reqHost    string
		want       int
	}{
		{"localhost", DefaultWebHost, "localhost:8080", http.StatusOK},
		{"127.0.0.1", DefaultWebHost, "127.0.0.1:8080", http.StatusOK},
		{"IPv6ループバック", "::1", "[::1]:8080", http.StatusOK},
		{"ポートなしのIPv6", "::1", "[::1]", http.StatusOK},
		{"外部のホスト名は拒否", DefaultWebHost, "evil.example:8080", http.StatusForbidden},
		{"localhostで始まる別ドメインは拒否", DefaultWebHost, "localhost.evil.example", http.StatusForbidden},
		{"公開を明示した場合は許可", "0.0.0.0", "192.168.0.10:8080", http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, err := NewWebServer(&historySource{db: db, name: "Safari"}, Config{Host: tt.listenHost, Port: DefaultWebPort})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/history", nil)
			req.Host = tt.reqHost
			rec := httptest.NewRecorder()
			server.handler().ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

// TestWebServerChrome はChromeの履歴を、開いたままでも最新にしながら表示することのテスト
func TestWebServerChrome(t *testing.T) {
	now := time.Now()
	visit := chromeVisit{url: "https://www.example.com/a", title: "最初のページ", at: now.Add(-time.Hour), transition: chromeLink}
	src := setupChromeHome(t, visit)

	source, err := openHistorySource(chromeConfig())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	server, err := NewWebServer(source, Config{Host: DefaultWebHost, Port: DefaultWebPort})
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "localhost"
		rec := httptest.NewRecorder()
		server.handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}

	for _, path := range []string{"/", "/history", "/stats"} {
		if body := get(path); !strings.Contains(body, "Chrome履歴分析") || strings.Contains(body, "Safari") {
			t.Errorf("%s のブラウザ名が正しくない", path)
		}
	}
	if body := get("/history?domain=example"); !strings.Contains(body, "最初のページ") {
		t.Error("ドメインで絞り込めない")
	}
	if body := get("/domain?d=example.com"); !strings.Contains(body, "最初のページ") {
		t.Error("ドメイン詳細に出ない")
	}

	writeChromeHistory(t, src, visit, chromeVisit{url: "https://new.example/", title: "新しいページ", at: now, transition: chromeLink})
	if strings.Contains(get("/history"), "新しいページ") {
		t.Error("間隔をあけずに取り込んでいる")
	}
	source.lastAttempt = time.Now().Add(-2 * refreshInterval)
	if !strings.Contains(get("/history"), "新しいページ") {
		t.Error("新しい訪問が反映されない")
	}
}
