# Chrome History Database Schema

Chrome の履歴は SQLite データベースとして保存されている。

**ファイルパス:** `~/Library/Application Support/Google/Chrome/<プロファイル>/History`（最初のプロファイルは `Default`）

調査計画は [#87](https://github.com/nyasuto/hist/issues/87)。Mac の Chrome 159 と Linux の Chromium 159（どちらも `meta.version` = 70）で確認した。バージョンが上がると列が増えることがある。

## 主要テーブル

hist で使う列だけを挙げる。

### urls

URL ごとの集約情報を保持するテーブル。Safari の `history_items` にあたる。

| カラム名 | 型 | 説明 |
|---------|-----|------|
| id | INTEGER | 主キー（AUTO INCREMENT） |
| url | LONGVARCHAR | URL |
| title | LONGVARCHAR | ページタイトル（URL ごとに最新のものだけ） |
| visit_count | INTEGER | 訪問回数（再読み込みは含まない） |
| last_visit_time | INTEGER | 最後の訪問時刻 |
| hidden | INTEGER | 候補などに出さない URL か |

ドメイン名の列（Safari の `domain_expansion`）はない。

### visits

個別の訪問記録を保持するテーブル。Safari の `history_visits` にあたる。

| カラム名 | 型 | 説明 |
|---------|-----|------|
| id | INTEGER | 主キー（AUTO INCREMENT） |
| url | INTEGER | urls.id への参照（URL の文字列ではない） |
| visit_time | INTEGER | 訪問時刻 |
| from_visit | INTEGER | 遷移元の visits.id |
| transition | INTEGER | 遷移の種類とフラグ |
| visit_duration | INTEGER | 滞在時間（マイクロ秒）。ページを離れたあとに書き込まれる |
| originator_cache_guid | TEXT | 同期された訪問の、元の端末の ID。この端末での訪問では空 |

### visit_source

訪問の出どころを保持するテーブル。通常の訪問には行がなく、同期された訪問は `source = 0` になる。

## 時刻形式

- 基準日: 1601年1月1日 00:00:00 UTC
- 単位: マイクロ秒（整数）

### 変換例（Go）

```go
const chromeEpochOffsetMicros = 11644473600 * 1_000_000

func convertChromeTimestamp(v int64) time.Time {
    return time.UnixMicro(v - chromeEpochOffsetMicros).Local()
}
```

Safari と同じ「基準日 + `time.Duration`」の書き方は使えない。`time.Duration` の上限（約292年）を超え、誤った時刻になる。

## 訪問の数え方

`visits` には、リダイレクトの途中やページ内の枠（iframe）の移動も入る。Chrome の履歴画面は、次の条件を満たす訪問だけを出している（[visit_database.cc](https://chromium.googlesource.com/chromium/src/+/main/components/history/core/browser/visit_database.cc) の `TransitionIsVisible()`）。

```sql
(transition & 0x20000000) != 0            -- リダイレクトの最後
AND (transition & 0xFF) NOT IN (3, 4, 10) -- iframe の移動と、キーワード検索で自動生成された訪問を除く
```

再読み込み（`transition & 0xFF` = 8）は、履歴画面と同じく1回の訪問として数える。値の一覧は [page_transition_types.h](https://chromium.googlesource.com/chromium/src/+/refs/heads/main/ui/base/page_transition_types.h) にある。

## 起動中の読み取り

Chrome は起動中、履歴 DB を排他ロックしている。

| 読み方 | 結果 |
|---|---|
| `mode=ro` で直接開く | `database is locked` で失敗 |
| `mode=ro&immutable=1` で直接開く | 開けるが、書き込みと重なると壊れた内容を読む |
| 本体だけをコピーして開く | 書き込みと重なると壊れたコピーになる |
| 本体と `History-journal` をコピーして開く | まれに壊れたコピーになる |
| **前後を確かめながらコピーする** | 壊れたコピーは出なかった |

確かめながらコピーする手順:

1. `History` の更新時刻とサイズ、`History-journal` のサイズを記録する
2. `History` を一時ファイルへコピーする
3. もう一度記録し、1 と同じで、かつ `History-journal` が空（または無い）ならそのコピーを使う
4. 違っていたら、少し待ってやり直す
5. 使い終わったら一時ファイルを消す

Chrome の代わりに 0.3 秒おきに書き込み続けるプログラムを動かして試した結果（回数は「壊れた数 / コピーした数」）:

| 読み方 | 壊れた数 |
|---|---|
| `immutable=1` | 40 / 341 |
| 本体だけをコピー | 33 / 341 |
| 本体とジャーナルをコピー | 1 / 341 |
| 前後を確かめながらコピー | 0 / 325（ほかに16回は手順4に回った） |

Mac の実際の Chrome では、起動中に本体だけを10回コピーして、壊れたものはなかった。57MB のファイルで、1回あたり最大 0.03 秒だった。

## 保存期間

Mac の実データでは、一番古い訪問が91日前だった。それより前の履歴は Chrome から消えるため、hist は `~/Library/Application Support/hist/history.db` に取り込んで残す（定義は `archive.go` の `archiveSchema`）。
