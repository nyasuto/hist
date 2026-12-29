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

さらに、変更をまとめて確定するため、多くの時間は書き込みの途中（`History-journal` が空でない状態）にある。Mac の使用中の Chrome では、90秒のうち約7割がこの状態で、20秒以上続くこともあった。空くのを待つ方法では、よく失敗する。

| 読み方 | 結果 |
|---|---|
| `mode=ro` で直接開く | `database is locked` で失敗 |
| `mode=ro&immutable=1` で直接開く | 開けるが、書き込みと重なると壊れた内容を読む |
| 本体だけをコピーして開く | 書き込みと重なると壊れたコピーになる |
| 本体と `History-journal` をコピーして開く | まれに壊れたコピーになる |
| **本体と `History-journal` を、前後を確かめながらコピーする** | 書き込みの途中でも、壊れたコピーは出なかった |

hist での手順（`chrome.go` の `snapshotChromeHistory()`）:

1. `History` と `History-journal` の、更新時刻とサイズを記録する
2. 両方を一時フォルダへコピーする（ジャーナルが空なら本体だけ）
3. もう一度記録し、1 と同じならそのコピーを使う。違っていたら、少し待ってやり直す
4. コピーを書き込み用に開く。確定していない変更があれば、SQLite がジャーナルを使って元に戻す
5. 使い終わったら一時フォルダを消す

`History-journal` には、変更前の内容が入っている。そのため、両方をある時点の組み合わせのままコピーできれば、確定済みの履歴を正しく読める。まだ確定していない訪問は、次に読んだときに入る。

長い書き込みを繰り返すプログラムを動かして、手順のとおりにコピーを繰り返した結果、採用した3,485回のうち壊れたものはなかった。そのうち3,237回は書き込みの途中で、1,255回は SQLite が変更を元に戻した。

## 保存期間

Mac の実データでは、一番古い訪問が91日前だった。それより前の履歴は Chrome から消えるため、hist は `~/Library/Application Support/hist/history.db` に取り込んで残す（定義は `archive.go` の `archiveSchema`）。
