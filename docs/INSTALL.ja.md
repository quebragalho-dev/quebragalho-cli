# QGのインストール

すでに日常で使っている方法を選んでください。どれか一つが「公式」というわけではありません。

| 方法 | コマンド | 自動アップデート |
| --- | --- | --- |
| インストールスクリプト (Linux, macOS) | `curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh \| bash` | `qg upgrade` |
| インストールスクリプト (Windows) | `irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 \| iex` | `qg upgrade` |
| npm | `npm install -g @quebragalho/cli` | `qg upgrade`(npmを実行) |
| リリースアーカイブ | [Releases](https://github.com/quebragalho-dev/quebragalho-cli/releases)からダウンロード | `qg upgrade` |
| mise | `mise use -g ubi:quebragalho-dev/quebragalho-cli` | `mise upgrade` |
| `go install` | `go install github.com/quebragalho-dev/quebragalho-cli/cmd/qg@latest` | 再実行 |
| ソース | `make build` | 再コンパイル |

`qg upgrade`はバイナリの所有者に従います:npmインストールの場合はnpmに委譲し、
それ以外はバイナリをその場で置き換えます — mise管理のインストールも含みます
(例外:`mise upgrade`を使ってください)。バイナリがHomebrewのkeg内にある場合
(防御的な検出であり、公開されているformulaはありません)、`qg upgrade`は
brewの記録と競合しないよう置き換えを拒否します — エラーメッセージは
`brew upgrade qg`を実行するよう指示します。

リリースアーカイブは上記ほとんどの方法の基盤です:インストールスクリプトは
GitHub Releaseに公開されたプラットフォーム用アーカイブをダウンロードし、
インストール前にチェックサムを検証します。

## クイックインストール (curl | sh) — Linux と macOS

```bash
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | bash
```

スクリプトの動作:

1. プラットフォーム(`macos`/`linux`)とアーキテクチャ(`x64`/`arm64`)を検出;
2. GitHubのリリースから`qg-v<バージョン>-<プラットフォーム>-<アーキ>.tar.gz`と
   対応する`.sha256`をダウンロード;
3. 展開前にチェックサム(SHA-256)を検証;
4. バイナリを**`/usr/local/bin/qg`**(モード755)にインストール — または
   指定したディレクトリに — オプションのサンドボックスヘルパーと一緒に;
5. 実エイリアス**`/usr/local/bin/quebragalho`**を作成(`qg`への相対シンボリックリンク);
6. `qg --version`を実行してインストールされたバイナリがこのプラットフォームで
   動作することを確認。

あとは次だけ:

```bash
qg --version
quebragalho --version   # エイリアス — 同じバイナリ
```

### 権限と別のディレクトリ

`/usr/local/bin`は通常、管理者の書き込み権限が必要です。権限でスクリプトが
失敗した場合、いずれかの方法を選んでください:

```bash
# 方法1: sudoを使用
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | sudo bash

# 方法2: ユーザーディレクトリ(sudo不要)
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | QG_INSTALL_DIR="$HOME/.local/bin" bash
```

便利なフラグ:`--version <バージョン>`はリリースを固定(デフォルト:`latest`)、
`--repo <owner/repo>`はリポジトリを変更、`--install-dir <パス>`は
`QG_INSTALL_DIR`と同じ。同じオプションが環境変数としても存在します:
`QG_VERSION`(デフォルト:`latest`)、`QG_REPO`(デフォルト:
`quebragalho-dev/quebragalho-cli`)、`QG_INSTALL_DIR`(デフォルト:
`/usr/local/bin`)。

`--install-dir`/`QG_INSTALL_DIR`がない場合、デフォルトの`/usr/local/bin`は
管理者権限が必要です。書き込み権限がない場合、スクリプトは自動的に
書き込み可能なユーザーディレクトリにフォールバックし、`PATH`にすでに
含まれているものを優先します。順序:`$HOME/.local/bin`、`/opt/homebrew/bin`、
`$HOME/.bin`。スクリプトは選択したディレクトリと、それが`PATH`にない場合を
通知します。

## PATH

`qg`がどのディレクトリからでも応答するには、インストール先ディレクトリが
`PATH`に含まれている必要があります。`/usr/local/bin`は通常含まれていますが、
含まれていない場合:

```bash
export PATH="/usr/local/bin:$PATH"
```

永続化するには、この行を`~/.bashrc`、`~/.zshrc`または同等のファイルに
追加してください。`~/.local/bin`へのインストールでもこのエクスポートが必要です。

インストール先ディレクトリが`PATH`にない場合、スクリプト自体が警告します。

## Linux / Ubuntu 24.04+: サンドボックス環境

`qg`のコマンド(bash、MCPサーバー、フック)は、bubblewrap(`bwrap`)が
動作する場合はその内部で実行されます。Ubuntu 24.04以降では、AppArmorが
デフォルトで非特権ユーザーネームスペースをブロックします
(`kernel.apparmor_restrict_unprivileged_userns=1`):`bwrap`はインストール
されていますが、`bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted`
で失敗します。修正しない場合、`qg`はセッションごとに一度警告し
(「サンドボックス環境が利用できません…」)、コマンドはネイティブの
分離なしで実行されます。`qg doctor`で診断が表示されます。

推奨される方法は`bwrap`専用のAppArmorプロファイルです(システムの他の部分の
保護に触れずに、bwrapだけを許可します):

```bash
sudo tee /etc/apparmor.d/bwrap > /dev/null <<'EOF'
abi <abi/4.0>,
include <tunables/global>
profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,
  include if exists <local/bwrap>
}
EOF
sudo apparmor_parser -r /etc/apparmor.d/bwrap
```

`qg doctor`で確認してください:`sandbox.backend`チェックが`pass`に戻り、
`qg sandbox policy`が`backend: linux-bwrap`になるはずです。

代替手段は、システム全体で非特権ユーザーネームスペースを許可することです:

```bash
sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
```

これでも解決しますが、**システム全体の保護を低下させます** — `bwrap`だけでなく。
上記のAppArmorプロファイルを優先してください。再起動後も永続化するには、
`kernel.apparmor_restrict_unprivileged_userns=0`を`/etc/sysctl.d/`に
書き込んでください。

## アンインストール

インストールディレクトリからバイナリとエイリアスを削除:

```bash
sudo rm -f /usr/local/bin/qg /usr/local/bin/quebragalho
# ユーザーディレクトリへのインストールの場合:
rm -f "$HOME/.local/bin/qg" "$HOME/.local/bin/quebragalho"
```

インストール時にサンドボックスヘルパー(Linux)がコピーされた場合、
それらも削除してください:

```bash
sudo rm -f /usr/local/bin/qg-linux-sandbox /usr/local/bin/qg-seccomp
```

残るのはローカルファイルだけです(`qg`を実行したことがある場合):

```bash
rm -rf ~/.config/qg         # 設定、テーマ、プラグイン(保存済みキーも消えます)
rm -rf ~/.local/share/qg    # セッション、スキル、cron、タスク(XDG_DATA_HOME)
rm -rf ~/.local/state/qg    # ローカルworktree(XDG_STATE_HOME)
rm -rf ~/Library/Caches/qg  # キャッシュ(Linux: ~/.cache/qg)
```

petを使った人は、残ったものを手動で削除できます:qgの設定フォルダ内の
`pets/`と同じ設定フォルダ内の`images/frame-cache`。

npm、mise、`go install`でのインストールは、それぞれのマネージャーで
削除してください(`npm uninstall -g @quebragalho/cli`、`mise uninstall …`)。

## npm

```bash
npm install -g @quebragalho/cli
qg
```

パッケージは**両方のコマンド名**をインストールします:`qg`とエイリアス
`quebragalho`。LinuxとmacOSのx64およびarm64(およびWindowsのx64とarm64)を
サポートします。インストールスクリプトやnpmレジストリ外でのダウンロードは
ありません。オプション依存関係がスキップされた場合(`--omit=optional`)、
ラッパーはプラットフォームに対応するリリースバイナリをチェックサム検証付きで
ダウンロードします。

要件:Node.js 18以上とnpmへのネットワークアクセス。

### 旧名でインストールした方

バージョン0.0.15まで、パッケージは`@quebragalho-dev/cli`という名前でした。
この名前には新しいバージョンは出ません。ただし0.0.16のみ、移行のために
この名前でも公開されます:

- **qgの中からアップデートする場合**(起動時の通知または`qg upgrade`):
  qgは旧名で0.0.16をインストールし、その後自動で`@quebragalho/cli`に
  切り替えて再起動します。何もする必要はありません。
- **手動の場合:** 新しい方をインストールする前に古い方を削除してください。
  両方とも`qg`コマンドをインストールするため、npmは上書きを拒否します。

  ```bash
  npm uninstall -g @quebragalho-dev/cli
  npm install -g @quebragalho/cli
  ```

保存されたキーと設定はそのまま残ります;再ログインは不要です。

## go install

モジュールは公開されています;特別なアクセスは不要です。

```bash
go install github.com/quebragalho-dev/quebragalho-cli/cmd/qg@latest
```

Goのバイナリディレクトリ(`$GOBIN`または`~/go/bin`)に`qg`として
インストールされます。この方法ではエイリアス`quebragalho`は作成されません — 
必要であれば作成してください:

```bash
ln -s "$(command -v qg)" ~/.local/bin/quebragalho
```

Go 1.26.12以上が必要です。

## ソースコードから

リポジトリは公開されています;クローンに特別なアクセスは不要です。

Go 1.26.12以上が必要です。

```bash
git clone https://github.com/quebragalho-dev/quebragalho-cli.git
cd quebragalho-cli
make build     # ./qg と ./quebragalho(実エイリアス、同じバイト)を生成
./qg
```

`make build`が近道です;同等の手動コマンドは
`go build -o qg ./cmd/qg && cp qg quebragalho`です。どこからでも使えるように、
どちらかのバイナリを`PATH`内のディレクトリに置いてください
(`~/.local/bin`が良い選択です)。

Linuxでネイティブサンドボックスを使うには、ヘルパーもビルドしてください:

```bash
go build -o qg-linux-sandbox ./cmd/qg-linux-sandbox
go build -o qg-seccomp ./cmd/qg-seccomp   # オプションの互換性ラッパー
```

`qg`と`qg-linux-sandbox`を同じ`PATH`内のディレクトリに置いてください。
macOSでは追加のバイナリは不要です。Windowsでは`qg.exe`自体がヘルパーの
役割を果たします。

## Windows PowerShellスクリプト

```powershell
irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 | iex
```

デフォルトでは`%LOCALAPPDATA%\qg\bin`にインストールし(または`$env:QG_INSTALL_DIR`
が設定されている場合はそこに)、そのディレクトリをユーザーの`PATH`に追加します;
どこからでも`qg`を使うにはターミナルを開き直してください。

PowerShellが`qg.ps1`をブロックする場合(「このシステムではスクリプトの実行が
無効になっているため読み込めません」)、`qg.cmd`を使う(または`cmd`経由で実行する)
か、次でローカルスクリプトを許可してください:

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

## mise

リポジトリは公開されています;この方法に特別なアクセスは不要です。

```bash
mise use -g ubi:quebragalho-dev/quebragalho-cli
```

## リリースアーカイブの形式

ファイル名は次の通りです:

- `qg-v<バージョン>-macos-<アーキ>.tar.gz`
- `qg-v<バージョン>-linux-<アーキ>.tar.gz`
- `qg-v<バージョン>-windows-<アーキ>.zip`

サポート対象:`macos-x64`、`macos-arm64`、`linux-x64`、`linux-arm64`、
`windows-x64`、`windows-arm64`。

各アーカイブには対応する`.sha256`があります — インストールスクリプトは
両方をダウンロードし、チェックサムを検証してからバイナリをコピーします。
0.0.22以降、各アーカイブにはCIで署名されたSigstoreバンドル
(`<パッケージ>.sigstore.json`)も付いています。アーカイブはローカルで
次のように生成されます:

```bash
make release   # 6ターゲットのクロスビルド + チェックサム + verify
```

## 署名の検証(Sigstore)

[cosign](https://github.com/sigstore/cosign)がインストールされている状態で:

```bash
cosign verify-blob --bundle qg-v0.0.22-linux-x64.tar.gz.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/quebragalho-dev/quebragalho-cli/\.github/workflows/release-artifacts\.yml@refs/tags/v0.0.22$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  qg-v0.0.22-linux-x64.tar.gz
```

`scripts/install.sh`と`install.ps1`は、cosignがPATHにある場合、この確認を
自動的に行います;`qg update`は引き続きSHA-256のみを確認します。

tarballの中には、バイナリ`qg`、シンボリックリンク`quebragalho`(実エイリアス)、
オプションのヘルパー、npmラッパー、`README.md`、`package.json`、
`VERSION`が含まれています。

## アップデート

新しいリリースがあるか確認し、ダウンロード、検証して、その場で置き換えます:

```bash
qg update --check
qg upgrade
```

モード、フラグ、プラットフォーム別の詳細は[アップデートガイド](UPDATE.md)を
参照してください。

`qg upgrade`はバイナリの所有者に応じて動作が異なります:

- **npm**: `npm install -g @quebragalho/cli@latest`を代わりに実行します。
- **Homebrewのkeg(公開formulaなし;防御的検出のみ)**: 拒否し、
  `brew upgrade qg`を実行するよう指示します(kegのバイナリを置き換えても
  次の`brew upgrade`で元に戻されます)。
- **その他すべて**(curlスクリプトによる`/usr/local/bin`を含む):
  検証済みのリリースアーカイブをダウンロードし、バイナリをその場で
  置き換えます。
