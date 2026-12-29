package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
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
			server, err := NewWebServer(db, tt.listenHost, DefaultWebPort)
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
