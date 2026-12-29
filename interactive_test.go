package main

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestNewInteractiveModel はモデル初期化のテスト
func TestNewInteractiveModel(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	source := newTestSource(db)
	m := newInteractiveModel(source)

	if m.source != source {
		t.Error("sourceが正しく設定されていない")
	}
	if m.pageSize != 15 {
		t.Errorf("pageSize = %d, want 15", m.pageSize)
	}
	if m.cursor != 0 {
		t.Errorf("cursor = %d, want 0", m.cursor)
	}
	if m.searchMode {
		t.Error("searchModeが初期状態でtrueになっている")
	}
	if m.showDetail {
		t.Error("showDetailが初期状態でtrueになっている")
	}
}

// TestInteractiveModelInit は初期化コマンドのテスト
func TestInteractiveModelInit(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	insertTestData(t, db)

	m := newInteractiveModel(newTestSource(db))
	cmd := m.Init()

	if cmd == nil {
		t.Error("Init()がnilを返した")
	}
}

// TestInteractiveModelUpdateKeyNavigation はキーボードナビゲーションのテスト
func TestInteractiveModelUpdateKeyNavigation(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	insertTestData(t, db)

	m := newInteractiveModel(newTestSource(db))
	// 手動でvisitsを設定
	m.visits = []HistoryVisit{
		{Title: "Test 1"},
		{Title: "Test 2"},
		{Title: "Test 3"},
	}

	// 下キーでカーソル移動
	newModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = newModel.(interactiveModel)
	if m.cursor != 1 {
		t.Errorf("down後のcursor = %d, want 1", m.cursor)
	}

	// さらに下
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = newModel.(interactiveModel)
	if m.cursor != 2 {
		t.Errorf("2回目down後のcursor = %d, want 2", m.cursor)
	}

	// 最下部でさらに下を押しても動かない
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = newModel.(interactiveModel)
	if m.cursor != 2 {
		t.Errorf("最下部でdown後のcursor = %d, want 2", m.cursor)
	}

	// 上キーでカーソル移動
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = newModel.(interactiveModel)
	if m.cursor != 1 {
		t.Errorf("up後のcursor = %d, want 1", m.cursor)
	}

	// 最上部まで移動
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = newModel.(interactiveModel)
	if m.cursor != 0 {
		t.Errorf("最上部でのcursor = %d, want 0", m.cursor)
	}

	// 最上部でさらに上を押しても動かない
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyUp})
	m = newModel.(interactiveModel)
	if m.cursor != 0 {
		t.Errorf("最上部でup後のcursor = %d, want 0", m.cursor)
	}
}

// TestInteractiveModelUpdateSearchMode は検索モードのテスト
func TestInteractiveModelUpdateSearchMode(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))
	m.visits = []HistoryVisit{{Title: "Test"}}

	// / キーで検索モードに入る
	newModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m = newModel.(interactiveModel)
	if !m.searchMode {
		t.Error("/ キーで検索モードに入れていない")
	}

	// 文字を入力
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	m = newModel.(interactiveModel)
	if m.searchInput != "t" {
		t.Errorf("searchInput = %q, want %q", m.searchInput, "t")
	}

	// Escで検索モードを抜ける
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = newModel.(interactiveModel)
	if m.searchMode {
		t.Error("Escで検索モードを抜けられていない")
	}
}

// TestInteractiveModelUpdateDetailView は詳細表示のテスト
func TestInteractiveModelUpdateDetailView(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))
	m.visits = []HistoryVisit{
		{Title: "Test", URL: "https://example.com", Domain: "example"},
	}

	// Enterで詳細表示
	newModel, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = newModel.(interactiveModel)
	if !m.showDetail {
		t.Error("Enterで詳細表示に入れていない")
	}
	if m.detailVisit == nil {
		t.Error("detailVisitがnilになっている")
	}
	if m.detailVisit.Title != "Test" {
		t.Errorf("detailVisit.Title = %q, want %q", m.detailVisit.Title, "Test")
	}

	// Escで戻る
	newModel, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = newModel.(interactiveModel)
	if m.showDetail {
		t.Error("Escで詳細表示を抜けられていない")
	}
}

// TestInteractiveModelView はView関数のテスト
func TestInteractiveModelView(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))
	m.windowWidth = 80
	m.windowHeight = 24
	m.visits = []HistoryVisit{
		{Title: "Test Title", Domain: "example", URL: "https://example.com"},
	}
	m.totalVisits = 100

	view := m.View()

	// タイトルが含まれているか
	if !contains(view, "Safari 履歴ブラウザ") {
		t.Error("Viewにタイトルが含まれていない")
	}

	// 訪問数が含まれているか
	if !contains(view, "100") {
		t.Error("Viewに総訪問数が含まれていない")
	}

	// ヘルプが含まれているか
	if !contains(view, "q:終了") {
		t.Error("Viewにヘルプが含まれていない")
	}
}

