# hist

macOS の Safari の履歴（`~/Library/Safari/History.db`）を読み取り専用で分析する Go 製の CLI。使い方は `README.md`、DB の構造は `docs/` にある。

## 開発コマンド

- `make build`: バイナリ `hist` を作る（CGO を使うため C コンパイラが必要）
- `make test` / `make lint` / `make quality`: テスト / golangci-lint / 両方と整形
- CI は `go test -race`、`gofmt -l`、golangci-lint を実行する

## 決まりごと

- 本物の履歴 DB は macOS のフルディスクアクセスで守られている。テストでは一時的な SQLite の DB を作って使う。
- 履歴は個人情報なので、実際の URL やタイトルをテスト、イシュー、PR に載せない。
- 時刻は端末のタイムゾーンで集計・表示する。
- フラグを追加・変更したら `README.md` のオプション一覧も直す。

## リリース

`v0.1.0` のようなタグを push すると `.github/workflows/release.yml` が GitHub Release を公開し、`nyasuto/homebrew-tap` の Cask を更新する。`.goreleaser.yaml` や `go.mod` を変える PR では、公開せずに macOS 上でビルドとインストールを試す。
