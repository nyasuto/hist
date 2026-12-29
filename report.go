package main

import (
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// ふりかえりレポートの掲載件数
const (
	reportDomainLimit    = 10
	reportPageLimit      = 10
	reportIncreasedLimit = 5
	reportNewDomainLimit = 10
	// reportTitleWidth はページタイトルの最大表示幅（全角は2）
	reportTitleWidth = 80
)

// reportKind はレポートの種類
type reportKind struct {
	title string
	days  int
}

// reportKinds は -report に指定できる値
// 前の期間と同じ長さで比べるため、月次も暦の月ではなく30日間とする
var reportKinds = map[string]reportKind{
	"week":  {"週次ふりかえり", 7},
	"month": {"月次ふりかえり", 30},
}

// reportDomain はドメインごとの、今回と前の期間の訪問数
type reportDomain struct {
	Domain string
	Count  int
	Prev   int
}

// report はふりかえりレポートの内容
type report struct {
	Title  string
	Filter SearchFilter

	// 今回の期間は Start 以上 End 未満、前の期間は PrevStart 以上 PrevEnd 未満
	Start, End         time.Time
	PrevStart, PrevEnd time.Time
	// InProgress は、期間の最終日がまだ終わっていないことを表す
	InProgress bool

	Total     int
	PrevTotal int
	// OldestVisit は記録に残っている最も古い訪問。記録がなければゼロ値
	OldestVisit time.Time

	Daily      []DailyStats // 古い順。訪問のない日も含む
	Domains    []reportDomain
	Pages      []PageStats
	Increased  []reportDomain
	NewDomains []DomainStats
}

// hasPrevious は前の期間の記録があり、比べられるかを返す
func (r *report) hasPrevious() bool {
	return !r.OldestVisit.IsZero() && r.OldestVisit.Before(r.PrevEnd)
}

// canFindNewDomains は「初めて訪れたドメイン」を判断できるかを返す
// 期間より前の記録がないときと、キーワードで絞ったときは判断できない
func (r *report) canFindNewDomains() bool {
	return !r.OldestVisit.IsZero() && r.OldestVisit.Before(r.Start) && r.Filter.Keyword == ""
}

// buildReport は期間中の閲覧を集計する
// filter.To があればその日を、なければ今日を期間の最終日とする
func buildReport(db *sql.DB, kind reportKind, filter SearchFilter, now time.Time) (*report, error) {
	lastDay := startOfDay(now)
	if !filter.To.IsZero() && filter.To.Before(lastDay) {
		lastDay = filter.To
	}
	r := &report{
		Title:  kind.title,
		Filter: filter,
		Start:  lastDay.AddDate(0, 0, 1-kind.days),
		End:    lastDay.AddDate(0, 0, 1),
	}
	// 最終日が途中なら、前の期間も同じ時刻までにして長さをそろえる
	if now.Before(r.End) {
		r.End = now
		r.InProgress = true
	}
	r.PrevStart = r.Start.AddDate(0, 0, -kind.days)
	r.PrevEnd = r.End.AddDate(0, 0, -kind.days)

	var err error
	if r.OldestVisit, err = getOldestVisitTime(db); err != nil {
		return nil, err
	}

	// 初めて訪れたドメインを調べるため、期間より前の訪問もすべて読む
	filter.From = time.Time{}
	filter.To = lastDay
	visits, err := getVisitsForStats(db, filter)
	if err != nil {
		return nil, err
	}
	r.aggregate(visits)
	return r, nil
}

// getOldestVisitTime は記録に残っている最も古い訪問の時刻を取得する
func getOldestVisitTime(db *sql.DB) (time.Time, error) {
	var oldest sql.NullFloat64
	if err := db.QueryRow("SELECT MIN(visit_time) FROM history_visits").Scan(&oldest); err != nil {
		return time.Time{}, fmt.Errorf("最も古い訪問の取得に失敗: %w", err)
	}
	if !oldest.Valid {
		return time.Time{}, nil
	}
	return convertCoreDataTimestamp(oldest.Float64), nil
}

// aggregate は新しい順に並んだ訪問から、レポートの各項目を集計する
func (r *report) aggregate(visits []HistoryVisit) {
	var current []HistoryVisit
	domains := make(map[string]*reportDomain)
	seenBefore := make(map[string]bool) // 期間より前に訪れたドメイン
	daily := make(map[string]int)

	domainOf := func(v HistoryVisit) *reportDomain {
		name := v.Domain
		if name == "" {
			name = "不明"
		}
		if domains[name] == nil {
			domains[name] = &reportDomain{Domain: name}
		}
		return domains[name]
	}

	for _, v := range visits {
		d := domainOf(v)
		if v.VisitTime.Before(r.Start) {
			seenBefore[d.Domain] = true
			if !v.VisitTime.Before(r.PrevStart) && v.VisitTime.Before(r.PrevEnd) {
				d.Prev++
				r.PrevTotal++
			}
			continue
		}
		if !v.VisitTime.Before(r.End) {
			continue
		}
		d.Count++
		current = append(current, v)
		daily[v.VisitTime.Format(TimeFormatDate)]++
	}
	r.Total = len(current)
	r.Pages = rankPages(current, reportPageLimit)

	for day := r.Start; day.Before(r.End); day = day.AddDate(0, 0, 1) {
		date := day.Format(TimeFormatDate)
		r.Daily = append(r.Daily, DailyStats{Date: date, VisitCount: daily[date]})
	}

	for _, d := range domains {
		if d.Count == 0 {
			continue
		}
		r.Domains = append(r.Domains, *d)
		isNew := r.canFindNewDomains() && !seenBefore[d.Domain]
		if isNew {
			if d.Domain != "不明" {
				r.NewDomains = append(r.NewDomains, DomainStats{Domain: d.Domain, VisitCount: d.Count})
			}
		} else if r.hasPrevious() && d.Count > d.Prev {
			r.Increased = append(r.Increased, *d)
		}
	}
	sort.Slice(r.Domains, func(i, j int) bool {
		a, b := r.Domains[i], r.Domains[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Domain < b.Domain
	})
	sort.Slice(r.Increased, func(i, j int) bool {
		a, b := r.Increased[i], r.Increased[j]
		if a.Count-a.Prev != b.Count-b.Prev {
			return a.Count-a.Prev > b.Count-b.Prev
		}
		return a.Domain < b.Domain
	})
	sort.Slice(r.NewDomains, func(i, j int) bool {
		a, b := r.NewDomains[i], r.NewDomains[j]
		if a.VisitCount != b.VisitCount {
			return a.VisitCount > b.VisitCount
		}
		return a.Domain < b.Domain
	})
}

// markdown はレポートをMarkdownにする
func (r *report) markdown() string {
	var b strings.Builder

	lastDay := r.End.Add(-time.Nanosecond)
	fmt.Fprintf(&b, "# %s（%s〜%s）\n\n", r.Title, r.Start.Format(TimeFormatDate), lastDay.Format(TimeFormatDate))
	if r.Filter.Keyword != "" {
		fmt.Fprintf(&b, "- キーワード: %s\n", escapeMarkdown(r.Filter.Keyword))
	}
	if r.Filter.Domain != "" {
		fmt.Fprintf(&b, "- ドメイン: %s\n", escapeMarkdown(r.Filter.Domain))
	}
	fmt.Fprintf(&b, "- 総訪問数: %d回\n", r.Total)

	prevPeriod := fmt.Sprintf("%s〜%s", r.PrevStart.Format(TimeFormatDate), r.PrevEnd.Add(-time.Nanosecond).Format(TimeFormatDate))
	if r.InProgress {
		prevPeriod += r.PrevEnd.Format(" 15:04") + "まで"
	}
	if r.hasPrevious() {
		fmt.Fprintf(&b, "- 前の期間（%s）: %d回、%s\n", prevPeriod, r.PrevTotal, formatChange(r.Total, r.PrevTotal))
		if startOfDay(r.OldestVisit).After(r.PrevStart) {
			fmt.Fprintf(&b, "- 記録が%sからのため、前の期間の値は途中からの分だけです\n", r.OldestVisit.Format(TimeFormatDate))
		}
	} else {
		fmt.Fprintf(&b, "- 前の期間（%s）: 記録なし\n", prevPeriod)
	}

	if r.Total == 0 {
		b.WriteString("\nこの期間の閲覧はありません。\n")
		return b.String()
	}

	b.WriteString("\n## 日別の推移\n\n| 日付 | 訪問数 | |\n|---|---:|---|\n")
	maxCount := 0
	for _, d := range r.Daily {
		maxCount = max(maxCount, d.VisitCount)
	}
	for _, d := range r.Daily {
		bar := strings.Repeat("█", d.VisitCount*BarChartWidth/maxCount)
		fmt.Fprintf(&b, "| %s | %d | %s |\n", formatDateWithWeekday(d.Date), d.VisitCount, bar)
	}

	b.WriteString("\n## よく見たドメイン\n\n")
	if r.hasPrevious() {
		b.WriteString("| ドメイン | 訪問数 | 前の期間との差 |\n|---|---:|---:|\n")
	} else {
		b.WriteString("| ドメイン | 訪問数 |\n|---|---:|\n")
	}
	for _, d := range r.Domains[:min(reportDomainLimit, len(r.Domains))] {
		fmt.Fprintf(&b, "| %s | %d |", escapeMarkdown(d.Domain), d.Count)
		if r.hasPrevious() {
			fmt.Fprintf(&b, " %s |", formatDiff(d.Count-d.Prev))
		}
		b.WriteString("\n")
	}

	b.WriteString("\n## よく見たページ\n\n")
	for i, p := range r.Pages {
		fmt.Fprintf(&b, "%d. %s（%d回）\n", i+1, formatPageLink(p), p.VisitCount)
	}

	if len(r.Increased) > 0 {
		b.WriteString("\n## 前の期間から増えたドメイン\n\n")
		for _, d := range r.Increased[:min(reportIncreasedLimit, len(r.Increased))] {
			fmt.Fprintf(&b, "- %s: %s（%d回から%d回）\n", escapeMarkdown(d.Domain), formatDiff(d.Count-d.Prev), d.Prev, d.Count)
		}
	}

	if len(r.NewDomains) > 0 {
		b.WriteString("\n## 初めて訪れたドメイン\n\n")
		for _, d := range r.NewDomains[:min(reportNewDomainLimit, len(r.NewDomains))] {
			fmt.Fprintf(&b, "- %s（%d回）\n", escapeMarkdown(d.Domain), d.VisitCount)
		}
		if rest := len(r.NewDomains) - reportNewDomainLimit; rest > 0 {
			fmt.Fprintf(&b, "- ほか%d件\n", rest)
		}
	}

	return b.String()
}

// formatDiff は増減を符号付きで表す
func formatDiff(diff int) string {
	if diff == 0 {
		return "±0"
	}
	return fmt.Sprintf("%+d", diff)
}

// formatChange は増減を、割合も付けて表す
func formatChange(current, prev int) string {
	diff := formatDiff(current - prev)
	if prev == 0 || current == prev {
		return diff
	}
	return fmt.Sprintf("%s（%+.0f%%）", diff, float64(current-prev)/float64(prev)*100)
}

// formatDateWithWeekday は YYYY-MM-DD に曜日を付ける
func formatDateWithWeekday(date string) string {
	t, err := parseDate(date)
	if err != nil {
		return date
	}
	return date + "（" + string([]rune("日月火水木金土")[t.Weekday()]) + "）"
}

// formatPageLink はページをMarkdownのリンクにする
func formatPageLink(p PageStats) string {
	title := strings.Join(strings.Fields(p.Title), " ")
	if title == "" {
		title = p.URL
	}
	title = escapeMarkdown(truncateText(title, reportTitleWidth))
	if !strings.HasPrefix(p.URL, "https://") && !strings.HasPrefix(p.URL, "http://") {
		return title
	}
	return "[" + title + "](" + linkURLEscaper.Replace(p.URL) + ")"
}

// markdownEscaper はMarkdownやHTMLとして解釈される記号を打ち消す
var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `[`, `\[`, `]`, `\]`,
	`<`, `\<`, `>`, `\>`, `|`, `\|`, `~`, `\~`,
)

// linkURLEscaper はリンクの終わりと誤認される文字をパーセントエンコードする
var linkURLEscaper = strings.NewReplacer(
	" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", `\`, "%5C",
	"\n", "%0A", "\r", "%0D", "\t", "%09",
)

// escapeMarkdown は文字列をMarkdownにそのまま表示されるようにする
func escapeMarkdown(s string) string {
	return markdownEscaper.Replace(s)
}

// runReport はふりかえりレポートを出力する
func runReport(db *sql.DB, config Config) error {
	r, err := buildReport(db, reportKinds[config.Report], config.Filter, time.Now())
	if err != nil {
		return err
	}
	if config.OutputFile == "" {
		_, err = fmt.Print(r.markdown())
		return err
	}
	if err := os.WriteFile(config.OutputFile, []byte(r.markdown()), 0o644); err != nil {
		return fmt.Errorf("レポートの保存に失敗: %w", err)
	}
	return nil
}
