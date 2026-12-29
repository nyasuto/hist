package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"
)

// IgnoredURL はイグノアリストに入れたページ
type IgnoredURL struct {
	URL     string
	Title   string // 追加したときのタイトル。分からなければ空
	AddedAt time.Time
}

// isPageURL はイグノアリストへの指定が、ドメインではなくページのURLかを判定する
func isPageURL(s string) bool {
	return strings.Contains(s, "://")
}

// loadIgnoredURLs はイグノアリストのページを、追加の新しい順に返す
// 保存先がまだない、または古いバージョンのままなら空を返す（読むだけでは保存先を作らない）
func loadIgnoredURLs(archivePath string) ([]IgnoredURL, error) {
	if _, err := os.Stat(archivePath); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	params := url.Values{"mode": {"ro"}, "_busy_timeout": {archiveBusyTimeoutMS}}
	db, err := sql.Open(SQLiteDriver, sqliteURI(archivePath, params))
	if err != nil {
		return nil, fmt.Errorf("保存先を開けませんでした: %w", err)
	}
	defer func() { _ = db.Close() }()

	var exists bool
	if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'ignored_urls')`).Scan(&exists); err != nil {
		return nil, fmt.Errorf("保存先を読めませんでした: %w", err)
	}
	if !exists {
		return nil, nil
	}

	rows, err := db.Query(`SELECT url, title, added_at FROM ignored_urls ORDER BY added_at DESC, url`)
	if err != nil {
		return nil, fmt.Errorf("保存先を読めませんでした: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var pages []IgnoredURL
	for rows.Next() {
		var p IgnoredURL
		var addedAt int64
		if err := rows.Scan(&p.URL, &p.Title, &addedAt); err != nil {
			return nil, fmt.Errorf("保存先を読めませんでした: %w", err)
		}
		p.AddedAt = time.Unix(addedAt, 0)
		pages = append(pages, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("保存先を読めませんでした: %w", err)
	}
	return pages, nil
}

// updateIgnoredURLs はイグノアリストのページを、1つのトランザクションで変更する
func updateIgnoredURLs(archivePath string, change func(*sql.Tx) error) error {
	db, err := openArchive(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("イグノアリストの保存に失敗: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := change(tx); err != nil {
		return fmt.Errorf("イグノアリストの保存に失敗: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("イグノアリストの保存に失敗: %w", err)
	}
	return nil
}

// addIgnoredURLs はページをイグノアリストに追加する。すでにあるものは変えない
func addIgnoredURLs(archivePath string, pages []IgnoredURL) error {
	return updateIgnoredURLs(archivePath, func(tx *sql.Tx) error {
		for _, p := range pages {
			if _, err := tx.Exec(`INSERT INTO ignored_urls (url, title, added_at) VALUES (?, ?, ?) ON CONFLICT (url) DO NOTHING`,
				p.URL, p.Title, p.AddedAt.Unix()); err != nil {
				return err
			}
		}
		return nil
	})
}

// removeIgnoredURLs はページをイグノアリストから外し、外した数を返す
func removeIgnoredURLs(archivePath string, urls []string) (int, error) {
	removed := 0
	err := updateIgnoredURLs(archivePath, func(tx *sql.Tx) error {
		for _, u := range urls {
			result, err := tx.Exec(`DELETE FROM ignored_urls WHERE url = ?`, u)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			removed += int(n)
		}
		return nil
	})
	return removed, err
}

// ignoredURLStrings は絞り込みに使うURLだけを取り出す
func ignoredURLStrings(pages []IgnoredURL) []string {
	urls := make([]string, 0, len(pages))
	for _, p := range pages {
		urls = append(urls, p.URL)
	}
	return urls
}

// printIgnoredURLs はイグノアリストのページを表示する
func printIgnoredURLs(pages []IgnoredURL) {
	fmt.Println("イグノアリスト（ページ）:")
	for _, p := range pages {
		fmt.Printf("  - %s\n", p.URL)
		if p.Title != "" {
			fmt.Printf("    %s\n", truncateText(p.Title, TitleTruncateLength))
		}
	}
}

// runIgnoreCommand はイグノアリストの追加・削除・表示を行う
// add と remove は、ドメインとページのURLのどちらでも指定できる
func runIgnoreCommand(add, remove string) error {
	path, err := getArchivePath()
	if err != nil {
		return err
	}
	switch {
	case add != "":
		if isPageURL(add) {
			err = addIgnoredURLs(path, []IgnoredURL{{URL: add, AddedAt: time.Now()}})
		} else {
			err = AddToIgnoreList(add)
		}
		if err != nil {
			return err
		}
		fmt.Printf("イグノアリストに追加しました: %s\n", add)
	case remove != "":
		if isPageURL(remove) {
			removed, err := removeIgnoredURLs(path, []string{remove})
			if err != nil {
				return err
			}
			if removed == 0 {
				return fmt.Errorf("イグノアリストにないページです: %s", remove)
			}
		} else if err := RemoveFromIgnoreList(remove); err != nil {
			return err
		}
		fmt.Printf("イグノアリストから削除しました: %s\n", remove)
	default:
		pages, err := loadIgnoredURLs(path)
		if err != nil {
			return err
		}
		domains, err := LoadIgnoreList()
		if err != nil {
			return err
		}
		if len(domains) > 0 || len(pages) == 0 {
			if err := PrintIgnoreList(); err != nil {
				return err
			}
		}
		if len(pages) > 0 {
			printIgnoredURLs(pages)
		}
	}
	return nil
}
