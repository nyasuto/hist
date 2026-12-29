package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mattn/go-sqlite3"
)

const (
	archiveFileName      = "history.db"
	archiveDirPerms      = 0700
	archiveFilePerms     = 0600
	archiveBusyTimeoutMS = "10000"
)

// archiveMigrations は保存先のDBの定義。前から順に適用し、適用した数を user_version に記録する
// 公開済みのものは書き換えず、変更は末尾に足す
var archiveMigrations = []string{archiveSchemaHistory, archiveSchemaIgnoredURLs}

// archiveSchemaHistory は取り込んだ履歴の定義
//
// deleted_visits は、histから消した訪問がブラウザから再び取り込まれるのを防ぐ。
// 消した内容を残さないよう、URLは持たず時刻だけを記録する。
const archiveSchemaHistory = `
	CREATE TABLE pages (
		id INTEGER PRIMARY KEY,
		url TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL DEFAULT '',
		domain TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE visits (
		id INTEGER PRIMARY KEY,
		page_id INTEGER NOT NULL REFERENCES pages(id),
		browser TEXT NOT NULL,
		profile TEXT NOT NULL,
		visited_at INTEGER NOT NULL, -- UNIX時刻（マイクロ秒）
		transition INTEGER NOT NULL DEFAULT 0,
		device TEXT NOT NULL DEFAULT '', -- ほかの端末から同期された訪問の、元の端末のID
		UNIQUE (browser, profile, visited_at, page_id)
	);
	CREATE INDEX visits_page ON visits(page_id, browser, profile);
	CREATE TABLE deleted_visits (
		browser TEXT NOT NULL,
		profile TEXT NOT NULL,
		visited_at INTEGER NOT NULL,
		PRIMARY KEY (browser, profile, visited_at)
	) WITHOUT ROWID;
`

// archiveSchemaIgnoredURLs は一覧と集計から外すページの定義。どのブラウザの履歴にも使う
const archiveSchemaIgnoredURLs = `
	CREATE TABLE ignored_urls (
		url TEXT PRIMARY KEY,
		title TEXT NOT NULL DEFAULT '',
		added_at INTEGER NOT NULL -- UNIX時刻（秒）
	) WITHOUT ROWID;
`

// 表示する訪問の条件
const (
	// visibleVisits はChromeの履歴画面に出る訪問だけに絞る条件
	// リダイレクトの途中と、iframeの移動（3, 4）、キーワード検索で自動生成された訪問（10）を除く
	visibleVisits = `(v.transition & 0x20000000) != 0 AND (v.transition & 0xFF) NOT IN (3, 4, 10)`
	// allVisits はすべての訪問を対象にする条件
	allVisits = `1=1`
)

// getArchivePath は取り込んだ履歴を保存するDBのパスを返す
// macOSでは ~/Library/Application Support/hist/history.db
func getArchivePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("保存先フォルダの取得に失敗: %w", err)
	}
	return filepath.Join(dir, configDirName, archiveFileName), nil
}

// archiveConnector は接続のたびに初期化処理を行う database/sql のコネクター
type archiveConnector struct {
	dsn  string
	init func(*sqlite3.SQLiteConn) error
}

// Driver はドライバーを返す
func (c *archiveConnector) Driver() driver.Driver {
	return &sqlite3.SQLiteDriver{ConnectHook: c.init}
}

// Connect は新しい接続を作る
func (c *archiveConnector) Connect(context.Context) (driver.Conn, error) {
	return c.Driver().Open(c.dsn)
}

// openArchive は保存先のDBを書き込み用に開く。なければ作る
func openArchive(path string) (*sql.DB, error) {
	if err := prepareArchiveFile(path); err != nil {
		return nil, fmt.Errorf("保存先の準備に失敗: %w", err)
	}

	params := url.Values{
		"_busy_timeout":  {archiveBusyTimeoutMS},
		"_foreign_keys":  {"on"},
		"_secure_delete": {"on"}, // 消した履歴をファイル内に残さない
		"_txlock":        {"immediate"},
	}
	db := sql.OpenDB(&archiveConnector{dsn: sqliteURI(path, params), init: func(conn *sqlite3.SQLiteConn) error {
		return conn.RegisterFunc("domain_label", domainLabel, true)
	}})
	if err := migrateArchive(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// prepareArchiveFile は保存先を本人だけが読める権限で用意する
func prepareArchiveFile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, archiveDirPerms); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, archiveFilePerms)
	if err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Chmod(path, archiveFilePerms)
}

