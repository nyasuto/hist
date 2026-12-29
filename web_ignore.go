package main

import (
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// IgnorePageData はイグノアリストのページ用のデータ
type IgnorePageData struct {
	pageBase
	Pages    []IgnoredURL
	Domains  []string
	Disabled bool // -no-ignore で起動していて、リストを使っていない
}

// newFilter はイグノアリストだけを入れた絞り込み条件を返す
func (s *WebServer) newFilter() SearchFilter {
	s.ignoreMu.RLock()
	defer s.ignoreMu.RUnlock()
	return SearchFilter{IgnoreDomains: s.ignoreDomains, IgnoreURLs: s.ignoreURLs}
}

// reloadIgnoredURLs はイグノアリストのページを保存先から読み直し、以後の絞り込みに使う
func (s *WebServer) reloadIgnoredURLs() ([]IgnoredURL, error) {
	s.ignoreMu.Lock()
	defer s.ignoreMu.Unlock()
	pages, err := loadIgnoredURLs(s.archivePath)
	if err != nil {
		return nil, err
	}
	if !s.noIgnore {
		s.ignoreURLs = ignoredURLStrings(pages)
	}
	return pages, nil
}

// handleIgnoreList はイグノアリストを表示する
func (s *WebServer) handleIgnoreList(w http.ResponseWriter, r *http.Request) {
	pages, err := s.reloadIgnoredURLs()
	if err != nil {
		s.renderError(w, err)
		return
	}
	s.render(w, http.StatusOK, "ignore.html", IgnorePageData{
		pageBase: pageBase{Title: "イグノアリスト", Active: "ignore", Period: parseWebPeriod(r.URL.Query().Get("period")).Value},
		Pages:    pages,
		Domains:  s.ignoreDomains,
		Disabled: s.noIgnore,
	})
}

// handleIgnoreAdd はドメイン詳細で選んだページをイグノアリストに追加し、元の画面に戻る
func (s *WebServer) handleIgnoreAdd(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "送られた内容を読めませんでした", http.StatusBadRequest)
		return
	}
	selected := make(map[string]bool)
	for _, u := range r.PostForm["url"] {
		selected[u] = true
	}

	// 履歴にあるページだけを、タイトルと一緒に登録する
	stats, err := getURLStats(s.db, SearchFilter{})
	if err != nil {
		s.renderError(w, err)
		return
	}
	var pages []IgnoredURL
	now := time.Now()
	for _, u := range stats {
		if selected[u.URL] {
			pages = append(pages, IgnoredURL{URL: u.URL, Title: u.Title, AddedAt: now})
		}
	}

	back := url.Values{"d": {r.PostForm.Get("d")}}
	if period := parseWebPeriod(r.PostForm.Get("period")).Value; period != "" {
		back.Set("period", period)
	}
	if len(pages) > 0 {
		if err := addIgnoredURLs(s.archivePath, pages); err != nil {
			s.renderError(w, err)
			return
		}
		if _, err := s.reloadIgnoredURLs(); err != nil {
			s.renderError(w, err)
			return
		}
		back.Set("ignored", strconv.Itoa(len(pages)))
	}
	http.Redirect(w, r, "/domain?"+back.Encode(), http.StatusSeeOther)
}

// handleIgnoreRemove はページをイグノアリストから外す
func (s *WebServer) handleIgnoreRemove(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "送られた内容を読めませんでした", http.StatusBadRequest)
		return
	}
	if _, err := removeIgnoredURLs(s.archivePath, r.PostForm["url"]); err != nil {
		s.renderError(w, err)
		return
	}
	if _, err := s.reloadIgnoredURLs(); err != nil {
		s.renderError(w, err)
		return
	}
	target := "/ignore"
	if period := parseWebPeriod(r.PostForm.Get("period")).Value; period != "" {
		target += "?period=" + period
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
