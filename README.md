# hist

macOS の Safari と Chrome の履歴を分析する CLI ツール

## インストール

```bash
git clone https://github.com/nyasuto/hist.git
cd hist
make build
```

### フルディスクアクセスの許可

Safari の履歴は macOS に保護されているため、`hist` を動かすターミナルに許可が必要です。許可がないと、履歴を開けずにエラーになります。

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

# 全ての分析結果を表示
./hist -all

# JSON形式で出力
./hist -all -json
```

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

Webサーバーモードには起動時のリストが常に使われ、`-no-ignore` は効きません。インタラクティブモードと「総訪問数」にはリストが使われません。

### 検索・フィルタ

```bash
# キーワードで検索（URL・タイトル）
./hist -search "github"

# 特定のドメインでフィルタ
./hist -domain youtube

# 日付範囲でフィルタ
./hist -from 2024-01-01 -to 2024-01-31

# 組み合わせ
./hist -domain google -from 2024-12-01 -search "maps"
```

### Chrome の履歴を見る

`-browser chrome` を付けると、Chrome の履歴を同じように見られます。ほかのオプションと組み合わせられ、Chrome は起動したままで構いません。

```bash
./hist -browser chrome
./hist -browser chrome -all
./hist -browser chrome -i
./hist -browser chrome -serve

# 2つ目以降のプロファイル
./hist -browser chrome -profile "Profile 1"
```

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
| `-all` | false | 全ての分析結果を表示 |
| `-interactive`, `-i` | false | インタラクティブモードで起動 |
| `-serve` | false | Webサーバーモードで起動 |
| `-host` | 127.0.0.1 | Webサーバーの待ち受けアドレス |
| `-port` | 8080 | Webサーバーのポート番号 |

### Chrome と保存した履歴

| フラグ | デフォルト | 説明 |
|--------|-----------|------|
| `-browser` | safari | 見るブラウザ（`safari` または `chrome`） |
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
| `-limit` | 20 | 履歴表示件数 |
| `-domains` | 10 | ドメイン統計表示件数 |
| `-days` | 7 | 日別統計の対象日数 |
| `-version` | false | バージョンを表示 |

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
- Safari または Chrome（履歴データ）
- ビルドに Go 1.25.2 以上と C コンパイラ（Xcode Command Line Tools）

## ライセンス

[MIT](LICENSE)
