![mcp-lazy: 眠っているサーバーを、合図ひとつで起こせるよう静かに見守る中継](https://raw.githubusercontent.com/kitepon/mcp-lazy/main/.github/og.png)

*この画像は、静かな見張り台から送られる信号で必要な工房だけを灯し、呼ばれていないサーバーは眠らせたまま待機させる仕組みを表しています。*

# mcp-lazy

[![CI](https://github.com/kitepon/mcp-lazy/actions/workflows/ci.yml/badge.svg)](https://github.com/kitepon/mcp-lazy/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/github/license/kitepon/mcp-lazy)](LICENSE)
![Go 1.27.1](https://img.shields.io/badge/Go-1.27.1-00ADD8)

[English](README.md) · **日本語**

[クイックスタート](#ビルドと実行) · [モードと安全の既定](#モードと安全の既定) · [設計](docs/architecture/README.md) · [セキュリティ](SECURITY.md) · [コントリビュート](CONTRIBUTING.md) · [変更履歴](CHANGELOG.md) · [リリース](https://github.com/kitepon/mcp-lazy/releases) · [ライセンス](LICENSE)

> **本物の MCP サーバーを、必要になるまで起動しない stdio 中継。**
>
> - 約 4 MB の Go 製バイナリが 1 つだけ。実行環境もネットワークの待ち受けも要りません。
> - 記録しておいた `initialize` と一覧を、キャッシュからクライアントへ返します。使われないサーバーは眠ったままです。
> - 本物のサーバーは、最初の `tools/call`(または起こす条件が成立した時)に、専用のプロセスグループで起動し、中継と一緒に片づけます。
> - 登録のバックアップとメタデータは、権限 0600 で書きます。

[kitepon.dev](https://kitepon.dev/#systems)所属の[クオ](https://x.com/QLyun35332)が開発・運営しています。

バージョン 0.4.2。動作を確認したのは Linux amd64 だけで、macOS と Windows はクロスビルドのみです([制限](#制限))。ライセンスは MIT です。

Aiterm と Approval Box は、mcp-lazy と一緒に使う kitepon の別製品です。中継そのものは、これらに依存しません。

## 仕組み

```mermaid
flowchart LR
  C["AI CLI (stdio)"] --> R["mcp-lazy 中継"]
  R -->|"initialize / ツール一覧"| K[("記録したキャッシュ")]
  K -->|"その場で返答"| C
  R -->|"最初の tools/call または起こす条件"| S["本物の MCP サーバー(専用プロセスグループ)"]
  S <-->|"起動後はそのままのパイプ"| C
```

## モードと安全の既定

| モード | コマンド | 内容 | 安全の既定 |
| --- | --- | --- | --- |
| 中継 | `mcp-lazy [フラグ] -- <コマンド> [引数...]` | クライアントと stdio サーバーの間に入り、記録した返答を返し、必要な時にサーバーを起動する | ネットワークの待ち受けなし。サーバーは専用のプロセスグループで動き、中継と一緒に止まる |
| 確認 | `mcp-lazy --check <コマンド> [引数...]` | サーバーを 1 回起動して一覧を記録し、JSON の報告を出す | ツールは呼ばない。確認に失敗しても前のキャッシュは残る |
| エントリー変換 | `mcp-lazy wrap-entry --json` | stdio の登録エントリーを 1 件変換する(標準入力から標準出力へ) | ファイルは書かない。エラーに `--env` の値を出さない |
| 設定 | `mcp-lazy config wrap|reapply|unwrap|status` | クライアントの設定ファイルの登録 1 件を、包む・再適用する・元に戻す・状態を見る | バックアップとメタデータは権限 0600。`--dry-run` は変更するフィールド名だけを報告する |

すべてのモードのフラグは `mcp-lazy -help` で確認できます。

## ビルドと実行

Go 1.27.1 が必要です。手元でビルドして、サーバーを確認します。

```sh
go build -o mcp-lazy .
./mcp-lazy --check /absolute/path/to/node /absolute/path/to/server.mjs
./mcp-lazy /absolute/path/to/node /absolute/path/to/server.mjs
```

MCP の登録では、`command` に中継を、`args` の先頭に元のコマンドを置きます。サーバーの登録名、環境変数、作業ディレクトリなど、ほかの設定は変えません。

配布用の Linux amd64 実行ファイルを再現する手順、全フラグ、環境変数、起こす条件、登録の包み方は、[英語の README](README.md)に詳しく書いてあります。

## 制限

- 動作を確認したのは Linux amd64 だけです。macOS のプロセスグループと設定ロックのコードはありますが、実機での受け入れは済んでいません。そのほかの環境は未検証で、直接の子プロセスだけを止め、設定の書き込みには対応しません。
- キャッシュを保存できない時(書き込めないディレクトリなど)も中継は動き続け、最初の失敗を標準エラーとログに出します。ユーザーのキャッシュ用ディレクトリがない時は、`--cache-dir` か `MCP_LAZY_CACHE_DIR` がなければキャッシュなしで動き(警告を 1 回出します)、`--check` は終了コード 2 で止まります。共有の一時ディレクトリへは切り替えません。`--log-file` を開けない時も終了コード 2 です。
- Aiterm では `idle-stop=0` を使います。バックグラウンドで動くサーバーは、起こす条件と復旧の手順を確認してから、この中継の後ろに置いてください。

## ライセンス

[MIT](LICENSE)。