// TestInteractiveModelViewDetail は詳細画面のテスト
func TestInteractiveModelViewDetail(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))
	m.windowWidth = 80
	m.windowHeight = 24
	m.showDetail = true
	m.detailVisit = &HistoryVisit{
		Title:  "Test Title",
		Domain: "example",
		URL:    "https://example.com",
	}

	view := m.View()

	// 詳細タイトルが含まれているか
	if !contains(view, "履歴詳細") {
		t.Error("詳細Viewにタイトルが含まれていない")
	}

	// URLが含まれているか
	if !contains(view, "https://example.com") {
		t.Error("詳細ViewにURLが含まれていない")
	}
}

// TestInteractiveModelViewSearch は検索モードの表示テスト
func TestInteractiveModelViewSearch(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))
	m.windowWidth = 80
	m.windowHeight = 24
	m.searchMode = true
	m.searchInput = "test"
	m.visits = []HistoryVisit{}

	view := m.View()

	// 検索プロンプトが含まれているか
	if !contains(view, "検索:") {
		t.Error("検索Viewにプロンプトが含まれていない")
	}
}

// TestVisitsLoadedMsg はメッセージ処理のテスト
func TestVisitsLoadedMsg(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))

	visits := []HistoryVisit{
		{Title: "Test 1"},
		{Title: "Test 2"},
	}

	newModel, _ := m.Update(visitsLoadedMsg{visits: visits, total: 50})
	m = newModel.(interactiveModel)

	if len(m.visits) != 2 {
		t.Errorf("visits length = %d, want 2", len(m.visits))
	}
	if m.totalVisits != 50 {
		t.Errorf("totalVisits = %d, want 50", m.totalVisits)
	}
}

// TestErrMsg はエラーメッセージ処理のテスト
func TestErrMsg(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))

	testErr := errMsg{err: nil}
	newModel, _ := m.Update(testErr)
	m = newModel.(interactiveModel)

	if m.err != nil {
		t.Error("err should be nil")
	}
}

// TestWindowSizeMsg はウィンドウサイズメッセージのテスト
func TestWindowSizeMsg(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()

	m := newInteractiveModel(newTestSource(db))

	newModel, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m = newModel.(interactiveModel)

	if m.windowWidth != 100 {
		t.Errorf("windowWidth = %d, want 100", m.windowWidth)
	}
	if m.windowHeight != 30 {
		t.Errorf("windowHeight = %d, want 30", m.windowHeight)
	}
	// pageSizeはウィンドウサイズに応じて調整される（1件につき2行）
	expectedPageSize := (30 - 10) / 2
	if m.pageSize != expectedPageSize {
		t.Errorf("pageSize = %d, want %d", m.pageSize, expectedPageSize)
	}
}

func TestInteractiveModelSearchInputJapanese(t *testing.T) {
	steps := []struct {
		name string
		msg  tea.KeyMsg
		want string
	}{
		{"日本語の確定入力", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("天気")}, "天気"},
		{"空白", tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}, "天気 "},
		{"改行を含む貼り付け", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("東京\n"), Paste: true}, "天気 東京"},
		{"Backspaceは1文字ずつ消す", tea.KeyMsg{Type: tea.KeyBackspace}, "天気 東"},
		{"キー名と同じ文字列", tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("esc")}, "天気 東esc"},
		{"矢印キーは無視", tea.KeyMsg{Type: tea.KeyLeft}, "天気 東esc"},
	}

	m := interactiveModel{searchMode: true}
	for _, s := range steps {
		newModel, _ := m.Update(s.msg)
		m = newModel.(interactiveModel)
		if m.searchInput != s.want {
			t.Fatalf("%s: searchInput = %q, want %q", s.name, m.searchInput, s.want)
		}
		if !m.searchMode {
			t.Fatalf("%s: 検索モードを抜けてしまった", s.name)
		}
	}
}

