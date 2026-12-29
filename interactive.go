package main

import (
	"database/sql"
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// インタラクティブモードのスタイル定義
var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("205"))

	selectedStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("229")).
			Background(lipgloss.Color("57"))

	normalStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("252"))

	helpStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("241"))

	domainStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("39"))

	searchPromptStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("205")).
				Bold(true)
)

// interactiveModel はインタラクティブモードのモデル
type interactiveModel struct {
	db           *sql.DB
	source       *historySource
	visits       []HistoryVisit
	cursor       int
	pageSize     int
	offset       int // 画面の先頭に表示する履歴の位置
	totalVisits  int
	loading      bool // 続きを読み込み中か
	loadID       int  // 最後に始めた読み込みの番号（古い結果を捨てるため）
	filter       SearchFilter
	searchMode   bool
	searchInput  string
	showDetail   bool
	detailVisit  *HistoryVisit
	err          error
	windowHeight int
	windowWidth  int
}

// newInteractiveModel は新しいインタラクティブモデルを作成
func newInteractiveModel(db *sql.DB) interactiveModel {
	return interactiveModel{
		db:       db,
		source:   &historySource{db: db, name: "Safari"},
		pageSize: DefaultPageSize,
		filter:   SearchFilter{},
	}
}

// loadVisits は今の条件で履歴を先頭から読み込む
func (m interactiveModel) loadVisits() tea.Cmd {
	return m.loadVisitsFrom(0)
}

// loadVisitsFrom は指定した位置から履歴を読み込む
func (m interactiveModel) loadVisitsFrom(start int) tea.Cmd {
	db, filter, id := m.db, m.filter, m.loadID
	return func() tea.Msg {
		visits, err := getRecentVisitsWithOffset(db, InteractiveLoadSize, start, filter)
		if err != nil {
			return errMsg{err}
		}
		total, err := getFilteredVisitCount(db, filter)
		if err != nil {
			return errMsg{err}
		}
		return visitsLoadedMsg{visits: visits, total: total, start: start, loadID: id}
	}
}

// reloadLatest は最新の履歴を取り込んでから読み込み直す
func (m interactiveModel) reloadLatest() (tea.Model, tea.Cmd) {
	source := m.source
	model, load := m.reload()
	return model, func() tea.Msg {
		if err := source.refresh(0); err != nil {
			return errMsg{err}
		}
		return load()
	}
}

// reload はカーソルを先頭に戻し、履歴を読み込み直す
func (m interactiveModel) reload() (tea.Model, tea.Cmd) {
	m.cursor = 0
	m.offset = 0
	m.loading = true
	m.loadID++
	return m, m.loadVisits()
}

// moveCursor はカーソルを動かし、表示範囲を合わせる。終わりに近づいたら続きを読み込む
func (m interactiveModel) moveCursor(delta int) (tea.Model, tea.Cmd) {
	m.cursor = max(0, min(m.cursor+delta, len(m.visits)-1))
	m = m.scrollToCursor()

	if !m.loading && len(m.visits) < m.totalVisits && m.cursor+m.pageSize >= len(m.visits) {
		m.loading = true
		return m, m.loadVisitsFrom(len(m.visits))
	}
	return m, nil
}

// scrollToCursor はカーソルが画面に入るように表示範囲を動かす
func (m interactiveModel) scrollToCursor() interactiveModel {
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.pageSize {
		m.offset = m.cursor - m.pageSize + 1
	}
	return m
}

// メッセージ型
type visitsLoadedMsg struct {
	visits []HistoryVisit
	total  int
	start  int // 読み込みを始めた位置（0なら先頭から読み直し）
	loadID int
}

type errMsg struct {
	err error
}

// Init は初期化コマンドを返す
func (m interactiveModel) Init() tea.Cmd {
	return m.loadVisits()
}

// Update はメッセージを処理してモデルを更新
func (m interactiveModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.windowHeight = msg.Height
		m.windowWidth = msg.Width
		// ウィンドウサイズに応じてページサイズを調整
		m.pageSize = max(1, (msg.Height-InteractiveChromeLines)/InteractiveItemLines)
		return m.moveCursor(0)

	case visitsLoadedMsg:
		if msg.loadID != m.loadID {
			return m, nil // 検索条件を変える前の結果
		}
		m.loading = false
		m.totalVisits = msg.total
		m.err = nil
		if msg.start == 0 {
			m.visits = msg.visits
		} else {
			m.visits = append(m.visits, msg.visits...)
		}
		return m, nil

	case errMsg:
		m.err = msg.err
		return m, nil

	case tea.KeyMsg:
		// 検索モード中のキー処理
		if m.searchMode {
			return m.handleSearchInput(msg)
		}

		// 詳細表示モード中
		if m.showDetail {
			switch msg.String() {
			case "esc", "q", "enter":
				m.showDetail = false
				m.detailVisit = nil
			}
			return m, nil
		}

		// 通常モードのキー処理
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit

		case "up", "k":
			return m.moveCursor(-1)

		case "down", "j":
			return m.moveCursor(1)

		case "pgup":
			return m.moveCursor(-m.pageSize)

		case "pgdown":
			return m.moveCursor(m.pageSize)

		case "enter":
			if len(m.visits) > 0 && m.cursor < len(m.visits) {
				m.showDetail = true
				m.detailVisit = &m.visits[m.cursor]
			}

		case "/":
			m.searchMode = true
			m.searchInput = m.filter.Keyword

		case "esc":
			// 検索をクリア
			if m.filter.Keyword != "" {
				m.filter.Keyword = ""
				return m.reload()
			}

		case "r":
			// リロード
			return m.reloadLatest()
		}
	}

	return m, nil
}

