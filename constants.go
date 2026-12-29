package main

// データベース関連の定数
const (
	// SafariHistoryPath はSafari履歴DBの相対パス（ホームディレクトリからの）
	SafariHistoryPath = "Library/Safari/History.db"
	// SQLiteDriver はSQLiteのドライバ名
	SQLiteDriver = "sqlite3"
	// SQLiteReadOnlyQuery は読み取り専用で開くためのURIのクエリ
	SQLiteReadOnlyQuery = "mode=ro"
)

// CLI デフォルト値
const (
	// DefaultHistoryLimit は履歴表示のデフォルト件数
	DefaultHistoryLimit = 20
	// DefaultDomainLimit はドメイン統計のデフォルト表示件数
	DefaultDomainLimit = 10
	// DefaultPathLimit は各ドメイン内で表示するパス数
	DefaultPathLimit = 5
	// DefaultDailyDays は日別統計のデフォルト日数
	DefaultDailyDays = 7
	// DefaultWebHost はWebサーバーのデフォルトの待ち受けアドレス（この端末からのみ接続可）
	DefaultWebHost = "127.0.0.1"
	// DefaultWebPort はWebサーバーのデフォルトポート
	DefaultWebPort = 8080
)

// Web UI 関連の定数
const (
	// WebPageSize はWeb UIでの1ページあたりの表示件数
	WebPageSize = 50
	// WebDashboardRecentVisits はダッシュボードの最近の訪問表示件数
	WebDashboardRecentVisits = 5
	// WebDefaultDays は統計ページのデフォルト日数
	WebDefaultDays = 30
	// WebDomainContents はドメイン詳細に表示するページの最大件数
	WebDomainContents = 100
)

// インタラクティブモード関連の定数
const (
	// DefaultPageSize は画面の高さが分かるまでの表示件数
	DefaultPageSize = 15
	// InteractiveLoadSize は1回に読み込む件数
	InteractiveLoadSize = 200
	// InteractiveChromeLines は見出しやフッターなど、一覧以外が使う行数
	InteractiveChromeLines = 10
	// InteractiveItemLines は履歴1件が使う行数（タイトルとドメイン）
	InteractiveItemLines = 2
	// MinTitleLength はタイトルの最小表示幅
	MinTitleLength = 10
	// MaxTitleLength はタイトルの最大表示幅（全角は2）
	MaxTitleLength = 60
	// SeparatorWidth はセパレータの幅
	SeparatorWidth = 50
	// TitleTruncateLength はテキスト出力でのタイトルの最大表示幅（全角は2）
	TitleTruncateLength = 50
)

// UI表示関連の定数
const (
	// BarChartWidth はバーチャートの幅
	BarChartWidth = 20
)

// 時刻フォーマット
const (
	// TimeFormatFull は完全な日時フォーマット（秒まで）
	TimeFormatFull = "2006-01-02 15:04:05"
	// TimeFormatDate は日付のみのフォーマット
	TimeFormatDate = "2006-01-02"
	// TimeFormatDateTime は日時フォーマット（分まで）
	TimeFormatDateTime = "2006-01-02 15:04"
	// TimeFormatShort は短い日時フォーマット
	TimeFormatShort = "01/02 15:04"
)
