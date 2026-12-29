package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// 2026-06-10（水）の15時を現在とする
func reportNow() time.Time {
	return time.Date(2026, 6, 10, 15, 0, 0, 0, time.Local)
}

func TestBuildReport(t *testing.T) {
	setLocalTimezone(t, "JST", 9)
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	now := reportNow()
	day := func(offset, hour int) time.Time {
		return startOfDay(now).AddDate(0, 0, offset).Add(time.Duration(hour) * time.Hour)
	}
	insertVisits(t, db, []visitFixture{
		// 期間よりずっと前
		{"https://old.example/", "昔", day(-60, 10)},
		// 前の期間（5/28〜6/3 15:00）
		{"https://github.com/a", "A", day(-13, 0)},
		{"https://news.example/", "ニュース", day(-8, 10)},
		{"https://news.example/", "ニュース", day(-8, 11)},
		// 前の期間の最終日だが、現在と同じ時刻より後なので数えない
		{"https://news.example/", "ニュース", day(-7, 16)},
		// 今回の期間（6/4〜6/10）
		{"https://github.com/a", "A", day(-6, 0)},
		{"https://github.com/a?utm_source=x", "A", day(-1, 10)},
		{"https://github.com/b", "B", day(0, 8)},
		{"https://news.example/", "ニュース", day(0, 9)},
		{"https://old.example/", "昔", day(0, 10)},
		{"https://new.example/", "新しい", day(0, 11)},
		{"https://secret.example/", "秘密", day(0, 12)},
	})
	filter := SearchFilter{IgnoreDomains: []string{"secret.example"}}

	r, err := buildReport(newSQLiteRepository(db), reportKinds["week"], filter, now)
	if err != nil {
		t.Fatal(err)
	}

	if r.Total != 6 || r.PrevTotal != 3 {
		t.Errorf("総訪問数 = %d（前の期間 %d）, want 6（3）", r.Total, r.PrevTotal)
	}
	wantDomains := []reportDomain{{"github.com", 3, 1}, {"new.example", 1, 0}, {"news.example", 1, 2}, {"old.example", 1, 0}}
	if !slices.Equal(r.Domains, wantDomains) {
		t.Errorf("ドメイン = %+v", r.Domains)
	}
	if want := []reportDomain{{"github.com", 3, 1}, {"old.example", 1, 0}}; !slices.Equal(r.Increased, want) {
		t.Errorf("増えたドメイン = %+v", r.Increased)
	}
	// old.example は60日前に訪れているので、初めてではない
	if want := []DomainStats{{"new.example", 1}}; !slices.Equal(r.NewDomains, want) {
		t.Errorf("初めて訪れたドメイン = %+v", r.NewDomains)
	}
	if r.Pages[0].URL != "https://github.com/a" || r.Pages[0].VisitCount != 2 {
		t.Errorf("1位のページ = %+v", r.Pages[0])
	}
	if len(r.Daily) != 7 || r.Daily[0] != (DailyStats{"2026-06-04", 1}) || r.Daily[1].VisitCount != 0 || r.Daily[6] != (DailyStats{"2026-06-10", 4}) {
		t.Errorf("日別 = %+v", r.Daily)
	}

	md := r.markdown()
	for _, want := range []string{
		"# 週次ふりかえり（2026-06-04〜2026-06-10）",
		"- 総訪問数: 6回",
		"- 前の期間（2026-05-28〜2026-06-03 15:00まで）: 3回、+3（+100%）",
		"| 2026-06-10（水） | 4 | ████████████████████ |",
		"| news.example | 1 | -1 |",
		"1. [A](https://github.com/a)（2回）",
		"- github.com: +2（1回から3回）",
		"- new.example（1回）",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("%q がない:\n%s", want, md)
		}
	}
	if strings.Contains(md, "secret") || strings.Contains(md, "秘密") {
		t.Errorf("イグノアリストのドメインが出ている:\n%s", md)
	}

	t.Run("最終日を指定すると、その日いっぱいまで比べる", func(t *testing.T) {
		filter := filter
		filter.To = day(-1, 0)
		r, err := buildReport(newSQLiteRepository(db), reportKinds["week"], filter, now)
		if err != nil {
			t.Fatal(err)
		}
		// 前の期間は 5/27〜6/2、今回は 6/3〜6/9
		if r.Total != 3 || r.PrevTotal != 3 || r.InProgress {
			t.Errorf("総訪問数 = %d（前の期間 %d）, InProgress = %v", r.Total, r.PrevTotal, r.InProgress)
		}
		if md := r.markdown(); !strings.Contains(md, "（2026-06-03〜2026-06-09）") || !strings.Contains(md, "（2026-05-27〜2026-06-02）: 3回、±0") {
			t.Errorf("期間の表示が違う:\n%s", md)
		}
	})

	t.Run("月次は30日間", func(t *testing.T) {
		r, err := buildReport(newSQLiteRepository(db), reportKinds["month"], filter, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Daily) != 30 || r.Total != 10 {
			t.Errorf("日数 = %d, 総訪問数 = %d", len(r.Daily), r.Total)
		}
	})

	t.Run("キーワードで絞ったときは、初めて訪れたドメインを出さない", func(t *testing.T) {
		filter := filter
		filter.Keyword = "new.example"
		r, err := buildReport(newSQLiteRepository(db), reportKinds["week"], filter, now)
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 1 || len(r.NewDomains) != 0 {
			t.Errorf("総訪問数 = %d, 初めて訪れたドメイン = %+v", r.Total, r.NewDomains)
		}
	})
}

