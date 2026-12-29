package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// ChromeUserDataPath はChromeのデータフォルダの相対パス（ホームディレクトリからの）
	ChromeUserDataPath = "Library/Application Support/Google/Chrome"
	// DefaultChromeProfile はChromeの最初のプロファイルのフォルダ名
	DefaultChromeProfile = "Default"

	chromeHistoryFile = "History"
	journalSuffix     = "-journal"

	// snapshotDirPrefix は履歴DBのコピーを置く一時フォルダの名前の先頭
	snapshotDirPrefix = "hist-chrome-"
	staleSnapshotAge  = 10 * time.Minute

	// chromeEpochOffsetMicros は1601年1月1日から1970年1月1日までのマイクロ秒
	chromeEpochOffsetMicros = 11644473600 * 1_000_000

	chromeCopyAttempts = 50
	chromeCopyInterval = 100 * time.Millisecond
)

// errChromeBusy はChromeの書き込みが続いていて、整合性のあるコピーを取れなかったことを表す
var errChromeBusy = errors.New("履歴をChromeが書き込み中のため、読み取れませんでした。少し待ってからもう一度お試しください")

// getChromeHistoryPath は指定したプロファイルの履歴DBのパスを取得
func getChromeHistoryPath(profile string) (string, error) {
	if profile == "" || profile == "." || profile == ".." || strings.ContainsAny(profile, `/\`) {
		return "", fmt.Errorf("プロファイル名が不正です: %q", profile)
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("ホームディレクトリの取得に失敗: %w", err)
	}
	userData := filepath.Join(homeDir, ChromeUserDataPath)
	path := filepath.Join(userData, profile, chromeHistoryFile)

	if _, err := os.Stat(path); err != nil {
		return "", describeChromeError(err, userData, profile)
	}
	return path, nil
}

// describeChromeError は履歴DBを開けない理由を、対処が分かる形で返す
func describeChromeError(err error, userData, profile string) error {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("履歴（Chrome）を読む権限がありません: %w\n%s", err, fullDiskAccessHelp)
	case errors.Is(err, fs.ErrNotExist):
		if profiles := listChromeProfiles(userData); len(profiles) > 0 {
			return fmt.Errorf("プロファイル %q にChromeの履歴がありません。-profile で指定できるもの: %s", profile, strings.Join(profiles, ", "))
		}
		return fmt.Errorf("履歴（Chrome）が見つかりません。Safariの履歴を見るには、-browser safari を付けてください: %w", err)
	default:
		return fmt.Errorf("履歴（Chrome）を確認できません: %w", err)
	}
}

// listChromeProfiles は履歴のあるプロファイルのフォルダ名を返す
func listChromeProfiles(userData string) []string {
	entries, err := os.ReadDir(userData)
	if err != nil {
		return nil
	}
	var profiles []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(userData, e.Name(), chromeHistoryFile)); err == nil {
			profiles = append(profiles, e.Name())
		}
	}
	sort.Strings(profiles)
	return profiles
}

// fileState はコピー中に履歴DBが変更されたかを判定するための状態
type fileState struct {
	modTime     time.Time
	size        int64
	journalTime time.Time
	journalSize int64
}

// readFileState は履歴DBとジャーナルの状態を読み取る
func readFileState(path string) (fileState, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileState{}, err
	}
	state := fileState{modTime: info.ModTime(), size: info.Size()}
	journal, err := os.Stat(path + journalSuffix)
	if err == nil {
		// 空のジャーナルは書き込み中ではないことを表す
		if journal.Size() > 0 {
			state.journalSize, state.journalTime = journal.Size(), journal.ModTime()
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fileState{}, err
	}
	return state, nil
}

// snapshotChromeHistory は履歴DBを一時フォルダにコピーし、コピーのパスと後片付けの関数を返す
//
// Chromeは起動中DBをロックしているため、直接は開けない。また、多くの時間は書き込みの途中にある。
// そこで、本体と、書き込み前の内容を控えたジャーナルを一緒にコピーし、コピー側でSQLiteに
// 書き込み前の状態へ戻させる。コピーの前後でどちらかが変わっていたら、やり直す。
func snapshotChromeHistory(src string, attempts int, interval time.Duration) (string, func(), error) {
	removeStaleSnapshots()
	dir, err := os.MkdirTemp("", snapshotDirPrefix) // 0700で作られる
	if err != nil {
		return "", nil, fmt.Errorf("一時フォルダの作成に失敗: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	dst := filepath.Join(dir, chromeHistoryFile)

	for i := 0; i < attempts; i++ {
		if i > 0 {
			time.Sleep(interval)
		}
		ok, err := copyIfUnchanged(src, dst, copyFile)
		if err != nil {
			cleanup()
			return "", nil, fmt.Errorf("履歴（Chrome）のコピーに失敗: %w", err)
		}
		if ok {
			if err := recoverSnapshot(dst); err != nil {
				cleanup()
				return "", nil, fmt.Errorf("履歴（Chrome）のコピーを開けませんでした: %w", err)
			}
			return dst, cleanup, nil
		}
	}
	cleanup()
	return "", nil, errChromeBusy
}

// copyIfUnchanged はコピー中にsrcが変更されなかったときだけtrueを返す
func copyIfUnchanged(src, dst string, copyFn func(src, dst string) error) (bool, error) {
	before, err := readFileState(src)
	if err != nil {
		return false, err
	}
	if err := os.Remove(dst + journalSuffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err // 前回のコピーのジャーナルを混ぜない
	}
	if err := copyFn(src, dst); err != nil {
		return false, err
	}
	if before.journalSize > 0 {
		if err := copyFn(src+journalSuffix, dst+journalSuffix); errors.Is(err, fs.ErrNotExist) {
			return false, nil // コピー中に書き込みが終わった
		} else if err != nil {
			return false, err
		}
	}
	after, err := readFileState(src)
	if err != nil {
		return false, err
	}
	return before == after, nil
}

// recoverSnapshot はコピーに書き込み途中の内容があれば、書き込み前の状態に戻す
// SQLiteは、ジャーナルが残っているDBを書き込み用に開いて読むと、自動で元に戻す
func recoverSnapshot(path string) error {
	db, err := sql.Open(SQLiteDriver, sqliteURI(path, url.Values{"mode": {"rw"}}))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var tables int
	return db.QueryRow("SELECT COUNT(*) FROM sqlite_master").Scan(&tables)
}

// removeStaleSnapshots は、以前に途中で止められたhistが残したコピーを消す
func removeStaleSnapshots() {
	dirs, err := filepath.Glob(filepath.Join(os.TempDir(), snapshotDirPrefix+"*"))
	if err != nil {
		return
	}
	for _, dir := range dirs {
		// 動作中のほかのhistのコピーは消さない
		if info, err := os.Lstat(dir); err == nil && info.IsDir() && time.Since(info.ModTime()) > staleSnapshotAge {
			_ = os.RemoveAll(dir)
		}
	}
}

// copyFile はファイルを本人だけが読める権限でコピーする
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// sqliteURI はパスをSQLiteのURI形式に変換する
// go-sqlite3では、file: で始まるURIでないと mode などの指定が効かない
func sqliteURI(path string, params url.Values) string {
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: params.Encode()}
	return u.String()
}
