package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// createHistoryFile は実際の履歴と同じWALモードのDBファイルを作る
func createHistoryFile(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open(SQLiteDriver, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`PRAGMA journal_mode = WAL; 
		CREATE TABLE history_items (id INTEGER PRIMARY KEY, url TEXT);
		CREATE TABLE history_visits (id INTEGER PRIMARY KEY, history_item INTEGER)`); err != nil {
		t.Fatal(err)
	}
}

func TestOpenDBReadOnly(t *testing.T) {
	// URIで特別な意味を持つ文字がパスに含まれていても開ける
	path := filepath.Join(t.TempDir(), "履歴 100%#1.db")
	createHistoryFile(t, path)

	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	if _, err := newSQLiteRepository(db).VisitCount(SearchFilter{}); err != nil {
		t.Errorf("読み取れない: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO history_visits DEFAULT VALUES`); err == nil {
		t.Error("読み取り専用のはずが書き込めてしまった")
	}
}

func TestOpenDBNotFound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "History.db")
	_, err := openDB(path)
	if err == nil || !strings.Contains(err.Error(), "見つかりません") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("空のファイルが作られている")
	}
}

func TestOpenDBPermissionDenied(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("rootは権限に関係なく読めるため確認できない")
	}
	path := filepath.Join(t.TempDir(), "History.db")
	createHistoryFile(t, path)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	_, err := openDB(path)
	if err == nil || !strings.Contains(err.Error(), "フルディスクアクセス") {
		t.Errorf("err = %v", err)
	}
}

func TestOpenDBNotDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "History.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openDB(path); err == nil {
		t.Error("SQLiteではないファイルを開けてしまった")
	}
}