// migrateArchive はDBの定義を最新にする
func migrateArchive(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("保存先を開けませんでした: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("保存先を読めませんでした: %w", err)
	}
	latest := len(archiveMigrations)
	switch {
	case version == latest:
		return nil
	case version > latest:
		return errors.New("保存先が新しいバージョンのhistで作られています。histを更新してください")
	}
	for _, migration := range archiveMigrations[version:] {
		if _, err := tx.Exec(migration); err != nil {
			return fmt.Errorf("保存先の作成に失敗: %w", err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", latest)); err != nil {
		return fmt.Errorf("保存先の作成に失敗: %w", err)
	}
	return tx.Commit()
}

// compatViews は、Safariの履歴DBと同じ名前・列のビューを作るSQLを返す
// これにより、Safari用の検索・集計処理をそのまま使える
func compatViews(browser, profile, condition string) string {
	scope := fmt.Sprintf("v.browser = %s AND v.profile = %s AND %s", quoteSQL(browser), quoteSQL(profile), condition)
	return fmt.Sprintf(`
		CREATE TEMP VIEW history_items AS
			SELECT p.id, p.url, p.domain AS domain_expansion,
				(SELECT COUNT(*) FROM main.visits v WHERE v.page_id = p.id AND %[1]s) AS visit_count
			FROM main.pages p
			WHERE EXISTS (SELECT 1 FROM main.visits v WHERE v.page_id = p.id AND %[1]s);
		CREATE TEMP VIEW history_visits AS
			SELECT v.id, v.page_id AS history_item, p.title,
				v.visited_at / 1000000.0 - %[2]d AS visit_time
			FROM main.visits v JOIN main.pages p ON p.id = v.page_id
			WHERE %[1]s;`, scope, coreDataEpoch.Unix())
}

// quoteSQL は文字列をSQLのリテラルにする（ビューの定義ではパラメータを使えないため）
func quoteSQL(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// openArchiveView は取り込んだ履歴を、Safariの履歴DBと同じ形で読み取り専用に開く
func openArchiveView(path, browser, profile, condition string) *sql.DB {
	params := url.Values{"mode": {"ro"}, "_busy_timeout": {archiveBusyTimeoutMS}}
	return sql.OpenDB(&archiveConnector{dsn: sqliteURI(path, params), init: func(conn *sqlite3.SQLiteConn) error {
		_, err := conn.Exec(compatViews(browser, profile, condition), nil)
		return err
	}})
}

// archiveHasVisits は取り込み済みの履歴があるかを返す
func archiveHasVisits(path, browser, profile string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	repo := newSQLiteRepository(openArchiveView(path, browser, profile, visibleVisits))
	defer func() { _ = repo.Close() }()
	count, err := repo.VisitCount(SearchFilter{})
	return err == nil && count > 0
}

// importChromeProfile はChromeの履歴を保存先に取り込み、増えた訪問数を返す
func importChromeProfile(archivePath, profile string) (int, error) {
	src, err := getChromeHistoryPath(profile)
	if err != nil {
		return 0, err
	}
	snapshot, cleanup, err := snapshotChromeHistory(src, chromeCopyAttempts, chromeCopyInterval)
	if err != nil {
		return 0, err
	}
	defer cleanup()

	db, err := openArchive(archivePath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()

	added, err := importChromeHistory(db, snapshot, profile)
	if err != nil {
		return 0, fmt.Errorf("履歴（Chrome）の取り込みに失敗: %w", err)
	}
	return added, nil
}

// importChromeHistory はChromeの履歴DBのコピーから、まだ無い訪問を取り込む
//
// ほかの端末から同期された訪問は、過去の日時で後から届くことがある。そのため前回の続きからではなく、
// 毎回すべての訪問を見る。ブラウザ側で消えた訪問は、取り込み先からは消さない。
func importChromeHistory(db *sql.DB, snapshot, profile string) (int, error) {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS src", sqliteURI(snapshot, url.Values{"mode": {"ro"}})); err != nil {
		return 0, err
	}
	defer func() { _, _ = conn.ExecContext(ctx, "DETACH DATABASE src") }()

	// 古いバージョンのChromeには、同期元の端末の列がない
	device := "''"
	var hasDevice bool
	if err := conn.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM pragma_table_info('visits', 'src') WHERE name = 'originator_cache_guid')`).Scan(&hasDevice); err != nil {
		return 0, err
	}
	if hasDevice {
		device = "COALESCE(v.originator_cache_guid, '')"
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	// histから消した訪問を除いてから、ページと訪問を追加する
	if _, err := tx.Exec(fmt.Sprintf(`
		CREATE TEMP TABLE incoming AS
		SELECT u.url, COALESCE(u.title, '') AS title, v.visit_time - %d AS visited_at,
			v.transition, %s AS device
		FROM src.visits v JOIN src.urls u ON u.id = v.url
		WHERE NOT EXISTS (
			SELECT 1 FROM main.deleted_visits d
			WHERE d.browser = ? AND d.profile = ? AND d.visited_at = v.visit_time - %d)`,
		int64(chromeEpochOffsetMicros), device, int64(chromeEpochOffsetMicros)), BrowserChrome, profile); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`
		INSERT INTO main.pages (url, title, domain)
		SELECT url, title, domain_label(url) FROM (SELECT DISTINCT url, title FROM temp.incoming)
		WHERE true
		ON CONFLICT (url) DO UPDATE SET title = excluded.title
		WHERE excluded.title != '' AND excluded.title != pages.title`); err != nil {
		return 0, err
	}
	result, err := tx.Exec(`
		INSERT INTO main.visits (page_id, browser, profile, visited_at, transition, device)
		SELECT p.id, ?, ?, i.visited_at, i.transition, i.device
		FROM temp.incoming i JOIN main.pages p ON p.url = i.url
		WHERE true
		ON CONFLICT (browser, profile, visited_at, page_id) DO NOTHING`, BrowserChrome, profile)
	if err != nil {
		return 0, err
	}
	added, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec("DROP TABLE temp.incoming"); err != nil {
		return 0, err
	}
	return int(added), tx.Commit()
}

// domainLabel はURLから、Safariの domain_expansion に近い短いドメイン名を作る
// 例: https://www.youtube.com/ → youtube、https://docs.google.co.jp/ → docs.google
func domainLabel(rawURL string) string {
	host := strings.TrimPrefix(strings.ToLower(extractDomain(rawURL)), "www.")
	if _, err := netip.ParseAddr(host); err == nil || strings.HasPrefix(host, "[") {
		return ""
	}
	for _, tld := range specialTLDs {
		if label, ok := strings.CutSuffix(host, "."+tld); ok {
			return label
		}
	}
	if i := strings.LastIndex(host, "."); i > 0 {
		return host[:i]
	}
	return host
}

// countArchivedVisits は条件に合う取り込み済みの訪問数を返す（表示しない訪問も含む）
func countArchivedVisits(path, browser, profile string, filter SearchFilter) (int, error) {
	repo := newSQLiteRepository(openArchiveView(path, browser, profile, allVisits))
	defer func() { _ = repo.Close() }()
	return repo.VisitCount(filter)
}

// deleteArchivedVisits は条件に合う訪問を保存先から消し、消した数を返す
// ブラウザ側の履歴は変更しない
func deleteArchivedVisits(path, browser, profile string, filter SearchFilter) (int, error) {
	db, err := openArchive(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()

	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	query, args := NewQueryBuilder(`
		CREATE TEMP TABLE doomed AS
		SELECT hv.id FROM history_visits hv
		JOIN history_items hi ON hv.history_item = hi.id
		WHERE 1=1`).WithFilter(filter).Build()

	var deleted int64
	steps := []struct {
		query string
		args  []interface{}
		count bool
	}{
		{query: compatViews(browser, profile, allVisits)},
		{query: query, args: args},
		{query: `INSERT OR IGNORE INTO main.deleted_visits (browser, profile, visited_at)
			SELECT browser, profile, visited_at FROM main.visits WHERE id IN (SELECT id FROM temp.doomed)`},
		{query: `DELETE FROM main.visits WHERE id IN (SELECT id FROM temp.doomed)`, count: true},
		{query: `DELETE FROM main.pages WHERE NOT EXISTS (SELECT 1 FROM main.visits v WHERE v.page_id = pages.id)`},
	}
	for _, step := range steps {
		result, err := tx.Exec(step.query, step.args...)
		if err != nil {
			return 0, fmt.Errorf("履歴の削除に失敗: %w", err)
		}
		if step.count {
			if deleted, err = result.RowsAffected(); err != nil {
				return 0, err
			}
		}
	}
	return int(deleted), tx.Commit()
}