// insertManyVisits は n 件の訪問を新しい順に "page 0", "page 1", ... となるように挿入する
func insertManyVisits(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	if _, err := db.Exec(`
		WITH RECURSIVE seq(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM seq WHERE i < ? - 1)
		INSERT INTO history_items (id, url, domain_expansion) SELECT i + 1, 'https://example.com/' || i, 'example' FROM seq;
	`, n); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO history_visits (history_item, visit_time, title)
		SELECT id, 1000000 - id, 'page ' || (id - 1) FROM history_items
	`); err != nil {
		t.Fatal(err)
	}
}

// updateAll はメッセージを処理し、返されたコマンドの結果も続けて処理する
func updateAll(t *testing.T, m interactiveModel, msg tea.Msg) interactiveModel {
	t.Helper()
	for msg != nil {
		newModel, cmd := m.Update(msg)
		m = newModel.(interactiveModel)
		if m.err != nil {
			t.Fatal(m.err)
		}
		msg = nil
		if cmd != nil {
			msg = cmd()
		}
	}
	return m
}

// TestInteractiveModelScroll は最後の履歴まで進めて、常に画面に収まることのテスト
func TestInteractiveModelScroll(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	total := InteractiveLoadSize*2 + 50
	insertManyVisits(t, db, total)

	const height = 30
	m := newInteractiveModel(newTestSource(db))
	m = updateAll(t, m, tea.WindowSizeMsg{Width: 80, Height: height})
	m = updateAll(t, m, m.Init()())

	check := func() {
		t.Helper()
		view := m.View()
		if lines := strings.Count(view, "\n") + 1; lines > height {
			t.Fatalf("cursor=%d: %d行を描画していて、高さ%d行に収まらない", m.cursor, lines, height)
		}
		if want := fmt.Sprintf("page %d", m.cursor); !strings.Contains(view, want) {
			t.Fatalf("カーソル行 %q が画面にない", want)
		}
	}

	check()
	for i := 1; i < total; i++ {
		m = updateAll(t, m, tea.KeyMsg{Type: tea.KeyDown})
		if m.cursor != i {
			t.Fatalf("cursor = %d, want %d", m.cursor, i)
		}
		check()
	}
	if len(m.visits) != total {
		t.Errorf("読み込み件数 = %d, want %d", len(m.visits), total)
	}

	m = updateAll(t, m, tea.KeyMsg{Type: tea.KeyDown})
	if m.cursor != total-1 {
		t.Errorf("最後より先に進んでしまう: cursor = %d", m.cursor)
	}

	m = updateAll(t, m, tea.KeyMsg{Type: tea.KeyPgUp})
	if want := total - 1 - m.pageSize; m.cursor != want {
		t.Errorf("PgUp後のcursor = %d, want %d", m.cursor, want)
	}
	check()

	// 検索中の表示が増えても収まる
	m.searchMode = true
	check()
}

// TestInteractiveModelSmallWindow は狭い画面でも落ちないことのテスト
func TestInteractiveModelSmallWindow(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	insertManyVisits(t, db, 5)

	for _, width := range []int{0, 1, 21, 22, 40} {
		for _, height := range []int{0, 5, 12} {
			m := updateAll(t, newInteractiveModel(newTestSource(db)), tea.WindowSizeMsg{Width: width, Height: height})
			m = updateAll(t, m, m.Init()())
			m = updateAll(t, m, tea.KeyMsg{Type: tea.KeyDown})
			if !strings.Contains(m.View(), "page 1") {
				t.Errorf("幅%d、高さ%d: カーソル行が画面にない", width, height)
			}
		}
	}
}

// TestInteractiveModelFilter はCLIで指定した条件が一覧と件数に効くことのテスト
func TestInteractiveModelFilter(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	insertTestData(t, db)

	m := newInteractiveModel(newTestSource(db))
	m.filter = SearchFilter{IgnoreDomains: []string{"youtube.com"}, Keyword: "GitHub"}
	m = updateAll(t, m, m.Init()())
	if len(m.visits) != 2 || m.totalVisits != 2 {
		t.Errorf("件数 = %d, 総訪問数 = %d, want 2, 2", len(m.visits), m.totalVisits)
	}

	// キーワードだけを消し、イグノアリストは残す
	m = updateAll(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if len(m.visits) != 3 || m.totalVisits != 3 {
		t.Errorf("Esc後の件数 = %d, 総訪問数 = %d, want 3, 3", len(m.visits), m.totalVisits)
	}
}

// TestInteractiveModelStaleLoad は検索条件を変える前の読み込み結果を捨てることのテスト
func TestInteractiveModelStaleLoad(t *testing.T) {
	db := setupTestDB(t)
	defer func() { _ = db.Close() }()
	insertTestData(t, db)

	m := newInteractiveModel(newTestSource(db))
	stale := m.Init()()

	m.searchMode = true
	m.searchInput = "GitHub"
	m = updateAll(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m = updateAll(t, m, stale)
	if len(m.visits) != 2 {
		t.Errorf("件数 = %d, want 2", len(m.visits))
	}
}
