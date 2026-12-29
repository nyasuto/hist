package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

// 対応しているブラウザ（-browser の値）
const (
	BrowserSafari = "safari"
	BrowserChrome = "chrome"

	// DefaultBrowser は -browser を省略したときのブラウザ
	DefaultBrowser = BrowserChrome
)

// refreshInterval はWeb画面を開いたままのとき、履歴を取り込み直す間隔
const refreshInterval = time.Minute

// normalizeBrowser は取得元に関する指定を確認し、省略された値を補う
func (c *Config) normalizeBrowser() error {
	switch c.Browser {
	case BrowserSafari:
		if c.Profile != "" {
			return errors.New("-profile はChromeでだけ使えます")
		}
		// 保存先にあるのはChromeの履歴だけ
		if c.ImportOnly || c.Delete {
			return errors.New("-import と -delete はChromeでだけ使えます")
		}
	case BrowserChrome:
		if c.Profile == "" {
			c.Profile = DefaultChromeProfile
		}
	default:
		return fmt.Errorf("-browser には %s か %s を指定してください: %q", BrowserChrome, BrowserSafari, c.Browser)
	}
	if c.ImportOnly && c.Delete {
		return errors.New("-import と -delete は同時に指定できません")
	}
	if c.Delete && c.Filter.Keyword == "" && c.Filter.Domain == "" && c.Filter.From.IsZero() && c.Filter.To.IsZero() {
		return errors.New("-delete には、-domain、-search、-from、-since などで消す範囲を指定してください")
	}
	return nil
}

// runArchiveCommand は保存した履歴の取り込み・削除を行う
func runArchiveCommand(config Config, in io.Reader, out io.Writer) error {
	path, err := getArchivePath()
	if err != nil {
		return err
	}
	if config.ImportOnly {
		added, err := importChromeProfile(path, config.Profile)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%d件の訪問を取り込みました（保存先: %s）\n", added, path)
		return err
	}

	// まだ取り込んでいない分があとから入らないよう、先に取り込んでから消す
	if _, err := importChromeProfile(path, config.Profile); err != nil {
		if _, statErr := os.Stat(path); statErr != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "警告: 新しい履歴を取り込めませんでした。未取り込みの分は、次回の取り込みで入ることがあります: %v\n", err); err != nil {
			return err
		}
	}
	// イグノアリストのドメインやページも消せるようにする
	filter := config.Filter
	filter.IgnoreDomains = nil
	filter.IgnoreURLs = nil

	count, err := countArchivedVisits(path, config.Browser, config.Profile, filter)
	if err != nil {
		return err
	}
	if count == 0 {
		_, err := fmt.Fprintln(out, "条件に合う履歴はありません")
		return err
	}
	if !config.AssumeYes {
		if _, err := fmt.Fprintf(out, "%d件の訪問をhistの保存先から消します。元に戻せません。よろしいですか？ [y/N] ", count); err != nil {
			return err
		}
		answer, _ := bufio.NewReader(in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			_, err := fmt.Fprintln(out, "中止しました")
			return err
		}
	}
	deleted, err := deleteArchivedVisits(path, config.Browser, config.Profile, filter)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%d件の訪問を消しました\n", deleted)
	return err
}

// historySource は表示する履歴の取得元を表す
type historySource struct {
	repo HistoryRepository
	// name は画面や出力に表示するブラウザ名
	name string
	// importLatest は最新の履歴を取り込む。直接読むブラウザではnil
	importLatest func() (int, error)

	mu          sync.Mutex
	lastAttempt time.Time
}

// openHistorySource は設定に応じて履歴の取得元を開く
func openHistorySource(config Config) (*historySource, error) {
	if config.Browser == BrowserChrome {
		return openChromeSource(config.Profile)
	}
	db, err := setupDatabase()
	if err != nil {
		return nil, err
	}
	return &historySource{repo: newSQLiteRepository(db), name: "Safari"}, nil
}

// openChromeSource はChromeの履歴を取り込み、取り込み先のDBを開く
func openChromeSource(profile string) (*historySource, error) {
	archivePath, err := getArchivePath()
	if err != nil {
		return nil, err
	}

	source := &historySource{name: "Chrome", importLatest: func() (int, error) {
		return importChromeProfile(archivePath, profile)
	}}
	if err := source.refresh(0); err != nil {
		// 取り込めなくても、以前に取り込んだ分があれば表示する
		if !archiveHasVisits(archivePath, BrowserChrome, profile) {
			return nil, err
		}
		fmt.Fprintf(os.Stderr, "警告: 新しい履歴を取り込めなかったため、保存済みの履歴を表示します: %v\n", err)
	}

	source.repo = newSQLiteRepository(openArchiveView(archivePath, BrowserChrome, profile, visibleVisits))
	return source, nil
}

// refresh は前回から minInterval 以上たっていれば、最新の履歴を取り込む
func (s *historySource) refresh(minInterval time.Duration) error {
	if s == nil || s.importLatest == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.lastAttempt.IsZero() && time.Since(s.lastAttempt) < minInterval {
		return nil
	}
	_, err := s.importLatest()
	s.lastAttempt = time.Now()
	return err
}

// Close は履歴の取得元を閉じる
func (s *historySource) Close() error {
	return s.repo.Close()
}
