package main

import (
	"encoding/json"
	"strings"
	"time"
)

// QueryBuilder はSQLクエリのWHERE句を動的に構築するビルダー
type QueryBuilder struct {
	baseQuery string
	where     strings.Builder
	args      []interface{}
}

// NewQueryBuilder は新しいQueryBuilderを作成
func NewQueryBuilder(baseQuery string) *QueryBuilder {
	return &QueryBuilder{
		baseQuery: baseQuery,
		args:      []interface{}{},
	}
}

// WithKeyword はキーワード検索条件を追加（URL・タイトルの部分一致）
func (qb *QueryBuilder) WithKeyword(keyword string) *QueryBuilder {
	if keyword != "" {
		qb.where.WriteString(` AND (hi.url LIKE ? OR hv.title LIKE ?)`)
		likePattern := "%" + keyword + "%"
		qb.args = append(qb.args, likePattern, likePattern)
	}
	return qb
}

// WithDomain はドメインフィルタ条件を追加
// domain_expansionとの完全一致、またはURLのホスト名（ポートは除く）との一致をチェック
// 例: "learn.microsoft.com" は URL="https://learn.microsoft.com/..." にマッチ
func (qb *QueryBuilder) WithDomain(domain string) *QueryBuilder {
	if domain != "" {
		qb.where.WriteString(` AND (hi.domain_expansion = ? OR (` + urlHostExpr + `) = ?)`)
		qb.args = append(qb.args, domain, strings.ToLower(domain))
	}
	return qb
}

// urlHostExpr はURLのホスト名を取り出すSQL式（extractDomain と同じ結果になる）
// ホスト名の後ろに来る ? # : を / にそろえてから、最初の / までを取り出す
const urlHostExpr = `CASE WHEN instr(url, '://') > 0 THEN ` +
	`substr(` + urlAfterScheme + `, 1, instr(` + urlAfterScheme + `, '/') - 1) ELSE '' END`

const urlAfterScheme = `(replace(replace(replace(substr(url, instr(url, '://') + 3), '?', '/'), '#', '/'), ':', '/') || '/')`

// WithIgnoreDomains は除外ドメイン条件を追加
// サブドメインも含めて除外（例: "google" → "google.com", "accounts.google.com" 等を除外）
// 判定は shouldIgnoreDomain と同じで、ホスト名を . で区切った並びに一致するかを見る
func (qb *QueryBuilder) WithIgnoreDomains(domains []string) *QueryBuilder {
	var conditions []string
	for _, d := range domains {
		if d != "" {
			conditions = append(conditions, `instr(host, ?) > 0`)
			qb.args = append(qb.args, "."+d+".")
		}
	}
	if len(conditions) == 0 {
		return qb
	}

	// 訪問ごとにホスト名を計算し直さないよう、MATERIALIZED でページごとに1回だけ計算する
	qb.where.WriteString(` AND hi.id NOT IN (` +
		`WITH hosts AS MATERIALIZED (SELECT id, '.' || ` + urlHostExpr + ` || '.' AS host FROM history_items) ` +
		`SELECT id FROM hosts WHERE ` + strings.Join(conditions, ` OR `) + `)`)
	return qb
}

// WithIgnoreURLs は除外するページの条件を追加。URLが完全に一致するものだけを除く
func (qb *QueryBuilder) WithIgnoreURLs(urls []string) *QueryBuilder {
	if len(urls) == 0 {
		return qb
	}
	// 件数が多くてもパラメータ数の上限に当たらないよう、JSONの配列にまとめて渡す
	// 文字列のスライスの変換は失敗しない
	list, _ := json.Marshal(urls)
	qb.where.WriteString(` AND hi.url NOT IN (SELECT value FROM json_each(?))`)
	qb.args = append(qb.args, string(list))
	return qb
}

// WithDateRange は日付範囲フィルタ条件を追加
func (qb *QueryBuilder) WithDateRange(from, to time.Time) *QueryBuilder {
	if !from.IsZero() {
		qb.where.WriteString(` AND hv.visit_time >= ?`)
		qb.args = append(qb.args, convertToTimestamp(from))
	}
	if !to.IsZero() {
		// 終了日は当日いっぱい（翌日0時の直前まで）含める
		qb.where.WriteString(` AND hv.visit_time < ?`)
		qb.args = append(qb.args, convertToTimestamp(to.AddDate(0, 0, 1)))
	}
	return qb
}

// WithFilter はSearchFilter全体を適用
func (qb *QueryBuilder) WithFilter(filter SearchFilter) *QueryBuilder {
	return qb.WithKeyword(filter.Keyword).
		WithDomain(filter.Domain).
		WithDateRange(filter.From, filter.To).
		WithIgnoreDomains(filter.IgnoreDomains).
		WithIgnoreURLs(filter.IgnoreURLs)
}

// GroupBy はGROUP BY句を追加
func (qb *QueryBuilder) GroupBy(column string) *QueryBuilder {
	qb.where.WriteString(` GROUP BY ` + column)
	return qb
}

// OrderByDesc はORDER BY DESC句を追加
func (qb *QueryBuilder) OrderByDesc(column string) *QueryBuilder {
	qb.where.WriteString(` ORDER BY ` + column + ` DESC`)
	return qb
}

// Limit はLIMIT句を追加
func (qb *QueryBuilder) Limit(limit int) *QueryBuilder {
	qb.where.WriteString(` LIMIT ?`)
	qb.args = append(qb.args, limit)
	return qb
}

// Offset はOFFSET句を追加
func (qb *QueryBuilder) Offset(offset int) *QueryBuilder {
	qb.where.WriteString(` OFFSET ?`)
	qb.args = append(qb.args, offset)
	return qb
}

// Build はクエリ文字列とパラメータを返す
func (qb *QueryBuilder) Build() (string, []interface{}) {
	return qb.baseQuery + qb.where.String(), qb.args
}

// Args は現在のパラメータを返す
func (qb *QueryBuilder) Args() []interface{} {
	return qb.args
}
