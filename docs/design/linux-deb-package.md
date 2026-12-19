# Linux amd64 .deb 打包方案

状态：已实施（`scripts/package-linux-deb.sh`、`scripts/package_linux_deb_test.go`、`assets/cove.desktop`、`.github/workflows/release.yml`）
范围：桌面 GUI `cove`，仅 `amd64`；`cove-serve`、`arm64`、自建 apt 仓库不在本次范围
相关文件：`.github/workflows/release.yml`、`scripts/package-linux-deb.sh`（新增）、`scripts/package_linux_deb_test.go`（新增）、`assets/cove.desktop`（新增）、`README.md`、`AGENTS.md`

---

## 1. 目标

桌面发布（`v*.*.*`，含 `-fork` 与 `-alpha/-beta/-rc` 预发布）在上传 `Cove-<tag>-linux-amd64.tar.gz` 的同时，额外产出 `Cove-<tag>-linux-amd64.deb`，进入同一份 `SHA256SUMS.txt`。现有 `tar.gz` 文件名、应用内更新器的资产契约（`internal/updater.ExpectedAssetName`）保持不变。

## 2. 产物与安装布局

- 文件名：`Cove-<tag>-linux-amd64.deb`，与 `Cove-<tag>-linux-<arch>.tar.gz` 同族命名。
- Debian 字段：`Package: cove`、`Architecture: amd64`、`Section: devel`、`Priority: optional`。
- 安装内容：

| 路径 | 权限 | 来源 |
| :--- | :--- | :--- |
| `/usr/bin/cove` | 0755 | `stage/cove`（与 tar.gz 同一份 `-X main.version=<tag>` 构建） |
| `/usr/share/applications/cove.desktop` | 0644 | `assets/cove.desktop`（新增，进仓库便于审阅） |
| `/usr/share/icons/hicolor/512x512/apps/cove.png` | 0644 | `assets/icon.png`（512×512） |
| `/usr/share/doc/cove/copyright` | 0644 | `LICENSE`（MIT） |

- 不写 `conffiles`：用户配置在 `~/.config/cove`，不经 dpkg 管理。

## 3. Debian 版本号映射

| release tag | Debian `Version` |
| :--- | :--- |
| `v0.45.0` | `0.45.0` |
| `v0.45.0-beta.1` | `0.45.0~beta.1` |
| `v0.43.3-fork` | `0.43.3~fork` |

规则：去掉前导 `v`，把第一个 `-` 换成 `~`（`~` 的排序早于正式版，预发布与 fork 包都不会被 apt 判定为高于正式版），结果必须匹配 `^[0-9][A-Za-z0-9.+~]*$`。脚本先调用 `scripts/validate-release-tag.sh desktop <tag>`，与现有发布流程共用一套 tag 校验。

## 4. 打包实现：`scripts/package-linux-deb.sh`

用 runner 自带的 `dpkg-deb`，不引入 nfpm / fakeroot / 新 Go 依赖（仓库要求零 CGO、最少外部工具）。

两个子命令：

- `package-linux-deb.sh version <tag>`：只做版本号映射并打印，纯字符串处理，Windows runner 上也能跑测试。
- `package-linux-deb.sh build <tag> <arch> <stage-dir> <out-dir>`：由已构建好的 `stage/cove` 组装 `.deb`。

`build` 步骤：

1. 校验 `arch` 仅接受 `amd64`，`stage/cove` 必须存在且可执行。
2. 在临时目录 `root/` 下铺开上表的四个文件，权限显式 `chmod`，时间戳统一 `touch -d @${SOURCE_DATE_EPOCH}`。
3. `SOURCE_DATE_EPOCH` 取 `git log -1 --format=%ct`（缺省回退到 0），导出给 `dpkg-deb`，两次构建同输入得到同一 `.deb`。
4. 写 `root/DEBIAN/control`（含按 `du -sk` 计算的 `Installed-Size`）与 `root/DEBIAN/md5sums`。
5. `dpkg-deb --root-owner-group -Zxz --build root <out-dir>/Cove-<tag>-linux-<arch>.deb`（`--root-owner-group` 免 fakeroot）。
6. 编译机架构（`dpkg --print-architecture`）等于目标架构时，运行 `stage/cove --version`，断言输出为 `cove <tag>`。

`DEBIAN/control`：

```text
Package: cove
Version: 0.43.3~fork
Section: devel
Priority: optional
Architecture: amd64
Maintainer: <待确认>
Installed-Size: <KB>
Depends: libgtk-4-1 (>= 4.14), libglib2.0-0, libcairo2, libgdk-pixbuf-2.0-0, git
Recommends: libx11-6, libxtst6, libsecret-1-0, libgtk-4-layer-shell0, libwebkitgtk-6.0-4, gh, xdg-utils
Description: Cove desktop workspace for AI coding agents
 Lightweight, pure-Go desktop workspace for running and reviewing
 multiple AI coding agents in parallel across isolated Git worktrees.
```

依赖依据（`third_party/mygo/internal/linux/ffi.go`）：

