# hist

macOS の Chrome と Safari の履歴を分析する CLI ツール。何も指定しなければ Chrome の履歴を表示します。

## インストール

```bash
git clone https://github.com/nyasuto/hist.git
cd hist
make build
```

### フルディスクアクセスの許可

Safari の履歴（`-browser safari`）は macOS に保護されているため、見るには `hist` を動かすターミナルに許可が必要です。許可がないと、履歴を開けずにエラーになります。

1. 「システム設定」→「プライバシーとセキュリティ」→「フルディスクアクセス」を開く
2. 使っているターミナル（ターミナル、iTerm2 など）をオンにする。一覧になければ「+」から追加する
3. ターミナルを終了して開き直す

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
- `PgUp`/`PgDn`: 1画面ずつ移動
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

- **ダッシュボード**: 今日・7日間・30日間・全期間を切り替えられます。7日間は、今日を含む7日分です。ページのタイトルを押すと、元のページが新しいタブで開きます
- **履歴一覧**: 検索や絞り込みができ、絞り込んだ履歴を CSV か TSV で保存できます
- **統計**: 時間帯別・日別・ドメイン別の訪問数を見られます

ダークモードは Mac の設定に合わせて切り替わり、右上のボタンでも変えられます。`?` を押すと、キーボードショートカットの一覧が出ます。画面の表示に外部のファイルは使わないため、オフラインでも見られます。

既定では、起動した端末からだけ開けます。`-host 0.0.0.0` を付けるとほかの端末からも開けますが、認証がないため、同じネットワークの誰でも閲覧履歴を見られる状態になります。

### イグノアリスト

集計や一覧から外したいドメインを登録します。

```bash
# 追加
./hist -ignore-add youtube

# 削除
./hist -ignore-remove youtube

# 一覧を表示
./hist -ignore-list

# 今回だけイグノアリストを使わない
./hist -domain-stats -no-ignore
```

`youtube` と登録すると、`youtube.com` や `music.youtube.com` も外れます。リストは `~/.config/hist/ignore.txt`（`XDG_CONFIG_HOME` を設定している場合は `$XDG_CONFIG_HOME/hist/ignore.txt`）に1行1ドメインで保存され、直接編集もできます。`#` で始まる行はコメントです。

`-no-ignore` は、インタラクティブモードと Webサーバーモードでも使えます。Webサーバーモードは、起動したときのリストを使い続けます。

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

### 見るブラウザを選ぶ

何も付けなければ Chrome、`-browser safari` を付けると Safari の履歴を表示します。ほかのオプションと組み合わせられます。

```bash
# Safari の履歴
./hist -browser safari
./hist -browser safari -serve

# Chrome の2つ目以降のプロファイル
./hist -profile "Profile 1"
```

### Chrome の履歴の保存

Chrome は起動したままで構いません。

Chrome の履歴は約90日で消えるため、見るたびに新しい分を hist の保存先へ取り込みます。取り込んだ履歴は、Chrome で消えても残ります。`-serve` を開いたままのときは、ページを開くと最大1分おきに取り込みます。

90日以上あけると、その間に消えた分は残りません。取り込みだけを行うには `-import` を使います。

```bash
./hist -import
```

**保存先:** `~/Library/Application Support/hist/history.db`（本人だけが読める権限で作成）

件数は、Chrome の履歴画面と同じくリダイレクトの途中などを除いて数えます。同期しているほかの端末の履歴も含みます。

#### 保存した履歴を消す

Chrome で履歴を消しても、hist に保存した分は消えません。消すには、範囲を指定して `-delete` を実行します。件数の確認が出て、`y` と答えると消えます。Chrome 側の履歴は変わりません。

```bash
./hist -delete -domain example
./hist -delete -search "keyword"
./hist -delete -from 2026-12-01 -to 2026-12-31
```

消す対象は、同じ条件で表示される履歴と、表示されないリダイレクトの途中などです。消した訪問は、Chrome に残っていても再び取り込まれません。すべて消すには、保存先のファイルを削除します。その場合、Chrome に残っている分は次回また取り込まれます。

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
| `-history` | false | 履歴一覧を表示（ほかの表示オプションがなければ、指定しなくても表示） |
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

### ブラウザと保存した履歴

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-browser` | chrome | 見るブラウザ（`chrome` または `safari`） |
| `-profile` | Default | Chrome のプロファイルのフォルダ名 |
| `-import` | false | Chrome の履歴を保存先に取り込むだけで終了 |
| `-delete` | false | 条件に合う履歴を hist の保存先から削除 |
| `-yes` | false | `-delete` の確認を省略 |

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

### イグノアリスト

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-ignore-add` | - | ドメインをイグノアリストに追加 |
| `-ignore-remove` | - | ドメインをイグノアリストから削除 |
| `-ignore-list` | false | イグノアリストを表示 |
| `-no-ignore` | false | イグノアリストを使わずに実行 |

### その他

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-limit` | 20 | 履歴とよく見るページの表示件数 |
| `-domains` | 10 | ドメイン統計表示件数 |
| `-days` | 7 | 日別統計の対象日数（期間を指定したときは、省略するとその期間全体） |
| `-version` | false | バージョンを表示 |

## 出力例

```
📊 Chrome 履歴分析結果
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
- Chrome または Safari（履歴データ）
- ビルドに Go 1.25.2 以上と C コンパイラ（Xcode Command Line Tools）

## ライセンス

[MIT](LICENSE)
