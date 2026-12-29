package main

import (
	"bytes"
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

	t.Run("途中で止められたときのコピーを片付ける", func(t *testing.T) {
		stale, active := filepath.Join(tmp, snapshotDirPrefix+"old"), filepath.Join(tmp, snapshotDirPrefix+"new")
		for _, dir := range []string{stale, active} {
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		old := time.Now().Add(-2 * staleSnapshotAge)
		if err := os.Chtimes(stale, old, old); err != nil {
			t.Fatal(err)
		}
		_, cleanup, err := snapshotChromeHistory(src, 1, 0)
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
			t.Error("古いコピーが残っている")
		}
		if _, err := os.Stat(active); err != nil {
			t.Error("動作中かもしれないコピーを消している")
		}
	})
}

// TestImportDuringTransaction はChromeの書き込みの途中でも、確定した履歴だけを読めることのテスト
func TestImportDuringTransaction(t *testing.T) {
	now := time.Now()
	src := setupChromeHome(t, chromeVisit{url: "https://example.com/", title: "確定済み", at: now, transition: chromeLink})

	// Chromeと同じくDBをロックしたまま、確定していない変更をファイルに書き出させる
	chrome, err := sql.Open(SQLiteDriver, sqliteURI(src, map[string][]string{
		"_locking_mode": {"EXCLUSIVE"}, "_journal_mode": {"TRUNCATE"}, "_cache_size": {"5"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = chrome.Close() }()
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := chrome.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE urls SET title = '未確定';
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 2000)
		INSERT INTO visits (url, visit_time, transition) SELECT 1, ? + i, ? FROM n`, chromeTimestamp(now), chromeLink); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	state, err := readFileState(src)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before, after) || state.journalSize == 0 {
		t.Fatal("書き込みの途中の状態を作れていない")
	}

	path, added := importForTest(t)
	if visits := archivedVisits(t, path, SearchFilter{}); added != 1 || len(visits) != 1 || visits[0].Title != "確定済み" {
		t.Errorf("書き込み中の取り込み: %d件 %+v", added, visits)
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, added := importForTest(t); added != 2000 {
		t.Errorf("確定後に増えた数 = %d, want 2000", added)
	}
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
			return os.WriteFile(src+journalSuffix, []byte("writing"), 0600)
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
			if err := os.WriteFile(src, []byte("history"), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := copyIfUnchanged(src, dst, func(from, to string) error {
				if err := copyFile(from, to); err != nil {
					return err
				}
				if from != src {
					return nil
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

func TestCopyIfUnchangedWithJournal(t *testing.T) {
	setup := func(t *testing.T) (src, dst string) {
		dir := t.TempDir()
		src, dst = filepath.Join(dir, "src"), filepath.Join(dir, "dst")
		for name, content := range map[string]string{src: "history", src + journalSuffix: "journal"} {
			if err := os.WriteFile(name, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return src, dst
	}
	for name, tt := range map[string]struct {
		during func(journal string) error
		want   bool
	}{
		"変化なし": {func(string) error { return nil }, true},
		"追記":   {func(journal string) error { return os.WriteFile(journal, []byte("journal more"), 0600) }, false},
		"確定":   {func(journal string) error { return os.Truncate(journal, 0) }, false},
		"削除":   {os.Remove, false},
	} {
		t.Run(name, func(t *testing.T) {
			src, dst := setup(t)
			got, err := copyIfUnchanged(src, dst, func(from, to string) error {
				if err := copyFile(from, to); err != nil {
					return err
				}
				if from != src {
					return nil
				}
				return tt.during(src + journalSuffix)
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("採用 = %v, want %v", got, tt.want)
			}
			if tt.want {
				if data, err := os.ReadFile(dst + journalSuffix); err != nil || string(data) != "journal" {
					t.Errorf("ジャーナルのコピー = %q, %v", data, err)
				}
			}
		})
	}
}
