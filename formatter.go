package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Formatter は分析結果を特定の形式で書き出す
// 結果に入っている項目だけを出力し、空の項目は見出しも出さない
type Formatter interface {
	Format(w io.Writer, result AnalysisResult) error
}

// newFormatter は設定に合うFormatterを返す
func newFormatter(config Config) Formatter {
	switch {
	case config.JSONOutput:
		return jsonFormatter{}
	case config.CSVOutput:
		return csvFormatter{delimiter: ','}
	case config.TSVOutput:
		return csvFormatter{delimiter: '\t'}
	default:
		return textFormatter{}
	}
}

// jsonFormatter はJSON形式で出力する
type jsonFormatter struct{}

// Format は結果全体を1つのJSONオブジェクトとして書き出す
func (jsonFormatter) Format(w io.Writer, result AnalysisResult) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		return fmt.Errorf("JSON出力エラー: %w", err)
	}
	return nil
}

// csvFormatter はCSV・TSVなどの区切り文字形式で出力する
type csvFormatter struct {
	delimiter rune
}

// Format は項目ごとの表を、空行で区切って書き出す
func (f csvFormatter) Format(w io.Writer, result AnalysisResult) error {
	writer := csv.NewWriter(w)
	writer.Comma = f.delimiter

	wrote := false
	for _, section := range csvSections(result) {
		if len(section.rows) == 0 {
			continue
		}
		if wrote {
			_ = writer.Write(nil)
		}
		wrote = true
		_ = writer.Write(section.header)
		_ = writer.WriteAll(section.rows)
	}

	// 途中の書き込みエラーは、最後にまとめて Error で受け取れる
	writer.Flush()
	if err := writer.Error(); err != nil {
		return fmt.Errorf("CSV・TSV出力エラー: %w", err)
	}
	return nil
}

// csvSection は見出し付きの表1つ分
type csvSection struct {
	header []string
	rows   [][]string
}

// csvSections は結果を出力順の表に変換する
func csvSections(result AnalysisResult) []csvSection {
	history := csvSection{header: []string{"visit_time", "title", "domain", "url"}}
	for _, v := range result.RecentVisits {
		history.rows = append(history.rows, []string{v.VisitTime.Format(TimeFormatFull), v.Title, v.Domain, v.URL})
	}

	domains := csvSection{header: []string{"domain", "visit_count"}}
	for _, s := range result.DomainStats {
		domains.rows = append(domains.rows, []string{s.Domain, strconv.Itoa(s.VisitCount)})
	}

	hourly := csvSection{header: []string{"hour", "visit_count"}}
	for _, s := range result.HourlyStats {
		hourly.rows = append(hourly.rows, []string{formatHour(s.Hour), strconv.Itoa(s.VisitCount)})
	}

	daily := csvSection{header: []string{"date", "visit_count"}}
	for _, s := range result.DailyStats {
		daily.rows = append(daily.rows, []string{s.Date, strconv.Itoa(s.VisitCount)})
	}

	pages := csvSection{header: []string{"title", "url", "domain", "visit_count", "last_visit"}}
	for _, p := range result.TopPages {
		pages.rows = append(pages.rows, []string{p.Title, p.URL, p.Domain, strconv.Itoa(p.VisitCount), p.LastVisit.Format(TimeFormatFull)})
	}

	return []csvSection{history, domains, hourly, daily, pages}
}

// textFormatter はターミナルで読むためのテキスト形式で出力する
type textFormatter struct{}

// Format は見出しと項目ごとの一覧・棒グラフを書き出す
func (textFormatter) Format(w io.Writer, result AnalysisResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "\n📊 %s 履歴分析結果\n", result.browserName)
	b.WriteString("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━\n")
	fmt.Fprintf(&b, "総訪問数: %d\n\n", result.TotalVisits)

	if len(result.RecentVisits) > 0 {
		writeTextHeading(&b, "📝 最近の訪問履歴")
		for _, v := range result.RecentVisits {
			fmt.Fprintf(&b, "  %s  %s\n", v.VisitTime.Format(TimeFormatDateTime), textTitle(v.Title))
			if v.Domain != "" {
				fmt.Fprintf(&b, "              📍 %s\n", v.Domain)
			}
		}
		b.WriteString("\n")
	}

	domains := make([]chartRow, 0, len(result.DomainStats))
	for _, s := range result.DomainStats {
		domains = append(domains, chartRow{fmt.Sprintf("%-20s", s.Domain), s.VisitCount})
	}
	writeBarChart(&b, fmt.Sprintf("🌐 ドメイン別訪問数 (Top %d)", len(domains)), domains)

	hourly := make([]chartRow, 0, len(result.HourlyStats))
	for _, s := range result.HourlyStats {
		hourly = append(hourly, chartRow{formatHour(s.Hour) + " ", s.VisitCount})
	}
	writeBarChart(&b, "⏰ 時間帯別訪問数", hourly)

	daily := make([]chartRow, 0, len(result.DailyStats))
	for _, s := range result.DailyStats {
		daily = append(daily, chartRow{s.Date + " ", s.VisitCount})
	}
	writeBarChart(&b, fmt.Sprintf("📅 日別訪問数 (過去%d日間)", len(daily)), daily)

	if len(result.TopPages) > 0 {
		writeTextHeading(&b, fmt.Sprintf("⭐ よく見るページ (Top %d)", len(result.TopPages)))
		for i, p := range result.TopPages {
			fmt.Fprintf(&b, "  %2d. %s\n", i+1, textTitle(p.Title))
			fmt.Fprintf(&b, "      %d回  最後に見た日時: %s\n", p.VisitCount, p.LastVisit.Format(TimeFormatDateTime))
			fmt.Fprintf(&b, "      %s\n", p.URL)
		}
		b.WriteString("\n")
	}

	if _, err := io.WriteString(w, b.String()); err != nil {
		return fmt.Errorf("テキスト出力エラー: %w", err)
	}
	return nil
}

// chartRow は棒グラフの1行
type chartRow struct {
	label string
	count int
}

// writeBarChart は最大値を BarChartWidth とする棒グラフを書き出す
func writeBarChart(b *strings.Builder, heading string, rows []chartRow) {
	if len(rows) == 0 {
		return
	}
	maxCount := 0
	for _, row := range rows {
		maxCount = max(maxCount, row.count)
	}

	writeTextHeading(b, heading)
	for _, row := range rows {
		barLen := 0
		if maxCount > 0 {
			barLen = row.count * BarChartWidth / maxCount
		}
		fmt.Fprintf(b, "  %s %s %d\n", row.label, strings.Repeat("█", barLen), row.count)
	}
	b.WriteString("\n")
}

// writeTextHeading は項目の見出しと区切り線を書き出す
func writeTextHeading(b *strings.Builder, heading string) {
	b.WriteString(heading + "\n─────────────────────────────────────────\n")
}

// textTitle はタイトルを一覧に収まる幅にする
func textTitle(title string) string {
	if title == "" {
		title = "(タイトルなし)"
	}
	return truncateText(title, TitleTruncateLength)
}

// formatHour は時間帯を 09:00 の形で表す
func formatHour(hour int) string {
	return fmt.Sprintf("%02d:00", hour)
}
