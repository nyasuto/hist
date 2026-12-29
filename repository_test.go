package main

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newTestSource はテスト用のDBを読む、Safariの履歴の取得元を返す
func newTestSource(db *sql.DB) *historySource {
	return &historySource{repo: newSQLiteRepository(db), name: "Safari"}
}

// fakeRepository はDBを使わずに、決まった値かエラーを返すHistoryRepository
// 上書きしていないメソッドを呼ぶとpanicになるので、想定外の読み取りに気づける
type fakeRepository struct {
	HistoryRepository
	visits []HistoryVisit
	// failAt に名前を入れたメソッドだけがエラーを返す
	failAt string
}

var errFake = errors.New("読み取り失敗")

func (f *fakeRepository) result(method string) error {
	if f.failAt == method {
		return errFake
	}
	return nil
}

func (f *fakeRepository) VisitCount(SearchFilter) (int, error) {
	return len(f.visits), f.result("VisitCount")
}

func (f *fakeRepository) RecentVisits(int, int, SearchFilter) ([]HistoryVisit, error) {
	return f.visits, f.result("RecentVisits")
}

func (f *fakeRepository) OldestVisitTime() (time.Time, error) {
	return time.Time{}, f.result("OldestVisitTime")
}

func (f *fakeRepository) DomainStats(int, SearchFilter) ([]DomainStats, error) {
	return nil, f.result("DomainStats")
}

func (f *fakeRepository) HourlyStats(SearchFilter) ([]HourlyStats, error) {
	return nil, f.result("HourlyStats")
}

func (f *fakeRepository) DailyStats(int, SearchFilter) ([]DailyStats, error) {
	return nil, f.result("DailyStats")
}

func (f *fakeRepository) URLStats(SearchFilter) ([]ContentStats, error) {
	return nil, f.result("URLStats")
}

func (f *fakeRepository) Domains(SearchFilter) ([]string, error) {
	return nil, f.result("Domains")
}

// TestCLIRepositoryError は、CLIがどの読み取りの失敗も見落とさないことのテスト
func TestCLIRepositoryError(t *testing.T) {
	config := Config{ShowHistory: true, ShowDomains: true, ShowHourly: true, ShowDaily: true, ShowTopPages: true, Limit: 10}
	run := func(failAt string, config Config) error {
		config.OutputFile = filepath.Join(t.TempDir(), "out")
		return runCLIMode(&historySource{repo: &fakeRepository{failAt: failAt}, name: "Safari"}, config)
	}

	if err := run("", config); err != nil {
		t.Errorf("失敗がないのにエラーになる: %v", err)
	}
	for _, method := range []string{"VisitCount", "RecentVisits", "DomainStats", "HourlyStats", "DailyStats"} {
		if err := run(method, config); !errors.Is(err, errFake) {
			t.Errorf("%s: err = %v", method, err)
		}
	}
	for _, method := range []string{"OldestVisitTime", "RecentVisits"} {
		if err := run(method, Config{Report: "week"}); !errors.Is(err, errFake) {
			t.Errorf("レポートの%s: err = %v", method, err)
		}
	}
}

// TestWebRepositoryError は、Web画面が途中の読み取りの失敗でも500を返すことのテスト
func TestWebRepositoryError(t *testing.T) {
	tests := map[string][]string{
		"/":                          {"VisitCount", "URLStats", "RecentVisits"},
		"/domain?d=example.com":      {"URLStats"},
		"/history":                   {"VisitCount", "RecentVisits", "Domains"},
		"/history/export?format=csv": {"RecentVisits"},
		"/stats":                     {"HourlyStats", "DailyStats", "DomainStats", "Domains"},
		"/api/stats":                 {"VisitCount", "DomainStats", "HourlyStats"},
		"/api/stats/hourly":          {"HourlyStats"},
		"/api/stats/daily":           {"DailyStats"},
		"/api/history":               {"RecentVisits"},
		"/api/domains":               {"Domains"},
	}
	for path, methods := range tests {
		for _, method := range append([]string{""}, methods...) {
			server, err := NewWebServer(&historySource{repo: &fakeRepository{failAt: method}, name: "Safari"}, Config{Host: DefaultWebHost, Port: DefaultWebPort})
			if err != nil {
				t.Fatal(err)
			}
			want := http.StatusInternalServerError
			if method == "" {
				want = http.StatusOK
			}
			get(t, server.handler(), path, want)
		}
	}
}

// TestInteractiveRepositoryError は、対話画面が読み取りの失敗を表示することのテスト
func TestInteractiveRepositoryError(t *testing.T) {
	for _, method := range []string{"VisitCount", "RecentVisits"} {
		m := newInteractiveModel(&historySource{repo: &fakeRepository{failAt: method}, name: "Safari"})
		model, _ := m.Update(m.Init()())
		if view := model.View(); !strings.Contains(view, errFake.Error()) {
			t.Errorf("%s: エラーが表示されない: %s", method, view)
		}
	}
}
