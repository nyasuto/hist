package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sampleResult は全項目が入った分析結果を返す
func sampleResult() AnalysisResult {
	at := time.Date(2025, 1, 2, 8, 30, 0, 0, time.Local)
	return AnalysisResult{
		TotalVisits:  3,
		RecentVisits: []HistoryVisit{{URL: "https://example.com/a,b", Title: `例 "引用"`, Domain: "example", VisitTime: at}, {URL: "https://example.org/", VisitTime: at}},
		DomainStats:  []DomainStats{{"example.com", 2}, {"example.org", 1}},
		HourlyStats:  []HourlyStats{{8, 2}, {9, 0}},
		DailyStats:   []DailyStats{{"2025-01-02", 2}},
		TopPages:     []PageStats{{Title: "例", URL: "https://example.com/", Domain: "example.com", VisitCount: 2, LastVisit: at}},
		browserName:  "Safari",
	}
}

func TestFormatterOutput(t *testing.T) {
	bar := func(n int) string { return strings.Repeat("█", n) }
	heavy, light := strings.Repeat("━", 40), strings.Repeat("─", 41)

	tests := []struct {
		name      string
		formatter Formatter
		result    AnalysisResult
		want      string
	}{
		{"CSV", csvFormatter{delimiter: ','}, sampleResult(), `visit_time,title,domain,url
2025-01-02 08:30:00,"例 ""引用""",example,"https://example.com/a,b"
2025-01-02 08:30:00,,,https://example.org/

domain,visit_count
example.com,2
example.org,1

hour,visit_count
08:00,2
09:00,0

date,visit_count
2025-01-02,2

title,url,domain,visit_count,last_visit
例,https://example.com/,example.com,2,2025-01-02 08:30:00
`},
		{"TSVで一部の項目だけ", csvFormatter{delimiter: '\t'}, AnalysisResult{DomainStats: []DomainStats{{"example.com", 2}}}, "domain\tvisit_count\nexample.com\t2\n"},
		{"CSVで結果なし", csvFormatter{delimiter: ','}, AnalysisResult{}, ""},
		{"テキスト", textFormatter{}, sampleResult(), `
📊 Safari 履歴分析結果
` + heavy + `
総訪問数: 3

📝 最近の訪問履歴
` + light + `
  2025-01-02 08:30  例 "引用"
              📍 example
  2025-01-02 08:30  (タイトルなし)

🌐 ドメイン別訪問数 (Top 2)
` + light + `
  example.com          ` + bar(20) + ` 2
  example.org          ` + bar(10) + ` 1

⏰ 時間帯別訪問数
` + light + `
  08:00  ` + bar(20) + ` 2
  09:00   0

📅 日別訪問数 (過去1日間)
` + light + `
  2025-01-02  ` + bar(20) + ` 2

⭐ よく見るページ (Top 1)
` + light + `
   1. 例
      2回  最後に見た日時: 2025-01-02 08:30
      https://example.com/

`},
		{"テキストで訪問が0件の時間帯だけ", textFormatter{}, AnalysisResult{HourlyStats: []HourlyStats{{8, 0}}, browserName: "Safari"}, `
📊 Safari 履歴分析結果
` + heavy + `
総訪問数: 0

⏰ 時間帯別訪問数
` + light + `
  08:00   0

`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tt.formatter.Format(&buf, tt.result); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("出力が期待と異なる\n--- got\n%s\n--- want\n%s", got, tt.want)
			}
		})
	}
}

func TestJSONFormatter(t *testing.T) {
	var buf bytes.Buffer
	if err := (jsonFormatter{}).Format(&buf, sampleResult()); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"total_visits", "recent_visits", "domain_stats", "hourly_stats", "daily_stats", "top_pages"} {
		if _, ok := got[key]; !ok {
			t.Errorf("%s がない", key)
		}
	}
}

// failingWriter は書き込みに必ず失敗する
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("書き込み失敗") }

// TestFormatterWriteError は、ディスクの空き不足などの書き込みエラーを見落とさないことのテスト
func TestFormatterWriteError(t *testing.T) {
	for _, f := range []Formatter{jsonFormatter{}, csvFormatter{delimiter: ','}, textFormatter{}} {
		if err := f.Format(failingWriter{}, sampleResult()); err == nil {
			t.Errorf("%T: エラーが返らない", f)
		}
	}
}

// TestOutputResultToFile は、どの形式でも -output のファイルに書き出すことのテスト
func TestOutputResultToFile(t *testing.T) {
	configs := map[string]Config{
		"総訪問数":           {},
		"visit_time,":    {CSVOutput: true},
		"visit_time\t":   {TSVOutput: true},
		`"total_visits"`: {JSONOutput: true},
	}
	for want, config := range configs {
		config.OutputFile = filepath.Join(t.TempDir(), "out")
		if err := outputResult(sampleResult(), config); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(config.OutputFile)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), want) {
			t.Errorf("ファイルに %q がない: %q", want, got)
		}
	}
}
