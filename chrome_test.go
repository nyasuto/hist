package main

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Chromeの transition の値
const (
	chromeLink          = 0x30000000 // 通常の移動
	chromeReload        = 0x30000008 // 再読み込み
	chromeRedirectStart = 0x10000000 // リダイレクト元（履歴画面には出ない）
	chromeSubframe      = 0x30000003 // iframeの移動（履歴画面には出ない）
)

// chromeVisit はテスト用のChromeの訪問
type chromeVisit struct {
	url, title string
	at         time.Time
	transition int64
	device     string
}

func chromeTimestamp(t time.Time) int64 {
	return t.UnixMicro() + chromeEpochOffsetMicros
}

// setupChromeHome はホームディレクトリを一時フォルダに差し替え、Chromeの履歴DBを作る
func setupChromeHome(t *testing.T, visits ...chromeVisit) (historyPath string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	historyPath = filepath.Join(home, ChromeUserDataPath, DefaultChromeProfile, chromeHistoryFile)
	writeChromeHistory(t, historyPath, visits...)
	return historyPath
}

// writeChromeHistory はChromeの履歴DBを作り直す（訪問のIDは1から振り直される）
func writeChromeHistory(t *testing.T, path string, visits ...chromeVisit) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open(SQLiteDriver, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`
		CREATE TABLE urls (id INTEGER PRIMARY KEY AUTOINCREMENT, url LONGVARCHAR, title LONGVARCHAR,
			visit_count INTEGER DEFAULT 0 NOT NULL, typed_count INTEGER DEFAULT 0 NOT NULL,
			last_visit_time INTEGER NOT NULL, hidden INTEGER DEFAULT 0 NOT NULL);
		CREATE TABLE visits (id INTEGER PRIMARY KEY AUTOINCREMENT, url INTEGER NOT NULL,
			visit_time INTEGER NOT NULL, from_visit INTEGER, transition INTEGER DEFAULT 0 NOT NULL,
			visit_duration INTEGER DEFAULT 0 NOT NULL, originator_cache_guid TEXT)`); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, v := range visits {
		id, ok := ids[v.url]
		if !ok {
			result, err := db.Exec(`INSERT INTO urls (url, title, last_visit_time) VALUES (?, ?, 0)`, v.url, v.title)
			if err != nil {
				t.Fatal(err)
			}
			id, _ = result.LastInsertId()
			ids[v.url] = id
		}
		if _, err := db.Exec(`INSERT INTO visits (url, visit_time, transition, originator_cache_guid) VALUES (?, ?, ?, ?)`,
			id, chromeTimestamp(v.at), v.transition, v.device); err != nil {
			t.Fatal(err)
		}
	}
}

func assertNoSnapshotLeft(t *testing.T, tmp string) {
	t.Helper()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 0 {
		t.Errorf("一時ファイルが残っている: %v", entries)
	}
}

func TestSnapshotChromeHistory(t *testing.T) {
	src := setupChromeHome(t, chromeVisit{url: "https://example.com/", at: time.Now(), transition: chromeLink})
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	path, cleanup, err := snapshotChromeHistory(src, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("コピーの権限 = %o, want 600", perm)
	}
	cleanup()
	assertNoSnapshotLeft(t, tmp)

	t.Run("書き込み中なら待って読む", func(t *testing.T) {
		journal := src + "-journal"
		if err := os.WriteFile(journal, []byte("writing"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := snapshotChromeHistory(src, 3, time.Millisecond); !errors.Is(err, errChromeBusy) {
			t.Fatalf("err = %v, want errChromeBusy", err)
		}
		assertNoSnapshotLeft(t, tmp)

		done := make(chan error, 1)
		go func() {
			time.Sleep(20 * time.Millisecond)
			done <- os.Truncate(journal, 0)
		}()
		_, cleanup, err := snapshotChromeHistory(src, 500, 5*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// TestCopyIfUnchanged はコピー中に書き込みがあったコピーを採用しないことのテスト
func TestCopyIfUnchanged(t *testing.T) {
	tests := []struct {
		name string
		// during はコピーの最中にChromeが行う操作
		during func(src string) error
		want   bool
	}{
		{"書き込みなし", func(string) error { return nil }, true},
		{"同じサイズのまま書き換え", func(src string) error {
			return os.Chtimes(src, time.Time{}, time.Now().Add(time.Second))
		}, false},
		{"サイズが変わる", func(src string) error { return os.Truncate(src, 1) }, false},
		{"書き込みの開始", func(src string) error {
			return os.WriteFile(src+"-journal", []byte("writing"), 0600)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
			if err := os.WriteFile(src, []byte("history"), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := copyIfUnchanged(src, dst, func(src, dst string) error {
				if err := copyFile(src, dst); err != nil {
					return err
				}
				return tt.during(src)
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("採用 = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGetChromeHistoryPathErrors(t *testing.T) {
	setupChromeHome(t)

	if _, err := getChromeHistoryPath("Profile 9"); err == nil || !strings.Contains(err.Error(), DefaultChromeProfile) {
		t.Errorf("使えるプロファイルが案内されていない: %v", err)
	}
	for _, profile := range []string{"", "..", "../Default", "a/b"} {
		if _, err := getChromeHistoryPath(profile); err == nil {
			t.Errorf("プロファイル名 %q がエラーにならない", profile)
		}
	}
	t.Setenv("HOME", t.TempDir())
	if _, err := getChromeHistoryPath(DefaultChromeProfile); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Chromeがない場合のエラー = %v", err)
	}
}

// openRawForTest はDBをそのまま開く
func openRawForTest(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open(SQLiteDriver, path)
	if err != nil {
		t.Fatal(err)
	}
	return db
}