- `load()` 启动即必须：`libglib-2.0.so.0`、`libgobject-2.0.so.0`、`libgio-2.0.so.0`、`libgtk-4.so.1`（`checkGTKVersion()` 要求 ≥ 4.14）、`libcairo.so.2`、`libgdk_pixbuf-2.0.so.0` → `Depends`。
- 懒加载：`libX11`/`libXtst`（仅 X11 后端）、`libsecret-1`、`libgtk4-layer-shell`（存在则用）、`libwebkitgtk-6.0`（仅 WebView）→ `Recommends`。
- `git` 为工作区核心依赖，列 `Depends`；`gh`、`xdg-utils` 列 `Recommends`。
- Ubuntu 24.04+/Debian trixie 的 t64 包对旧包名提供 `Provides`，依赖沿用旧名可同时覆盖两代发行版。

## 5. `.desktop` 与图标

`assets/cove.desktop`：

```ini
[Desktop Entry]
Type=Application
Name=Cove
Comment=Workspace for AI coding agents
Exec=cove
Icon=cove
Terminal=false
Categories=Development;
StartupNotify=true
StartupWMClass=cove
```

`StartupWMClass=cove` 与 mygo 在 Wayland/X11 下 `g_set_prgname(filepath.Base(exe))` 的窗口类一致。`Exec` 不带 `%F`：`main.go` 对未知参数不报错但也不处理文件打开，避免给出名义上的文件关联。

## 6. CI 流水线改动（`.github/workflows/release.yml`）

`build-linux` job 增加两个仅在 amd64 生效的 step，`publish` 的资产矩阵补一项：

```yaml
      - name: Build amd64 .deb package
        if: matrix.arch == 'amd64'
        env:
          TAG: ${{ needs.verify.outputs.tag }}
        shell: bash
        run: |
          set -euo pipefail
          ./scripts/package-linux-deb.sh build "${TAG}" amd64 stage dist
          ls -lh dist/*.deb

      - name: Upload amd64 .deb package
        if: matrix.arch == 'amd64'
        uses: actions/upload-artifact@v4
        with:
          name: cove-linux-amd64-deb
          path: dist/*.deb
          if-no-files-found: error
```

```yaml
          ./scripts/verify-release-assets.sh release-assets \
            "Cove-${TAG}-linux-amd64.tar.gz" "Cove-${TAG}-linux-arm64.tar.gz" \
            "Cove-${TAG}-linux-amd64.deb" \
            ...
```

- `.deb 单独 artifact`：`build-linux` 的 arm64 矩阵项不产 deb，独立上传避免 `if-no-files-found: error` 的判断歧义；`publish` 用 `merge-multiple: true` 下载，无需额外改动。
- `verify-release-assets.sh` 只做精确数量与命名校验，不检查扩展名，新增一项即可纳入 `SHA256SUMS.txt`，无需脚本改动。
- 预计增量：约 2 秒构建 + 约 2 MB 上传。

## 7. 校验与测试

新增 `scripts/package_linux_deb_test.go`（`package scripts`，随 `go test ./...` 运行）：

- 版本映射：正式版、`-alpha/-beta/-rc`、`-fork`、非法 tag 拒绝。
- 存在 `dpkg-deb` 时（ubuntu-latest、Linux 开发机）：用合成 `stage/cove`（shell 脚本占位，`--version` 打印 `cove <tag>`）构建两次，断言
  - `dpkg-deb -f` 的 `Package`/`Version`/`Architecture`/`Depends`/`Installed-Size`；
  - `dpkg-deb --contents` 的四个安装路径与权限位；
  - 两次 `.deb` 字节一致（可复现构建）；
  - 缺失 `stage/cove` 时失败退出且不留半成品。
- 无 `dpkg-deb` 环境（windows-latest）只跑版本映射，`t.Skip` 跳过构建断言。

`ci.yml` 无需改动：`test` job 在 ubuntu-latest 上跑 `go test ./...` 自动覆盖打包脚本，PR 阶段即可发现脚本回归；发布前 `verify` job 的 `go vet`/`go test` 同样覆盖。

## 8. 文档同步

- `README.md` 的 Desktop 资产表增加一行：`-linux-amd64.deb`（Linux `amd64`）。
- `AGENTS.md` 的「Build Injection & Updater Asset Contract」Linux 条目补上 `Cove-<tag>-linux-amd64.deb`（手动安装用，非更新器目标）。
- 本设计文档随实现落地更新状态行。

## 9. 边界与已知风险

- 应用内更新器不处理 `.deb`：更新仍走 `tar.gz` 替换二进制的路径；装在 `/usr/bin` 时需要 root，普通用户会失败。文档需写明 deb 安装的机器通过重新下载 `.deb` 升级；后续可让更新器检测二进制所属 deb 包（`dpkg -S`）并转成提示。
- 未签名、无 apt 仓库：与现有桌面资产一致，只提供 SHA-256 完整性，发布者身份仍依赖 GitHub。
- 未跑 lintian：ubuntu-latest 不预装，结构断言替代；如需强制策略校验再单独加步骤。
- arm64 后续放开只需去掉 workflow 的 `if: matrix.arch == 'amd64'` 并扩展脚本对 arch 的允许值。

## 10. 待确认

1. `Maintainer` 与 `Homepage` 字段取值（缺少真实联系邮箱时通常写 `Cove Maintainers <noreply@github.com>` 或 fork 维护者邮箱）。
2. 包名用 `cove` 还是 `cove-desktop`（避免与发行版同名包冲突）。
3. `git` 是否列入 `Depends`（当前设计列入，否则 `apt install` 后工作区不可用）。
4. 是否把 `.desktop` 与图标同时放进 `tar.gz`（当前设计不放，保持 tar.gz 现状）。
