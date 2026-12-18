# QG 설치하기

이미 일상적으로 사용하고 있는 방법을 선택하세요. 어떤 것도 "공식" 방법은 아닙니다.

| 방법 | 명령어 | 자동 업데이트 |
| --- | --- | --- |
| 설치 스크립트 (Linux, macOS) | `curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh \| bash` | `qg upgrade` |
| 설치 스크립트 (Windows) | `irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 \| iex` | `qg upgrade` |
| npm | `npm install -g @quebragalho/cli` | `qg upgrade` (npm 실행) |
| 릴리스 아카이브 | [Releases](https://github.com/quebragalho-dev/quebragalho-cli/releases)에서 다운로드 | `qg upgrade` |
| mise | `mise use -g ubi:quebragalho-dev/quebragalho-cli` | `mise upgrade` |
| `go install` | `go install github.com/quebragalho-dev/quebragalho-cli/cmd/qg@latest` | 다시 실행 |
| 소스 | `make build` | 다시 컴파일 |

`qg upgrade`는 바이너리의 소유자를 따릅니다: npm으로 설치된 경우 npm에 위임하고, 그 외 모든 경우(예외: mise로 관리되는 설치는 `mise upgrade` 사용)에는 바이너리를 제자리에서 교체합니다. 바이너리가 Homebrew keg 안에 있는 경우(방어적 감지이며, 공개된 formula는 없습니다), `qg upgrade`는 brew의 기록과 충돌하지 않도록 교체를 거부합니다 — 오류 메시지가 `brew upgrade qg`를 실행하라고 안내합니다.

릴리스 아카이브는 위의 대부분 방법의 기반이 됩니다: 설치 스크립트는 GitHub Release에 게시된 플랫폼 아카이브를 다운로드하고 설치 전에 체크섬을 검증합니다.

## 빠른 설치 (curl | sh) — Linux 및 macOS

```bash
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | bash
```

스크립트가 하는 일:

1. 플랫폼(`macos`/`linux`)과 아키텍처(`x64`/`arm64`)를 감지합니다;
2. GitHub 릴리스에서 `qg-v<버전>-<플랫폼>-<아키>.tar.gz`와 해당 `.sha256`을 다운로드합니다;
3. 추출 전에 체크섬(SHA-256)을 검증합니다;
4. 바이너리를 **`/usr/local/bin/qg`**(모드 755) — 또는 지정한 디렉터리 — 에 선택적 샌드박스 헬퍼와 함께 설치합니다;
5. 실제 별칭 **`/usr/local/bin/quebragalho`**(`qg`로의 상대 symlink)를 생성합니다;
6. `qg --version`을 실행하여 설치된 바이너리가 이 플랫폼에서 실행되는지 확인합니다.

이후에는 다음만 실행하면 됩니다:

```bash
qg --version
quebragalho --version   # 별칭 — 동일한 바이너리
```

### 권한 및 대체 디렉터리

`/usr/local/bin`은 일반적으로 관리자 쓰기 권한이 필요합니다. 스크립트가 권한 때문에 실패하면 다음 경로 중 하나를 선택하세요:

```bash
# 옵션 1: sudo 사용
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | sudo bash

# 옵션 2: 사용자 디렉터리 (sudo 불필요)
curl -fsSL https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.sh | QG_INSTALL_DIR="$HOME/.local/bin" bash
```

유용한 플래그: `--version <버전>`은 릴리스를 고정합니다(기본값: `latest`), `--repo <owner/repo>`는 저장소를 변경하며, `--install-dir <경로>`는 `QG_INSTALL_DIR`과 동일합니다. 동일한 옵션이 환경 변수로도 존재합니다: `QG_VERSION` (기본값: `latest`), `QG_REPO` (기본값: `quebragalho-dev/quebragalho-cli`), `QG_INSTALL_DIR` (기본값: `/usr/local/bin`).

`--install-dir`/`QG_INSTALL_DIR` 없이는 기본값 `/usr/local/bin`이 관리자 쓰기 권한을 요구합니다. 쓰기 권한이 없으면 스크립트가 자동으로 쓰기 가능한 사용자 디렉터리로 전환하며, `PATH`에 이미 있는 디렉터리를 우선하되 순서는 다음과 같습니다: `$HOME/.local/bin`, `/opt/homebrew/bin`, `$HOME/.bin`. 스크립트는 어떤 디렉터리를 선택했는지, 그리고 그것이 `PATH`에 없는지 알려줍니다.

## PATH

`qg`가 어느 디렉터리에서든 응답하려면 설치 디렉터리가 `PATH`에 있어야 합니다. `/usr/local/bin`은 보통 이미 포함되어 있습니다; 그렇지 않다면:

```bash
export PATH="/usr/local/bin:$PATH"
```

영구 적용하려면 이 줄을 `~/.bashrc`, `~/.zshrc` 또는 해당 파일에 추가하세요. `~/.local/bin`에 설치한 경우에도 이 export가 필요합니다.

설치 스크립트 자체가 설치된 디렉터리가 `PATH`에 없을 때 알려줍니다.

## Linux / Ubuntu 24.04+: 샌드박스 환경

`qg` 명령(bash, MCP 서버, 훅)은 bubblewrap(`bwrap`)이 작동할 때 그 안에서 실행됩니다. Ubuntu 24.04 이상에서는 AppArmor가 기본적으로 권한 없는 user namespace를 차단합니다(`kernel.apparmor_restrict_unprivileged_userns=1`): `bwrap`은 설치되어 있지만 `bwrap: loopback: Failed RTM_NEWADDR: Operation not permitted`로 실패합니다. 수정하지 않으면 `qg`가 세션당 한 번 경고("샌드박스 환경을 사용할 수 없음…")하고 명령이 네이티브 격리 없이 실행됩니다. `qg doctor`가 진단을 보여줍니다.

권장 방법은 `bwrap` 전용 AppArmor 프로필입니다(시스템 나머지의 보호는 건드리지 않고 `bwrap`만 허용):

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

`qg doctor`로 확인하세요: `sandbox.backend` 검사가 `pass`로, `qg sandbox policy`가 `backend: linux-bwrap`으로 돌아와야 합니다.

대안은 시스템 전체에서 권한 없는 user namespace를 허용하는 것입니다:

```bash
sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0
```

이 방법은 해결되지만 `bwrap`뿐 아니라 **시스템 전체의 보호를 약화시킵니다** — 위의 AppArmor 프로필을 선호하세요. 재부팅 후에도 유지하려면 `/etc/sysctl.d/`에 `kernel.apparmor_restrict_unprivileged_userns=0`을 기록하세요.

## 제거하기

설치 디렉터리에서 바이너리와 별칭을 제거하세요:

```bash
sudo rm -f /usr/local/bin/qg /usr/local/bin/quebragalho
# 사용자 디렉터리에 설치한 경우:
rm -f "$HOME/.local/bin/qg" "$HOME/.local/bin/quebragalho"
```

설치 시 샌드박스 헬퍼가 복사되었다면(Linux) 그것들도 제거하세요:

```bash
sudo rm -f /usr/local/bin/qg-linux-sandbox /usr/local/bin/qg-seccomp
```

`qg`를 실행한 적이 있다면 로컬 파일만 남습니다:

```bash
rm -rf ~/.config/qg         # 설정, 테마, 플러그인 (저장된 키도 사라짐)
rm -rf ~/.local/share/qg    # 세션, 스킬, cron 및 작업 (XDG_DATA_HOME)
rm -rf ~/.local/state/qg    # 로컬 worktree (XDG_STATE_HOME)
rm -rf ~/Library/Caches/qg  # 캐시 (Linux: ~/.cache/qg)
```

펫을 사용한 경우 남긴 것을 수동으로 지울 수 있습니다: qg 설정 폴더 안의 `pets/`와 같은 설정 폴더의 `images/frame-cache`.

npm, mise 또는 `go install`로 설치한 경우 해당 관리자로 제거해야 합니다(`npm uninstall -g @quebragalho/cli`, `mise uninstall …`).

## npm

```bash
npm install -g @quebragalho/cli
qg
```

패키지는 **두 가지 명령 이름** 모두 설치합니다: `qg`와 별칭 `quebragalho`. Linux와 macOS의 x64 및 arm64(및 Windows의 x64 및 arm64)를 지원합니다. 설치 스크립트나 npm 레지스트리 외부의 다운로드가 없습니다. 선택적 종속성이 건너뛰어진 경우(`--omit=optional`), 래퍼가 체크섬 검증과 함께 플랫폼에 맞는 릴리스 바이너리를 다운로드합니다.

요구 사항: Node.js 18+ 및 npm 네트워크 접근.

### 이전 이름으로 설치한 경우

버전 0.0.15까지 패키지 이름은 `@quebragalho-dev/cli`였습니다. 이 이름은 더 이상 버전을 받지 않으며, 예외적으로 0.0.16만 전환을 위해 두 이름 모두로 출시됩니다:

- **qg 내부에서 업데이트** (열 때의 안내 또는 `qg upgrade`): qg가 이전 이름으로 0.0.16을 설치한 다음 스스로 `@quebragalho/cli`로 전환하고 다시 엽니다. 아무것도 할 필요가 없습니다.
- **수동으로:** 새 것을 설치하기 전에 이전 것을 제거하세요. 둘 다 `qg` 명령을 설치하므로 npm이 덮어쓰기를 거부합니다.

  ```bash
  npm uninstall -g @quebragalho-dev/cli
  npm install -g @quebragalho/cli
  ```

저장된 키와 설정은 그대로 유지되며, 다시 로그인할 필요가 없습니다.

## go install

모듈은 공개이며 특별한 접근 권한이 필요 없습니다.

```bash
go install github.com/quebragalho-dev/quebragalho-cli/cmd/qg@latest
```

Go 바이너리 디렉터리(`$GOBIN` 또는 `~/go/bin`)에 `qg`로 설치됩니다. 이 방법에서는 `quebragalho` 별칭이 생성되지 않습니다 — 원하면 직접 만드세요:

```bash
ln -s "$(command -v qg)" ~/.local/bin/quebragalho
```

Go 1.26.12+가 필요합니다.

## 소스 코드에서 빌드

저장소는 공개이며, 클론에 특별한 접근 권한이 필요 없습니다.

Go 1.26.12+가 필요합니다.

```bash
git clone https://github.com/quebragalho-dev/quebragalho-cli.git
cd quebragalho-cli
make build     # ./qg와 ./quebragalho 생성 (실제 별칭, 동일한 바이트)
./qg
```

`make build`가 빠른 방법이며, 수동으로 동등하게 하려면 `go build -o qg ./cmd/qg && cp qg quebragalho`입니다. 어디서든 사용하려면 바이너리 중 하나를 `PATH`의 디렉터리(`~/.local/bin`이 좋은 선택)에 두세요.

Linux에서 네이티브 샌드박스를 사용하려면 헬퍼도 빌드하세요:

```bash
go build -o qg-linux-sandbox ./cmd/qg-linux-sandbox
go build -o qg-seccomp ./cmd/qg-seccomp   # 선택적 호환성 래퍼
```

`qg`와 `qg-linux-sandbox`를 `PATH`의 같은 디렉터리에 두세요. macOS에서는 추가 바이너리가 필요 없습니다. Windows에서는 `qg.exe` 자체가 헬퍼 역할을 합니다.

## Windows PowerShell 스크립트

```powershell
irm https://raw.githubusercontent.com/quebragalho-dev/quebragalho-cli/main/scripts/install.ps1 | iex
```

기본적으로 `%LOCALAPPDATA%\qg\bin`(또는 `$env:QG_INSTALL_DIR`이 설정된 경우 해당 경로)에 설치하고 이 디렉터리를 사용자 `PATH`에 추가합니다; 어디서든 `qg`를 사용하려면 터미널을 다시 여세요.

PowerShell이 `qg.ps1`을 차단하는 경우("이 시스템에서 스크립트 실행이 비활성화되어 있어 로드할 수 없습니다"), `qg.cmd`를 사용하거나(또는 `cmd`로 실행) 다음으로 로컬 스크립트를 허용하세요:

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

## mise

저장소는 공개이며 이 방법은 특별한 접근 권한이 필요 없습니다.

```bash
mise use -g ubi:quebragalho-dev/quebragalho-cli
```

## 릴리스 아카이브 형식

아카이브 이름은 다음과 같습니다:

- `qg-v<버전>-macos-<아키>.tar.gz`
- `qg-v<버전>-linux-<아키>.tar.gz`
- `qg-v<버전>-windows-<아키>.zip`

지원 대상: `macos-x64`, `macos-arm64`, `linux-x64`, `linux-arm64`, `windows-x64`, `windows-arm64`.

각 아카이브에는 해당 `.sha256`이 있습니다 — 설치 스크립트는 둘 다 다운로드하고 체크섬을 검증한 후에야 바이너리를 복사합니다. 0.0.22부터 각 아카이브에는 CI에서 서명된 Sigstore 번들(`<패키지>.sigstore.json`)도 있습니다. 아카이브는 로컬에서 다음으로 생성됩니다:

```bash
make release   # 6개 대상 크로스 빌드 + 체크섬 + 검증
```

## 서명 검증 (Sigstore)

[cosign](https://github.com/sigstore/cosign)이 설치되어 있는 경우:

```bash
cosign verify-blob --bundle qg-v0.0.22-linux-x64.tar.gz.sigstore.json \
  --certificate-identity-regexp '^https://github\.com/quebragalho-dev/quebragalho-cli/\.github/workflows/release-artifacts\.yml@refs/tags/v0.0.22$' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  qg-v0.0.22-linux-x64.tar.gz
```

`scripts/install.sh`와 `install.ps1`은 cosign이 PATH에 있을 때 이 검증을 자동으로 수행합니다; `qg update`는 계속 SHA-256만 검증합니다.

tarball 안에는 `qg` 바이너리, `quebragalho` symlink(실제 별칭), 선택적 헬퍼, npm 래퍼, `README.md`, `package.json`, `VERSION`이 있습니다.

## 업데이트하기

새 릴리스가 있는지 확인하고, 다운로드하고, 검증하고, 제자리에서 교체하세요:

```bash
qg update --check
qg upgrade
```

모드, 플래그, 플랫폼별 세부 사항은 [업데이트 가이드](UPDATE.md)를 참조하세요.

`qg upgrade`는 바이너리 소유자에 따라 다르게 동작합니다:

- **npm**: `npm install -g @quebragalho/cli@latest`를 대신 실행합니다.
- **Homebrew keg (공개된 formula 없음; 방어적 감지만)**: 거부하고 `brew upgrade qg`를 실행하라고 안내합니다(keg 바이너리를 교체하면 다음 `brew upgrade`에서 되돌려집니다).
- **그 외 모든 것** (curl 스크립트의 `/usr/local/bin` 포함): 검증된 릴리스 아카이브를 다운로드하고 바이너리를 제자리에서 교체합니다.
