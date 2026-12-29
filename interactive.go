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
	totalVisits  int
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

// loadVisits は履歴を読み込む
func (m *interactiveModel) loadVisits() tea.Cmd {
	return func() tea.Msg {
		visits, err := getRecentVisits(m.db, m.pageSize, m.filter)
		if err != nil {
			return errMsg{err}
		}
		total, err := getTotalVisits(m.db)
		if err != nil {
			return errMsg{err}
		}
		return visitsLoadedMsg{visits: visits, total: total}
	}
}

// reloadVisits は最新の履歴を取り込んでから読み込む
func (m *interactiveModel) reloadVisits() tea.Cmd {
	source, load := m.source, m.loadVisits()
	return func() tea.Msg {
		if err := source.refresh(0); err != nil {
			return errMsg{err}
		}
		return load()
	}
}

// メッセージ型
type visitsLoadedMsg struct {
	visits []HistoryVisit
	total  int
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
		m.pageSize = max(MinPageSize, msg.Height-10)
		return m, m.loadVisits()

	case visitsLoadedMsg:
		m.visits = msg.visits
		m.totalVisits = msg.total
		m.err = nil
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
			if m.cursor > 0 {
				m.cursor--
			}

		case "down", "j":
			if m.cursor < len(m.visits)-1 {
				m.cursor++
			}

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
				m.cursor = 0
				return m, m.loadVisits()
			}

		case "r":
			// リロード
			return m, m.reloadVisits()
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
		m.cursor = 0
		return m, m.loadVisits()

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
		for i, v := range m.visits {
			cursor := "  "
			if m.cursor == i {
				cursor = "> "
			}

			title := v.Title
			if title == "" {
				title = "(タイトルなし)"
			}
			// タイトルを切り詰め
			maxTitleLen := min(MaxTitleLength, m.windowWidth-20)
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
	b.WriteString(helpStyle.Render("↑/↓:移動  Enter:詳細  /:検索  r:更新  q:終了"))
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
func runInteractiveMode(source *historySource) error {
	m := newInteractiveModel(source.db)
	m.source = source
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}
