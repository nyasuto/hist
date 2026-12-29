package main

import (
	"database/sql"
	"sort"
	"strings"
	"time"
)

// PageStats はページ（URL）別の統計情報
type PageStats struct {
	Title      string    `json:"title"`
	URL        string    `json:"url"`
	Domain     string    `json:"domain"`
	VisitCount int       `json:"visit_count"`
	LastVisit  time.Time `json:"last_visit"`
}

// trackingParams は流入元の計測だけに使われるクエリパラメータ
// utm_ で始まるものは isTrackingParam で判定する
var trackingParams = map[string]bool{
	"gclid":      true,
	"gclsrc":     true,
	"dclid":      true,
	"gbraid":     true,
	"wbraid":     true,
	"fbclid":     true,
	"yclid":      true,
	"msclkid":    true,
	"twclid":     true,
	"ttclid":     true,
	"igshid":     true,
	"mc_cid":     true,
	"mc_eid":     true,
	"_ga":        true,
	"_gl":        true,
	"_hsenc":     true,
	"_hsmi":      true,
	"mkt_tok":    true,
	"ref_src":    true,
	"ref_url":    true,
	"oly_enc_id": true,
}

// isTrackingParam は計測用のパラメータ名かを判定する
func isTrackingParam(name string) bool {
	name = strings.ToLower(name)
	return strings.HasPrefix(name, "utm_") || trackingParams[name]
}

// stripTrackingParams はURLから計測用のパラメータだけを取り除く
// ほかのパラメータは、順序も表記も変えない
func stripTrackingParams(rawURL string) string {
	rest, fragment, hasFragment := strings.Cut(rawURL, "#")
	base, query, hasQuery := strings.Cut(rest, "?")
	if !hasQuery {
		return rawURL
	}

	var kept []string
	removed := false
	for _, param := range strings.Split(query, "&") {
		name, _, _ := strings.Cut(param, "=")
		if isTrackingParam(name) {
			removed = true
			continue
		}
		kept = append(kept, param)
	}
	if !removed {
		return rawURL
	}

	result := base
	if len(kept) > 0 {
		result += "?" + strings.Join(kept, "&")
	}
	if hasFragment {
		result += "#" + fragment
	}
	return result
}

// getVisitsForStats は条件に合う訪問をすべて、新しい順に取得する
// Domainには、domain_expansionではなくURLのホスト名を入れる
func getVisitsForStats(db *sql.DB, filter SearchFilter) ([]HistoryVisit, error) {
	query, args := NewQueryBuilder(historyBaseQuery).
		WithFilter(filter).
		OrderByDesc("hv.visit_time").
		Build()
	visits, err := executeHistoryQuery(db, query, args)
	if err != nil {
		return nil, err
	}

	kept := visits[:0]
	for _, v := range visits {
		v.Domain = extractDomain(v.URL)
		if !shouldIgnoreDomain(v.Domain, filter.IgnoreDomains) {
			kept = append(kept, v)
		}
	}
	return kept, nil
}

// rankPages は新しい順に並んだ訪問を、ページごとに集計して訪問数の多い順に返す
func rankPages(visits []HistoryVisit, limit int) []PageStats {
	index := make(map[string]int)
	var pages []PageStats
	for _, v := range visits {
		url := stripTrackingParams(v.URL)
		i, ok := index[url]
		if !ok {
			i = len(pages)
			index[url] = i
			pages = append(pages, PageStats{URL: url, Domain: v.Domain, LastVisit: v.VisitTime})
		}
		pages[i].VisitCount++
		// 空でない最新のタイトルを使う
		if pages[i].Title == "" {
			pages[i].Title = v.Title
		}
	}

	// 訪問数が同じページは、最後に見た日時の新しい順のままにする
	sort.SliceStable(pages, func(i, j int) bool {
		return pages[i].VisitCount > pages[j].VisitCount
	})
	if limit > 0 && len(pages) > limit {
		pages = pages[:limit]
	}
	return pages
}

// getTopPages はよく見るページのランキングを取得
func getTopPages(db *sql.DB, limit int, filter SearchFilter) ([]PageStats, error) {
	visits, err := getVisitsForStats(db, filter)
	if err != nil {
		return nil, err
	}
	return rankPages(visits, limit), nil
}
