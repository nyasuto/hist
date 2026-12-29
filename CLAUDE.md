# hist

macOS の Chrome（既定）と Safari の履歴を分析する Go 製の CLI。Safari は `~/Library/Safari/History.db` を直接読む。Chrome はコピーを取り、hist の保存先（`~/Library/Application Support/hist/history.db`）に取り込んで読む。ブラウザ側の DB には書き込まない。使い方は `README.md`、DB の構造は `docs/` にある。

## 開発コマンド

- `make build`: バイナリ `hist` を作る（CGO を使うため C コンパイラが必要）
- `make test` / `make lint` / `make quality`: テスト / golangci-lint / 両方と整形
- `make css`: Web 画面の CSS（`web/static/style.css`）を `web/assets/` から作り直す（Node.js が必要）。テンプレートや JavaScript で使うクラスを変えたら実行し、生成されたファイルもコミットする
- CI は `go test -race`、`gofmt -l`、golangci-lint を実行する

## 決まりごと

- 本物の履歴 DB は macOS のフルディスクアクセスで守られている。テストでは一時的な SQLite の DB を作って使う。
- 履歴は個人情報なので、実際の URL やタイトルをテスト、イシュー、PR に載せない。
- 時刻は端末のタイムゾーンで集計・表示する。
- Web 画面は外部のファイルやインラインの script・style を使わない（CSP で止まる）。
- フラグを追加・変更したら `README.md` のオプション一覧も直す。

## リリース

`v0.1.0` のようなタグを push すると `.github/workflows/release.yml` が GitHub Release を公開し、`nyasuto/homebrew-tap` の Cask を更新する。`.goreleaser.yaml` や `go.mod` を変える PR では、公開せずに macOS 上でビルドとインストールを試す。