func TestReportWithoutHistory(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	now := reportNow()

	r, err := buildReport(newSQLiteRepository(db), reportKinds["week"], SearchFilter{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if md := r.markdown(); !strings.Contains(md, "この期間の閲覧はありません") || !strings.Contains(md, "記録なし") {
		t.Errorf("空の履歴の表示:\n%s", md)
	}

	// 期間より前の記録がなければ、増減も「初めて」も判断できない
	insertVisits(t, db, []visitFixture{{"https://example.com/", "例", now.Add(-time.Hour)}})
	r, err = buildReport(newSQLiteRepository(db), reportKinds["week"], SearchFilter{}, now)
	if err != nil {
		t.Fatal(err)
	}
	md := r.markdown()
	if !strings.Contains(md, "記録なし") || strings.Contains(md, "初めて訪れた") || strings.Contains(md, "増えた") || strings.Contains(md, "との差") {
		t.Errorf("比較できないときの表示:\n%s", md)
	}

	// 前の期間の途中から記録があるときは、その旨を添える
	insertVisits(t, db, []visitFixture{{"https://example.com/", "例", now.AddDate(0, 0, -9)}})
	r, err = buildReport(newSQLiteRepository(db), reportKinds["week"], SearchFilter{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if md := r.markdown(); !strings.Contains(md, "記録が2026-06-01からのため") {
		t.Errorf("記録が途中からのときの表示:\n%s", md)
	}
}

func TestFormatPageLink(t *testing.T) {
	tests := []struct {
		name string
		page PageStats
		want string
	}{
		{"記号を含むタイトル", PageStats{Title: "a|b [c] *d*\n<img>", URL: "https://example.com/"}, `[a\|b \[c\] \*d\* \<img\>](https://example.com/)`},
		{"括弧を含むURL", PageStats{Title: "Go", URL: "https://ja.wikipedia.org/wiki/Go_(x)"}, "[Go](https://ja.wikipedia.org/wiki/Go_%28x%29)"},
		{"タイトルなし", PageStats{URL: "https://example.com/a"}, "[https://example.com/a](https://example.com/a)"},
		{"http以外はリンクにしない", PageStats{Title: "メモ", URL: "file:///Users/x/memo.html"}, "メモ"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatPageLink(tt.page); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