// handleSearchInput は検索モードのキー入力を処理
func (m interactiveModel) handleSearchInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// 入力された文字列がキー名（"enter" など）と一致しても誤認しないよう、種類で判定する
	switch msg.Type {
	case tea.KeyEnter:
		m.searchMode = false
		m.filter.Keyword = m.searchInput
		return m.reload()

	case tea.KeyEsc:
		m.searchMode = false
		m.searchInput = m.filter.Keyword
		return m, nil

	case tea.KeyBackspace:
		if runes := []rune(m.searchInput); len(runes) > 0 {
			m.searchInput = string(runes[:len(runes)-1])
		}

	case tea.KeyCtrlC:
		return m, tea.Quit

	case tea.KeyRunes, tea.KeySpace:
		// 日本語入力や貼り付けでは、複数の文字がまとめて届く
		for _, r := range msg.Runes {
			if !unicode.IsControl(r) {
				m.searchInput += string(r)
			}
		}
	}

	return m, nil
}

// View はUIを描画
func (m interactiveModel) View() string {
	var b strings.Builder

	// タイトル
	b.WriteString(titleStyle.Render(m.source.name + " 履歴ブラウザ"))
	b.WriteString("\n")
	b.WriteString(strings.Repeat("─", min(SeparatorWidth, m.windowWidth)))
	b.WriteString("\n\n")

	// エラー表示
	if m.err != nil {
		fmt.Fprintf(&b, "エラー: %v\n", m.err)
		return b.String()
	}

	// 詳細表示モード
	if m.showDetail && m.detailVisit != nil {
		return m.renderDetail()
	}

	// 検索モード表示
	if m.searchMode {
		b.WriteString(searchPromptStyle.Render("検索: "))
		b.WriteString(m.searchInput)
		b.WriteString("_\n\n")
	} else if m.filter.Keyword != "" {
		fmt.Fprintf(&b, "検索中: %q (Escでクリア)\n\n", m.filter.Keyword)
	}

	// 履歴一覧
	if len(m.visits) == 0 {
		b.WriteString("履歴がありません\n")
	} else {
		end := min(m.offset+m.pageSize, len(m.visits))
		for i := m.offset; i < end; i++ {
			v := m.visits[i]
			cursor := "  "
			if m.cursor == i {
				cursor = "> "
			}

			title := v.Title
			if title == "" {
				title = "(タイトルなし)"
			}
			// タイトルを切り詰め
			maxTitleLen := max(MinTitleLength, min(MaxTitleLength, m.windowWidth-20))
			title = truncateText(title, maxTitleLen)

			line := fmt.Sprintf("%s%s  %s",
				cursor,
				v.VisitTime.Format(TimeFormatShort),
				title,
			)

			if m.cursor == i {
				b.WriteString(selectedStyle.Render(line))
			} else {
				b.WriteString(normalStyle.Render(line))
			}
			b.WriteString("\n")

			// ドメイン表示
			if v.Domain != "" {
				domainLine := fmt.Sprintf("             %s", v.Domain)
				b.WriteString(domainStyle.Render(domainLine))
				b.WriteString("\n")
			}
		}
	}

	// フッター
	b.WriteString("\n")
	b.WriteString(strings.Repeat("─", min(SeparatorWidth, m.windowWidth)))
	b.WriteString("\n")
	fmt.Fprintf(&b, "総訪問数: %d\n", m.totalVisits)
	b.WriteString(helpStyle.Render("↑/↓:移動  PgUp/PgDn:ページ移動  Enter:詳細  /:検索  r:更新  q:終了"))
	b.WriteString("\n")

	return b.String()
}

// renderDetail は詳細画面を描画
func (m interactiveModel) renderDetail() string {
	var b strings.Builder
	v := m.detailVisit

	b.WriteString(titleStyle.Render("履歴詳細"))
	b.WriteString("\n")
	b.WriteString(strings.Repeat("─", min(SeparatorWidth, m.windowWidth)))
	b.WriteString("\n\n")

	title := v.Title
	if title == "" {
		title = "(タイトルなし)"
	}

	fmt.Fprintf(&b, "タイトル: %s\n\n", title)
	fmt.Fprintf(&b, "URL: %s\n\n", v.URL)
	fmt.Fprintf(&b, "ドメイン: %s\n\n", v.Domain)
	fmt.Fprintf(&b, "訪問日時: %s\n\n", v.VisitTime.Format(TimeFormatFull))

	b.WriteString("\n")
	b.WriteString(strings.Repeat("─", min(SeparatorWidth, m.windowWidth)))
	b.WriteString("\n")
	b.WriteString(helpStyle.Render("Enter/Esc/q:戻る"))
	b.WriteString("\n")

	return b.String()
}

// runInteractiveMode はインタラクティブモードを実行
func runInteractiveMode(source *historySource, filter SearchFilter) error {
	m := newInteractiveModel(source.db)
	m.source = source
	m.filter = filter
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}
