# 安装 QG

选择你日常工作流中已在使用的方式即可，没有所谓的"官方"方式。

| 方法 | 命令 | 自动更新 |
| --- | --- | --- |
| 安装脚本（Linux、macOS） | `curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh \| bash` | `qg upgrade` |
| 安装脚本（Windows） | `irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 \| iex` | `qg upgrade` |
| npm | `npm install -g @quebragalho/cli` | `qg upgrade`（调用 npm） |
| Release 文件 | 从 [Releases](https://github.com/quebragalho-dev/quebragalho-cli/releases) 下载 | `qg upgrade` |
| mise | `mise use -g ubi:quebragalho-dev/quebragalho-cli` | `mise upgrade` |
| `go install` | `go install github.com/quebragalho-dev/quebragalho-cli/cmd/qg@latest` | 重新运行 |
| 源码 | `make build` | 重新编译 |

`qg upgrade` 根据二进制文件的所有者来决定行为：如果通过 npm 安装则委托给 npm，其余情况（包括 mise 管理的安装）则原地替换二进制文件——mise 是例外，请使用 `mise upgrade`。如果二进制文件位于 Homebrew 的 keg 内（防御性检测；目前并没有发布过 formula），`qg upgrade` 会拒绝替换，以免与 brew 的记录冲突——错误信息会提示你运行 `brew upgrade qg`。

Release 文件是上述大多数方法的基础：安装脚本会下载 GitHub Release 中对应平台的压缩包，并在安装前验证校验和。

## 快速安装（curl | sh）——Linux 和 macOS

```bash
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | bash
```

脚本执行的操作：

1. 检测你的平台（`macos`/`linux`）和架构（`x64`/`arm64`）；
2. 从 GitHub Release 下载 `qg-v<版本>-<平台>-<架构>.tar.gz` 及对应的 `.sha256` 文件；
3. 解压前验证校验和（SHA-256）；
4. 将二进制文件安装到 **`/usr/local/bin/qg`**（权限 755）——或你指定的目录——并附带可选的沙箱辅助程序；
5. 创建真正的别名 **`/usr/local/bin/quebragalho`**（指向 `qg` 的相对符号链接）；
6. 运行 `qg --version` 确认已安装的二进制文件能在当前平台上执行。

然后只需：

```bash
qg --version
quebragalho --version   # 别名 —— 同一个二进制文件
```

### 权限与自定义安装目录

`/usr/local/bin` 通常需要管理员写权限。如果脚本因权限不足而失败，可以选择以下方式之一：

```bash
# 方案 1：使用 sudo
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | sudo bash

# 方案 2：用户目录（无需 sudo）
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | QG_INSTALL_DIR="$HOME/.local/bin" bash
```

常用参数：`--version <版本>` 固定 release 版本（默认：`latest`），`--repo <owner/repo>` 更换仓库，`--install-dir <路径>` 等同于 `QG_INSTALL_DIR`。这些选项也有对应的环境变量：`QG_VERSION`（默认：`latest`）、`QG_REPO`（默认：`quebragalho-dev/quebragalho-cli`）和 `QG_INSTALL_DIR`（默认：`/usr/local/bin`）。

在没有 `--install-dir`/`QG_INSTALL_DIR` 的情况下，默认的 `/usr/local/bin` 需要管理员写权限。如果该目录不可写，脚本会自动回退到可写的用户目录，优先选择已在 `PATH` 中的目录，顺序为：`$HOME/.local/bin`、`/opt/homebrew/bin`、`$HOME/.bin`。脚本会提示选择了哪个目录，以及该目录是否在 `PATH` 中。

## PATH

只有安装目录在 `PATH` 中，`qg` 才能在任意目录下使用。`/usr/local/bin` 通常已在其中；如果不在：

```bash
export PATH="/usr/local/bin:$PATH"
```

要持久化，请将该行添加到你的 `~/.bashrc`、`~/.zshrc` 或对应配置文件中。安装到 `~/.local/bin` 时同样需要这个导出操作。

如果安装目录不在 `PATH` 中，脚本本身也会给出提示。

## Linux / Ubuntu 24.04+：沙箱隔离环境

当 bubblewrap（`bwrap`）可用时，`qg` 的命令（bash、MCP 服务器、hooks）会在其中运行。在 Ubuntu 24.04 或更高版本中，AppArmor 默认阻止无特权 user namespaces（`kernel.apparmor_restrict_unprivileged_userns=1`）：`bwrap` 虽已安装，但会以 `bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted` 失败。未经修复时，`qg` 每次会话会提示一次（"沙箱隔离不可用……"），命令将在没有原生隔离的情况下运行。`qg doctor` 会显示诊断信息。

推荐的做法是只为 `bwrap` 创建一个 AppArmor 配置文件（只放行它，不影响系统其余部分的保护）：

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

用 `qg doctor` 验证：`sandbox.backend` 检查应恢复为 `pass`，`qg sandbox policy` 应显示 `backend: linux-bwrap`。

另一种方案是在整个系统范围内放开无特权 user namespaces：

```bash
sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
```

这确实能解决问题，但会**降低整个系统的防护**，而不仅仅是 `bwrap`——请优先使用上面的 AppArmor 配置文件方案。要在重启后持久生效，请将 `kernel.apparmor_restrict_unprivileged_userns=0` 写入 `/etc/sysctl.d/`。

## 卸载

从安装目录删除二进制文件和别名：

```bash
sudo rm -f /usr/local/bin/qg /usr/local/bin/quebragalho
# 用户目录安装的情况：
rm -f "$HOME/.local/bin/qg" "$HOME/.local/bin/quebragalho"
```

如果安装时复制了沙箱辅助程序（Linux），也一并删除：

```bash
sudo rm -f /usr/local/bin/qg-linux-sandbox /usr/local/bin/qg-seccomp
```

剩下的只有本地文件（如果你运行过 `qg` 的话）：

```bash
rm -rf ~/.config/qg         # 配置、主题和插件（已保存的密钥也会随之消失）
rm -rf ~/.local/share/qg    # 会话、skills、cron 和任务（XDG_DATA_HOME）
rm -rf ~/.local/state/qg    # 本地 worktree（XDG_STATE_HOME）
rm -rf ~/Library/Caches/qg  # 缓存（Linux：~/.cache/qg）
```

使用过 pet 的用户可以手动删除它留下的内容：qg 配置目录下的 `pets/`，以及同一配置目录中的 `images/frame-cache`。

通过 npm、mise 或 `go install` 安装的，应使用对应的管理器卸载（`npm uninstall -g @quebragalho/cli`、`mise uninstall …`）。

## npm

```bash
npm install -g @quebragalho/cli
qg
```

该包会安装**两个命令名**：`qg` 和别名 `quebragalho`。支持 Linux 和 macOS 的 x64 与 arm64（以及 Windows 的 x64 与 arm64）。没有安装脚本，也不会从 npm 注册表之外下载任何内容。如果可选依赖被跳过（`--omit=optional`），wrapper 会下载与你平台匹配的 release 二进制文件，并进行校验和验证。

要求：Node.js 18+ 以及可访问 npm 的网络。

### 使用旧包名安装的用户

在 0.0.15 版本之前，包名是 `@quebragalho-dev/cli`。该名称不再发布新版本，唯一的例外是 0.0.16，它也会发布到旧名称下，专门用于迁移：

- **在 qg 内更新**（启动时的提示或 `qg upgrade`）：qg 会先通过旧名称安装 0.0.16，然后自动切换到 `@quebragalho/cli` 并重新启动。无需任何手动操作。
- **手动操作：** 先卸载旧包再安装新包。两者都会安装 `qg` 命令，npm 不允许覆盖。

  ```bash
  npm uninstall -g @quebragalho-dev/cli
  npm install -g @quebragalho/cli
  ```

已保存的密钥和配置保持原位，无需重新登录。

## go install

该模块是公开的，无需特殊访问权限。

```bash
go install github.com/quebragalho-dev/quebragalho-cli/cmd/qg@latest
```

会以 `qg` 为名安装到你的 Go 二进制目录（`$GOBIN` 或 `~/go/bin`）。此方法不会创建 `quebragalho` 别名——如需可自行创建：

```bash
ln -s "$(command -v qg)" ~/.local/bin/quebragalho
```

需要 Go 1.26.12+。

## 从源码构建

仓库是公开的，克隆无需特殊访问权限。

需要 Go 1.26.12+。

```bash
git clone https://github.com/quebragalho-dev/quebragalho-cli.git
cd quebragalho-cli
make build     # 生成 ./qg 和 ./quebragalho（真实别名，字节相同）
./qg
```

`make build` 是快捷方式；等价的手动命令是
`go build -o qg ./cmd/qg && cp qg quebragalho`。将其中一个二进制文件放入 `PATH` 中的目录（`~/.local/bin` 是个不错的选择），即可在任意位置使用。

在 Linux 上，如需原生沙箱，还需构建辅助程序：

```bash
go build -o qg-linux-sandbox ./cmd/qg-linux-sandbox
go build -o qg-seccomp ./cmd/qg-seccomp   # 可选的兼容 wrapper
```

将 `qg` 和 `qg-linux-sandbox` 放在 `PATH` 中的同一目录。macOS 不需要额外的二进制文件。在 Windows 上，`qg.exe` 本身就充当辅助程序的角色。

## Windows PowerShell 脚本

```powershell
irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 | iex
```

默认安装到 `%LOCALAPPDATA%\qg\bin`（如果设置了 `$env:QG_INSTALL_DIR` 则使用该目录），并将该目录添加到用户 `PATH`；重新打开终端后即可在任意位置使用 `qg`。

如果 PowerShell 阻止 `qg.ps1`（"无法加载，因为在此系统上禁止执行脚本"），请改用 `qg.cmd`（或通过 `cmd` 运行），或者用以下命令放行本地脚本：

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

## mise

仓库是公开的，此方法无需特殊访问权限。

```bash
mise use -g ubi:quebragalho-dev/quebragalho-cli
```

## Release 文件格式

文件命名规则：

- `qg-v<版本>-macos-<架构>.tar.gz`
- `qg-v<版本>-linux-<架构>.tar.gz`
- `qg-v<版本>-windows-<架构>.zip`

支持的目标：`macos-x64`、`macos-arm64`、`linux-x64`、`linux-arm64`、`windows-x64`、`windows-arm64`。

每个文件都有对应的 `.sha256`——安装脚本会同时下载两者，验证校验和后才复制二进制文件。从 0.0.22 起，每个文件还带有 Sigstore bundle（`<包名>.sigstore.json`），在 CI 中签名。这些文件通过以下命令在本地生成：

```bash
make release   # 交叉构建 6 个目标 + 校验和 + verify
```

## 验证签名（Sigstore）

安装 [cosign](https://github.com/sigstore/cosign) 后：

```bash
cosign verify-blob --bundle qg-v0.0.22-linux-x64.tar.gz.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/quebragalho-dev/quebragalho-cli/\.github/workflows/release-artifacts\.yml@refs/tags/v0.0.22$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  qg-v0.0.22-linux-x64.tar.gz
```

当 PATH 中存在 cosign 时，`scripts/install.sh` 和 `install.ps1` 会自动完成这项验证；`qg update` 仍然只校验 SHA-256。

tarball 内包含 `qg` 二进制文件、`quebragalho` 符号链接（真实别名）、可选辅助程序、npm wrapper、`README.md`、`package.json` 和 `VERSION`。

## 更新

检查是否有新 release，下载、验证并原地替换：

```bash
qg update --check
qg upgrade
```

关于模式、参数和各平台细节，请参阅[更新指南](UPDATE.md)。

`qg upgrade` 的行为因二进制文件的所有者而异：

- **npm**：替你运行 `npm install -g @quebragalho/cli@latest`。
- **Homebrew keg（未发布 formula；仅为防御性检测）**：拒绝替换，并提示运行 `brew upgrade qg`（替换 keg 中的二进制文件会在下次 `brew upgrade` 时被还原）。
- **其余所有情况**（包括 curl 脚本安装的 `/usr/local/bin`）：下载经过验证的 release 文件并原地替换二进制文件。
