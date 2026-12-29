# hist

macOS Safari の履歴を分析する CLI ツール

## インストール

```bash
git clone https://github.com/nyasuto/hist.git
cd hist
make build
```

## 使い方

### 基本的な使い方

```bash
# 最近の訪問履歴を表示（デフォルト）
./hist

# ドメイン別訪問統計
./hist -domain-stats

# 時間帯別訪問統計
./hist -hourly

# 日別訪問統計
./hist -daily

# よく見るページのランキング
./hist -top-pages -limit 10

# 全ての分析結果を表示
./hist -all

# JSON形式で出力
./hist -all -json
```

`-top-pages` は、`utm_*` や `fbclid` など計測用のパラメータだけが違うURLを、同じページとして数えます。

### ふりかえりレポート

期間中の閲覧をMarkdownにまとめ、前の期間と比べます。

```bash
# 今日までの7日間
./hist -report week

# 今日までの30日間をファイルに保存
./hist -report month -output report.md

# 最終日を指定（12月21日〜27日）
./hist -report week -to 2026-12-27
```

総訪問数、日別の推移、よく見たドメインとページ、前の期間から増えたドメイン、初めて訪れたドメインを載せます。今日を含むときは、前の期間も同じ時刻までの訪問数で比べます。「初めて訪れた」は、残っている履歴の範囲で判断します。

イグノアリストのドメインは載りません。人に見せる前に、ページのタイトルとURLに見せたくないものがないか確認してください。

### インタラクティブモード

TUIベースの履歴ブラウザを起動します。

```bash
./hist -interactive
# または
./hist -i
```

**操作方法:**
- `↑`/`↓` または `j`/`k`: 履歴をナビゲート
- `Enter`: 選択した履歴の詳細を表示
- `/`: 検索モード（URL・タイトルで検索）
- `Esc`: 検索をクリア / 詳細表示を閉じる
- `r`: 履歴をリロード
- `q` または `Ctrl+C`: 終了

### Webサーバーモード

ブラウザで見られるダッシュボードを起動します。

```bash
./hist -serve
# ポート番号を変える
./hist -serve -port 9000
```

既定では、起動した端末からだけ開けます。`-host 0.0.0.0` を付けるとほかの端末からも開けますが、認証がないため、同じネットワークの誰でも閲覧履歴を見られる状態になります。

### 検索・フィルタ

```bash
# キーワードで検索（URL・タイトル）
./hist -search "github"

# 特定のドメインでフィルタ
./hist -domain youtube

# 今日、昨日、この7日間
./hist -today
./hist -yesterday
./hist -since 7d -domain-stats

# 日付範囲でフィルタ
./hist -from 2024-01-01 -to 2024-01-31

# 組み合わせ
./hist -domain google -from 2024-12-01 -search "maps"
```

`-since` には時間（`12h`）、日（`7d`）、週（`2w`）を指定でき、現在の時刻からさかのぼります。`-today`、`-yesterday`、`-since` は、互いに、または `-from` / `-to` と同時には使えません。

### エクスポート

```bash
# CSV形式で出力
./hist -csv

# TSV形式で出力
./hist -tsv

# ファイルに保存
./hist -csv -output history.csv
./hist -all -csv -output full_report.csv
```

## オプション一覧

### 表示オプション

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-history` | true | 履歴一覧を表示 |
| `-domain-stats` | false | ドメイン別統計を表示 |
| `-hourly` | false | 時間帯別統計を表示 |
| `-daily` | false | 日別統計を表示 |
| `-top-pages` | false | よく見るページのランキングを表示 |
| `-all` | false | 全ての分析結果を表示 |
| `-report` | - | ふりかえりレポートをMarkdownで出力（`week` / `month`） |
| `-interactive`, `-i` | false | インタラクティブモードで起動 |
| `-serve` | false | Webサーバーモードで起動 |
| `-host` | 127.0.0.1 | Webサーバーの待ち受けアドレス |
| `-port` | 8080 | Webサーバーのポート番号 |

### 出力形式

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-json` | false | JSON形式で出力 |
| `-csv` | false | CSV形式で出力 |
| `-tsv` | false | TSV形式で出力 |
| `-output` | - | 出力ファイルパス |

### 検索・フィルタ

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-search` | - | キーワード検索（URL・タイトル） |
| `-domain` | - | ドメインでフィルタ |
| `-from` | - | 開始日（YYYY-MM-DD） |
| `-to` | - | 終了日（YYYY-MM-DD） |
| `-today` | false | 今日の履歴に絞る |
| `-yesterday` | false | 昨日の履歴に絞る |
| `-since` | - | 現在からさかのぼる期間（`12h`、`7d`、`2w`） |

### その他

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-limit` | 20 | 履歴とよく見るページの表示件数 |
| `-domains` | 10 | ドメイン統計表示件数 |
| `-days` | 7 | 日別統計の対象日数（期間を指定したときは、省略するとその期間全体） |

## 出力例

```
📊 Safari 履歴分析結果
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
総訪問数: 19060

🌐 ドメイン別訪問数 (Top 10)
─────────────────────────────────────────
  youtube              ██████████████████ 3425
  google               █████████████████ 3401
  x                    ███ 677
  github               █ 190
```

## 必要条件

- macOS
- Go 1.20+
- Safari（履歴データ）

## ライセンス

MIT
