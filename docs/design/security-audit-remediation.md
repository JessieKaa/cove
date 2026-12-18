# Cove 安全走查修复技术方案

状态：首版已实施（本地编译/静态检查/测试已完成；Android Gradle 与跨平台动态验证待 CI 补跑）  
基线：`d7fa28f`  
范围：首版（v1）安全闭环；后续增强单列在 13.6 与 14.2  
覆盖：桌面端、无头 `cove-serve`、远程/移动端复用链路与发布工作流  
相关代码：`internal/agent/hook.go`、`internal/ui/runtime.go`、`internal/core/engine.go`、`internal/ui/bots_runner.go`、`internal/ui/chat.go`、`internal/ui/update.go`、`internal/updater/*`、`internal/git/git.go`、`internal/config/prefs.go`、`internal/ui/images.go`、`internal/ui/settings.go`、`.github/workflows/release*.yml`、`scripts/package-*.sh`、`mobile/android/app/src/main/java/dev/cove/mobile/data/CoveAppUpdater.kt`

本方案覆盖走查确认的 7 个高危问题、8 个中危问题，以及发布完整性相关的补充加固项。目标是给出可直接拆成 PR 的实现设计，不包含漏洞利用载荷。

---

## 0. 结论摘要

首版（v1）目标是：以最小可用改动关闭 7 个高危和 8 个中危的主要攻击面，默认 fail closed，保留现有核心工作流；所有体验增强和深度供应链加固放入后续版本（13.6）。

1. **停止把 loopback 和命令字符串当安全边界。** Hook 改为每次运行签发、可撤销、带期限的 capability 并加严格事件/超时校验；删除 Bot shell 白名单自动审批；审批卡片展示权威工具输入、digest 与可展开内容，删除离屏 Enter 盲批；外部链接不再经过 `cmd.exe` 解释。
2. **停止隐式执行与隐式信任。** 首版创建 worktree 不再自动执行 `setup.sh`，也不再自动链接 `.env`；提供用户点击后的确认执行入口。更新器强制校验 SHA-256，限制 HTTPS/重定向、下载/解压资源和私有随机临时路径；发布工作流不再把 tag 直接拼入 shell。
3. **首版对低成本侧效应直接 fail closed。** 远程 Markdown 图片不再自动请求，改为外部链接/占位并由用户主动打开；终端默认禁止 OSC 52/5522 写剪贴板；Git 分支名在命令前做权威校验；配置/会话文件使用 `0600`/`0700`、限制加载大小、对高置信度秘密脱敏并提供关闭/清理历史入口。
4. **后续版本增强（首版不做）：** 结构化 Bot 管理工具、setup 信任版本管理 UI 与自动 `.env` 链接、远程图片内联加载/公网 SSRF 网络策略、更新元数据 Ed25519 签名、事务化安装/健康标记/回滚重构、全量脱敏与本地加密、macOS 发布 job 自动化。
5. **兼容策略：** 安全修复默认 fail closed。旧 Hook 配置缺少 capability 会被拒绝并显示升级提示；旧 `run_setup_script=true` 迁移为禁用自动执行并提示手动方式；旧更新包缺少 `SHA256SUMS.txt` 直接拒绝。

工作包与首版范围：

| 工作包 | 首版状态 | 解决的问题 | 主要落点 |
| --- | --- | --- | --- |
| WP1 Hook capability 与严格协议 | v1 必需 | Hook 无鉴权、畸形 JSON 返回 approve、审批无超时/并发上限 | `internal/agent`、所有 `HookServer` 调用方 |
| WP2 审批完整性与 Bot 自动审批 | v1 必需（结构化 Bot 工具延后） | Bot 单个 `&` 绕过、审批卡片隐藏输入、离屏 Enter 盲批 | `internal/ui/bots_runner.go`、`internal/agent/acp.go`、`internal/ui/chat.go` |
| WP3 外部 URL 与本地链接打开 | v1 必需 | Windows `cmd /c start` 注入面、agent 链接误导 | `internal/ui/update.go`、`internal/ui/filepreview.go`、新增 `internal/security` |
| WP4 更新器完整性、资源上限与安装 | v1 必需（元数据签名、事务化回滚延后） | 缺失校验和可更新、HTTP/重定向、临时文件、解压炸弹、预发布通道 | `internal/updater/*`、`internal/ui/update.go`、Android `CoveAppUpdater.kt` |
| WP5 发布工作流与签名闭环 | v1 必需（macOS 资产 job、元数据签名延后） | tag 注入、权限过大、签名失败仍发布、密码进日志 | `.github/workflows/release*.yml`、`scripts/package-*` |
| WP6 仓库 setup 脚本与 `.env` 链接 | v1 简化：默认禁用自动执行/链接，手动确认 | 默认执行仓库代码、先泄露 `.env` 再执行 | `internal/config/prefs.go`、`internal/git/git.go`、`internal/ui/runtime.go`、`internal/core/engine.go` |
| WP7 Markdown 远程图片 | v1 简化：禁用自动加载，改为外链/占位 | agent 内容自动访问任意 HTTP(S)/内网/元数据 | `internal/ui/images.go`、`internal/ui/imagecache.go`、`internal/ui/markdown_links.go` |
| WP8 终端剪贴板与转义展示 | v1 必需 | OSC 52/5522 静默写剪贴板、终端超链接边界 | `internal/ui/app.go`、`third_party/mygo/plugins/terminal` 使用点 |
| WP9 Git 参数与分支引用加固 | v1 必需 | `git push` 选项/refspec 注入、持久化状态中的异常 ref | `internal/git/git.go`、`internal/ui/remote_bridge.go`、`internal/core/engine.go` |
| WP10 配置/会话/日志数据保护 | v1 基础 | 明文历史含凭证、Git/setup 错误泄露、权限与大小限制 | `internal/config/prefs.go`、`internal/git/git.go`、新增 `internal/security/redact` |
| WP11 集成、CI 门禁与动态验证 | v1 必需 | 防止修复回归、验证基础平台差异 | 测试、脚本、发布前检查 |

首版工程估算 **25–34 人日**（实现、测试、基础迁移和验证），计风险缓冲约 **30–44 人日**；单人约 **5–8 周**，两名工程师并行约 **3–5 个自然周**。详细拆分见 13.4/13.5。

---

## 1. 威胁模型与安全不变量

### 1.1 信任边界

| 输入/主体 | 信任级别 | 说明 |
| --- | --- | --- |
| Cove 自身二进制、内置公钥、用户明确点击/确认 | 可信 | 安全决策的根 |
| 仓库内容、`setup.sh`、Git hooks、分支名、持久化 JSON | 半可信 | 可能来自克隆的恶意仓库或被篡改的本地状态；执行前必须校验/授权 |
| Agent CLI 输出、ACP 工具输入、Markdown、模型生成的 URL/路径 | 半可信 | 可能诱导用户或触发本地副作用；展示和执行前按不可信处理 |
| 网络响应、GitHub Release 元数据、压缩包内容 | 不可信 | 必须经由 TLS、摘要/签名、大小与路径校验 |
| 本机其他进程、可访问 loopback 的网页、手机/远程客户端 | 不可信调用方 | 端口可被本机进程访问；配对设备仍需输入校验，但配对本身是用户授权边界 |

### 1.2 必须保持的安全不变量

1. **Loopback 不是鉴权。** 任何会改变线程状态、创建审批或返回授权决定的 HTTP 请求，必须携带绑定到具体运行/线程的高熵 capability，并校验来源头、方法和 Content-Type。
2. **审批只针对权威输入。** 用户看到的结构化输入必须与后端实际执行的工具调用同源；字段冲突、解析失败或无法展示关键输入时默认拒绝。
3. **不可信文本不进入命令解释器。** URL、分支名、提交信息、路径、脚本路径等不得拼接进 shell/cmd/PowerShell 源码；确需执行仓库脚本时只走显式授权通道。
4. **先验证后执行。** 更新包先验证摘要与资源上限再解压，先解压到私有暂存目录并校验路径再替换；缺少校验材料、校验失败或策略不允许时失败关闭。
5. **不可信内容不自动产生本机副作用。** 远程图片、外部程序打开、剪贴板写入、私网访问默认拒绝或需要显式用户动作。
6. **秘密不落盘、不进日志。** Hook token、认证头、URL userinfo、常见 token 模式、敏感环境值和私钥块在持久化与错误展示前脱敏；token 不进入 `SavedAgentRun.Request`。

### 1.3 非目标

- 不在首期实现会话历史的端到端加密或跨平台系统 Keychain/DPAPI 集成；首期通过文件权限、脱敏、关闭保存和清理历史降低暴露面。
- 不沙箱化用户主动运行的 Agent CLI 或终端进程；本方案限制 Cove 自身发起的隐式执行和跨边界副作用。
- 不改变已配对移动端的身份认证协议；远程桥接复用同一套 Hook capability 与参数校验。
- 不引入 CGO、WebView、Node/Bun 或新的运行时依赖；新增安全工具保持纯 Go。

---

## 2. 共享安全原语

避免在各工作包重复实现安全判断，新增小而稳定的纯 Go 包：

```text
internal/security/
  redact.go      # Secret/PII 脱敏、安全展示文本清洗（首版）
  urls.go        # Web/mailto URL 校验、scheme/控制字符/userinfo 策略（首版）
  path.go        # 安全 Join、符号链接边界、私有目录/文件打开辅助（首版）
  netpolicy.go   # 公网 HTTPS 解析、拨号 IP 校验、重定向策略（v2 预留，首版不引入）
```

约束：

- 不依赖 `internal/ui`、`internal/components` 或领域模型；只依赖标准库与 `golang.org/x/*`。
- `internal/security` 只提供策略结果，不直接启动进程或修改 UI；调用方负责展示确认与状态迁移。
- 所有策略函数接受可注入的解析器/时钟/测试开关，生产默认 fail closed；HTTP 测试使用 `httptest` 和显式测试 transport，不放宽生产策略。

### 2.1 统一错误语义

为可预期拒绝定义稳定错误类型，便于 UI 显示和测试断言：

```go
var (
    ErrUnauthorized = errors.New("unauthorized")
    ErrForbidden    = errors.New("forbidden origin or host")
    ErrInvalidInput = errors.New("invalid input")
    ErrTooLarge     = errors.New("payload too large")
    ErrUnsupported  = errors.New("unsupported protocol or channel")
)
```

HTTP 层映射：`ErrUnauthorized -> 401`、`ErrForbidden -> 403`、`ErrInvalidInput -> 400`、`ErrTooLarge -> 413`、`ErrUnsupported -> 400/415`。任何错误路径都不得返回 `approve`。

---

## 3. WP1：Hook capability 与严格协议

### 3.1 现状与目标

现状：`StartHookServer` 只监听 `127.0.0.1`；`/hook/{threadID}` 无 token 鉴权；`ThreadURL` 只包含 thread ID；`?tui=` 仅用于停止事件匹配；未知 thread 在 `internal/ui/runtime.go:2449-2451` 回退到 `activeThread()`；JSON 解码错误被忽略且默认事件变成 `Notification`，非阻塞路径统一返回 `approve`。阻塞请求无服务端 expiry 和并发上限。

目标：把 Hook 端点改成**每次运行签发的 capability 路由**，默认拒绝旧匿名端点，协议解析与审批状态机同源。

### 3.2 数据模型与接口

在 `internal/agent/hook.go` 引入：

```go
type HookGrant struct {
    ID          string    // 随机 route ID，仅用于 URL 路径
    ThreadID    string
    RunID       string
    TokenHash   [32]byte  // 只保存 SHA-256(token)，比较使用 subtle.ConstantTimeCompare
    ExpiresAt   time.Time
    MaxPending  int
}

type HookEndpoint struct {
    URL   string
    Token string `json:"-"`
}

type HookServer struct {
    // 现有 listener/srv/onHook 保留
    mu       sync.Mutex
    grants   map[string]*HookGrant      // key: grant.ID
    pending  map[string]*pendingApproval
    maxPending int
    approvalTTL time.Duration
}
```

公开方法：

```go
func (s *HookServer) Issue(threadID, runID string, ttl time.Duration) (HookEndpoint, error)
func (s *HookServer) Revoke(runID string)
func (s *HookServer) RevokeThread(threadID string)
func (s *HookServer) ResolveApproval(approvalID string, approved bool) bool
```

实现要点：

- `Issue` 使用 `crypto/rand` 生成 32 字节 token 和 16 字节 route ID；只把 token 返回给调用方，服务端保存哈希。
- URL 为 `http://127.0.0.1:<port>/hook/<routeID>`；不含 thread ID、session token 或秘密查询参数。`threadID` 只由服务端通过 route 查表得到。
- `threadID` 必须来自服务端创建线程时的真实 ID，不接受请求体自报；`RevokeThread` 在 tab 关闭、run 结束、线程删除时调用。
- `RunRequest` 增加 `HookToken string`，在 JSON/日志/持久化中标记 `json:"-"`；`internal/core/journal.go:newJournalRun` 在序列化前显式清空 `HookURL`/`HookToken`，并新增测试断言 journal JSON 不含 token/URL。`internal/agent/cli.go` 同时注入：
  - `COVE_HOOK_URL=<endpoint.URL>`
  - `COVE_HOOK_TOKEN=<endpoint.Token>`
  - `COVE_THREAD_ID=<threadID>`（保持现状）
- `internal/agent/wsl.go` 的 `WSLENV` 列表增加 `COVE_HOOK_TOKEN`；`internal/agent/doubao.go` 的过滤列表同步增加；TUI 长驻终端不再通过 `?tui=<sessionToken>` 传 token，改为每次启动/续跑时签发并注入环境。
- 所有调用点由 `ThreadURL(id)` 改为 `Issue(threadID, runID, ttl)`：`internal/ui/runtime.go`、`internal/core/engine.go`、`internal/ui/bots_runner.go`、`internal/remote/desktop_runs.go`、`internal/remote/resident.go`。`ResolveApproval` 的 pending 项额外记录 `grantID`、`threadID`、`runID`、`canonicalDigest`，防止跨 run 误批。

### 3.3 请求校验顺序

`handleHook` 按以下顺序执行，任一步失败立即返回且不调用 `onHook`：

1. 方法只允许 `POST`，否则 405。
2. 路由 ID 必须存在且未过期、未撤销；从 grant 得到权威 `threadID/runID`，否则 401/404。
3. 校验 `Host` 精确等于监听器的 loopback `host:port`；存在 `Origin` 时只允许本地同源（无 Origin 的 CLI 请求通过）；存在 `Sec-Fetch-Site` 时拒绝 `cross-site`；否则 403。
4. 校验 `Content-Type` 为 `application/json`（允许带 `; charset=utf-8`）；授权头使用 `Authorization: Bearer <token>` 或固定头 `X-Cove-Hook-Token: <token>`，常量时间比较并绑定 grant 哈希；失败 401。
5. 请求体 `http.MaxBytesReader` 上限 1 MiB；读取设置 deadline（响应控制器设置读 deadline，默认 10 秒）；超限/超时分别返回 413/408。
6. 严格 JSON 解码：使用 `json.Decoder` 检查尾随 token；事件名只接受 `PreToolUse`、`Notification`、`Stop`；缺失事件名返回 400，不再默认成 `Notification`。
7. 对 `PreToolUse`：要求 `tool_name` 与 `tool_input` 对象；命令从 `tool_input.command`（兼容各 provider 的规范字段）解析。若同时存在顶层 `command` 且与 `tool_input.command` 不一致，返回 400，绝不选择其中较安全的一个。`Notification/Stop` 不使用审批字段。
8. 非阻塞事件只返回 `{"accepted":true}`，不返回 `approve`，不创建审批；阻塞仅当 `PreToolUse` + `wait=1`，否则 400。

### 3.4 审批状态机、超时与并发上限

`pendingApproval` 设计为：

```go
type pendingApproval struct {
    ID        string
    GrantID   string
    ThreadID  string
    RunID     string
    ToolName  string
    InputJSON json.RawMessage
    Digest    string // SHA-256(canonical JSON)
    decision  chan bool // buffered size 1，由 once 关闭/写入
    timer     *time.Timer
}
```

- 默认审批 TTL 5 分钟；全局最大 pending 64，单 grant 最大 pending 2。达到上限返回 429，不创建 UI 项。
- 超时、客户端断开、`Revoke`、`Close` 都走同一 `finishPending(id, deny)`：只执行一次，移除 pending，向等待方返回 deny；同时向 UI 回调发出 `ApprovalExpired` 事件，卡片状态变为 `ApprovalExpired`，不可再审批。
- `ResolveApproval` 只允许从 UI 通过内存 `approvalID` 调用；`HookServer` 不接受外部 HTTP 的“批准”端点。请求上下文取消时清理 pending，但保留 UI 卡片为过期/取消。
- `Close` 不再直接关闭可能被并发发送的 channel；用 `sync.Once`/受锁的结果发送函数，避免 send-on-closed-channel。
- HTTP server 保留 `ReadHeaderTimeout: 5s`，增加 `ReadTimeout`/per-request read deadline；写响应超时通过 `ResponseController.SetWriteDeadline` 处理。阻塞审批请求的 HTTP 读取在审批前已经完成，不因审批等待被读超时误杀。

### 3.5 兼容迁移

- `internal/ui/settings.go:claudeHookSnippet` 更新为带 token 的请求示例：`-H "X-Cove-Hook-Token: $COVE_HOOK_TOKEN"`，并显示“请重新复制 Hook 配置”的提示。截图/文档中的旧 snippet 同步更新。
- 旧配置缺少 token 时返回 401；不提供默认匿名降级。UI 在收到 401 或启动检测到旧 snippet 时显示一次性迁移提示；用户重新复制 snippet 后恢复。
- 首版不提供匿名兼容模式或开发者 bypass 环境变量；缺少 token 的请求一律拒绝，确保生产默认不存在降级通道。

### 3.6 测试与验收

- `internal/agent` 合成 `httptest`/临时 listener 测试：
  - 无 token、错误 token、过期/撤销 grant、未知 route、错误 Host/Origin/Sec-Fetch-Site/Content-Type、GET 请求均拒绝，`onHook` 调用次数为 0。
  - 畸形 JSON、尾随 JSON、超 1 MiB、缺失事件名、未知事件、`tool_input.command` 与顶层 `command` 冲突均不返回 `approve`，不进入 pending。
  - 正常 `PreToolUse?wait=1` 在批准/拒绝/超时/客户端断开/`RevokeThread`/`Close` 下只完成一次；无 goroutine/channel 泄漏。
  - 并发超过上限返回 429；pending 表在超时后清空。
  - 用 `go test -race` 跑并发批准/取消/关闭。
- 调用点测试：`internal/ui`、`internal/core`、`internal/remote` 的 Hook URL 均由 `Issue` 产生，`SavedAgentRun.Request` 序列化结果不含 `COVE_HOOK_TOKEN`、token 或 hook URL。

**验收条件：** 未经授权的本机请求无法创建、修改或批准任何线程状态；任何畸形 Hook 请求都不会得到 approve；阻塞请求有界并可被撤销。

---

## 4. WP2：审批完整性与 Bot 自动审批

### 4.1 Bot 自动审批：首版删除字符串启发式

现状：`internal/ui/bots_runner.go:46-82` 的 `isSafeBotCommandString` 靠前缀和黑名单判断，漏掉单个 `&`、PowerShell/cmd 差异、进程替换和 shell 扩展；`handleBotHookPreToolUse` 在无人值守时用 `ev.Command` 直接自动批准。

首版设计：

1. 删除 `isSafeBotCommandString`、`isSafeBotCLICommand` 的自动放行用途；`handleBotHookPreToolUse` 的无人值守分支只保留 `bots.AutoAllowsApprovals(permissionMode, provider, mode)` 这一显式权限模式判定。其他情况立即 `resolveHook(false)`，记录一条 Bot 审计事件（工具名、截断命令摘要、拒绝原因）。
2. `AutoAllowsApprovals` 只由 Bot 配置的用户显式选择触发，不允许由 Hook 请求体或 agent 输出修改 `b.PermissionMode`；远程/Bot API 更新权限模式时做枚举白名单并记录设置变更。
3. 结构化 `cove_bot_manage` 管理工具不进入首版；无人值守 Bot 首版只能使用显式 permission mode，否则涉及审批的工具调用失败关闭。后续版本再提供结构化工具恢复自助管理能力。
4. 测试覆盖 shell 控制运算符矩阵（`&`、`&&`、`||`、`;`、`|`、换行、重定向、反引号、`$()`、`${}`、通配符、以 `-` 开头参数、Windows 元字符），只验证“没有任何自动放行路径”，不把可执行 payload 写进仓库。

### 4.2 审批输入 canonicalization 与完整性

现状：`buildACPApprovalEvent` 只提取 command/path，原始输入摘要仅在 `len(params)==1` 时出现；`runtime.go` 的 Hook 审批只展示 `ev.Command`；用户看到的是摘要而非后端实际输入。

首版设计：

- 扩展 `agent.Event` 的审批相关字段（保持旧字段兼容）：

```go
type Event struct {
    // 现有字段保留
    ToolName      string
    ToolInput     json.RawMessage // 权威工具输入，原样保留
    InputDigest   string          // SHA-256(canonical JSON)，用于状态绑定
    WorktreePath  string
    Provider      string
}
```

- 在 `agent` 侧统一生成 canonical digest：按 JSON 对象键排序后序列化（`encoding/json` 对 map 键排序；保留数组顺序），对最终字节做 SHA-256；`ApprovalID`、`InputDigest`、`ThreadID` 在 `EventApproval` 中一起传递。UI 只在 `ap.Digest == pending.Digest` 时允许提交决定；HookServer 同样保存 digest，`ResolveApproval` 拒绝不匹配或过期的 ID。
- `buildACPApprovalEvent` 保留完整 `ToolInput`，无论是否提取到 path/command；对文件修改类工具尽量复用现有 diff 生成器生成预览，解析失败时保留原始 JSON 并标注 `Unparsed`（首版不做 provider 专用完整 diff 解析器）。
- Hook 审批从 `hookPayload.ToolInput` 生成同样的 `ToolInput`/`Digest`；顶层 `command` 仅作为兼容展示字段，且必须与嵌套字段一致。

### 4.3 审批卡片展示规则

修改 `internal/ui/chat.go` 的 `renderApprovalCard` / `renderApprovalDetail`（以及 `internal/agent/acp.go` 的 headline 生成）：

1. **必须展示的字段：** 工具名、工作目录、目标路径、完整命令、文件内容/参数 JSON；未知字段不能静默丢弃，展示“其他参数（N 项）”并可展开完整 JSON。
2. **长度策略：** 默认展示有界预览（例如命令行 4 KiB、正文 16 KiB）；超过阈值显示明确的“已截断，查看完整输入”入口。存在必显字段被截断时，Allow 按钮进入二次确认（勾选“我已查看完整输入”），不能直接快速批准。
3. **不可信显示字符：** headline、路径、命令等安全关键文本经 `security.SanitizeDisplay` 处理：转义/替换双向控制符、零宽字符和 C0/C1 控制字符；避免用不可见字符伪装路径或参数。
4. **快捷键：** 删除 `bindApprovalShortcuts` 中无修饰键 Enter 和 Cmd+Enter 的全局批准；只有审批卡片内的“允许”按钮获得焦点时才响应键盘确认，且批准前将卡片滚动到视口并高亮。离屏审批不得被普通 Enter 触发；更新 `internal/ui/app_test.go` 中原本断言“滚出视口仍可快捷键批准”的测试。
5. **状态持久化：** 只持久化脱敏后的 headline/decision，不把 `ToolInput` 原文写入 `SavedApproval`；pending 输入只存在内存，重启后旧审批自动过期/拒绝。

### 4.4 测试与验收

- Bot：无人值守 Bot 收到含各类 shell 控制符的 PreToolUse 时，未显式启用自动权限模式则 `resolveHook(false)` 只执行一次；显式 bypass 模式仍按既有策略放行并记录来源。
- ACP/Hook：构造包含 `path` + `content`、未知字段、超长输入、字段冲突的合成请求，断言 UI 模型包含完整输入或明确截断标记；`Digest` 不一致的审批决定被拒绝。
- UI：离屏 Enter 不批准；卡片聚焦后确认可批准；Light/Dark 渲染检查卡片展开、截断提示和不可见字符转义。

**验收条件：** 任何一个工具审批都只能由用户在看到权威输入（或明确的截断告警与二次确认）后批准；Bot 不再基于命令字符串黑名单自动授权。

---

## 5. WP3：外部 URL 与本地链接打开

### 5.1 URL 策略

在 `internal/security/urls.go` 实现统一策略：

```go
type URLPolicy struct {
    AllowHTTP  bool // 生产默认 false，仅允许 https
    AllowMail  bool // mailto 允许但禁止 CR/LF 和控制字符
    MaxLength  int  // 默认 4096
}

func (p URLPolicy) ValidateWebURL(raw string) (*url.URL, error)
func ValidateLocalPath(raw string) (string, error)
```

规则：

- `http`/`https`/`mailto` 以外一律拒绝；生产不允许 `file:`、`javascript:`、`data:` 通过系统打开器。
- 拒绝包含 CR/LF、NUL、C0/C1 控制字符或首尾空白的输入；拒绝 `user:pass@host` 形式的 URL 凭证；长度上限 4096。
- `mailto:` 仅允许 `mailto:local@domain` 形式并拒绝头部注入字符。
- 本地路径单独校验：`filepath.Abs`、`EvalSymlinks`（存在时）、限制在允许的工作树/用户明确选择的路径内；可执行文件、目录、未知文档类型走确认流程。

### 5.2 外部打开实现

替换 `internal/ui/update.go:351-373` 的 `openExternalURL`：

- 先用 `security.URLPolicy.ValidateWebURL` 校验，再按平台启动，不拼接 shell：
  - macOS：`exec.Command("open", url)`（argv 直传，无 shell）；
  - Linux：`exec.Command("xdg-open", url)`，参数不以 `-` 开头；
  - Windows：使用 `golang.org/x/sys/windows`/`syscall.SyscallN` 调用 `ShellExecuteExW`（或 `ShellExecuteW`），传入 URL 和 `SW_SHOWNORMAL`，**禁止** `cmd /c start`。
- 调用点按信任来源分层：
  - 应用内部固定链接（PR、release 页面、设置说明）仍走 `openExternalURL`；
  - Markdown、agent 输出、远程内容中的链接走 `openUntrustedWebLink`：先显示规范化目标（截断但不隐藏 scheme/host），远程 Markdown 仅允许 `http/https/mailto`；
  - 本地 Markdown 链接走 `openMarkdownLinkFrom`：优先内部文件预览；需要调用系统打开器时，若目标在工作树外、是目录或非文本/图片类型，先弹确认框显示真实绝对路径及“将使用系统关联程序打开”的提示。拒绝 `..` 穿越后的越界目标和符号链接逃逸。
- `internal/ui/markdown_links.go` 的 `remoteMarkdownOptions` 只保留 Web/mailto 分支，不解析本地文件、不读本地图片；所有分支复用 `security.URLPolicy`。
- 统一覆盖终端 OSC 8 超链接、`filepreview.go`、`images.go` 和 `tool_display.go` 的调用点，禁止任何调用点自己构造 `cmd /c` 或 `sh -c`。

### 5.3 测试与验收

- Go 单测覆盖 scheme、控制字符、userinfo、超长 URL、本地路径越界/符号链接；Windows 构建用 `GOOS=windows go test` 保证无 `cmd` 依赖（具体 ShellExecute 行为在隔离 Windows runner 做动态验证）。
- `ui.NewTester` 交互测试：点击带恶意字符的 Markdown URL 不产生 `openURLFunc` 调用（或只收到经清洗的 URL）；本地越界链接先显示确认，未确认不调用打开器。
- 动态验证记录：Windows 10/11 隔离环境点击含 `&`、`|`、`%` 的测试 URL，只启动默认浏览器，不产生额外进程。

**验收条件：** 所有外部程序启动都不经过 shell；来自 agent/远程内容的链接必须通过策略校验，越界本地路径需要用户确认。

---

## 6. WP4：更新器完整性、资源上限与安装

### 6.1 Release 选择与通道

修改 `internal/updater/updater.go` 与 `internal/updater/semver.go`（首版纳入）：

- `parseSemver` 严格遵循 SemVer 2.0.0：三段数字、合法 prerelease 标识符（拒绝空段/非法字符）、build metadata 按 SemVer 语义忽略比较；`CompareVersions` 对 prerelease 次序保持现有规则并补空段/非法输入测试。
- `ghRelease` 已解析 `Draft`、`Prerelease`，`Check` 必须使用：
  - 稳定客户端（当前版本无 prerelease）拒绝 `Draft`、`Prerelease`、tag 中含 `-` 的版本；
  - 预发布客户端只接受同一 `MAJOR.MINOR.PATCH` 且 prerelease 顺序更新的版本；
  - 任何不合法 tag 直接报错或忽略该 release，不把 `UpdateAvailable` 置为 true。
- 预期资产必须唯一匹配（同名多资产视为异常并报错）；校验和资产 `SHA256SUMS.txt` 缺失时 `Check` 仍可显示 release notes，但 `DownloadAndVerify` 必须失败并提示“缺少校验和资产”；`StartUpdateDownload` 在下载前也拒绝缺少 `AssetURL`/`ChecksumURL` 的状态。

### 6.2 强制校验和与解析歧义

- `DownloadAndVerify` 删除 `if expectedSum != ""` 的可选判断：先要求 `ChecksumURL` 非空并成功获取校验和，再下载归档。任何 HTTP 错误、超时、内容为空、无匹配条目均返回错误，不进入 staging。
- `ParseSHA256Sums` 改为唯一精确匹配：
  - 只接受 `64hex + 空白 + 可选 * + 文件名`，拒绝文件名带 `/`、`\`、`..` 或多余的 `fields[2:]`（保留标准 GNU `sha256sum` 输出兼容）；
  - 同一文件名出现多次（无论 digest 是否相同）都拒绝，返回 `ambiguous checksum entry`；
  - 域名策略外的 URL 不下载。
- 新增 `internal/updater/verify.go`（纯 Go）封装 URL 校验与归档验证，供桌面和 Android 逻辑对齐。

### 6.3 URL 与重定向策略

- 生产默认只允许 `https://`；解析 `browser_download_url` 和 `checksum URL` 时校验 scheme，禁止 `http://`、`file://`、空 host、userinfo。
- 在 `http.Client.CheckRedirect` 中逐跳校验：最多 5 跳；只允许 HTTPS；主机必须在预期集合（当前仓库 release 的 `github.com` 资产域及其官方重定向域，例如 `*.githubusercontent.com`，集中定义在 `internal/updater/urlpolicy.go`）；拒绝跨域跳转到其他主机和 HTTPS→HTTP 降级。
- GitHub API `apiBase` 测试可注入 `httptest`；策略对象允许测试 transport 覆盖，但生产默认不可关闭；增加 HTTP 初始 URL、HTTPS→HTTP、跨域、超过 5 跳、非预期域名的回归测试。
- 独立签名的更新元数据（Ed25519 等）延后到后续版本；首版通过强制 SHA-256、HTTPS 和域名限制关闭缺失校验和与降级路径。

### 6.4 下载与暂存资源边界

`internal/updater/download.go` 采用可注入 limits（生产常量，测试用缩小值）：

```go
const (
    maxUpdateDownloadBytes = 1 << 30   // 1 GiB，覆盖当前最大桌面包
    maxUpdateExtractBytes  = 2 << 30   // 2 GiB
    maxUpdateExtractFiles  = 50000
    maxUpdateSingleFile    = 1 << 30
    maxUpdateDuration      = 30 * time.Minute
)
```

- 下载响应同时受 `Content-Length` 与流式计数约束，超过上限立即中止并删除临时文件；无响应总超时时使用空闲读超时（建议 30 秒无数据失败）和整体 context deadline（30 分钟）。
- `internal/ui/update.go` 的 `destDir` 改为私有更新目录：`os.UserCacheDir()/cove/updates` 失败时不再回退系统 `os.TempDir()`，而是返回错误；创建时 `MkdirAll(..., 0o700)` 并校验目录 `Lstat` 非符号链接、属主为当前用户（Unix；Windows 拒绝 Junction/ReparsePoint）。
- 每次下载创建 `os.MkdirTemp(destDir, "dl-*")` 并 `chmod 0700`；归档文件使用 `os.OpenFile(..., O_CREATE|O_EXCL|O_WRONLY, 0o600)` 的随机文件名，写入完成后 `fsync`，不再使用 `asset + ".download"` 固定路径；失败清理临时目录。
- `StageUpdate` 的 `stageDir` 使用私有目录或 `os.MkdirTemp` 并 `0700`；验证 `archivePath` 位于私有目录、没有符号链接替换；解压前后校验资源上限。

### 6.5 解压路径安全与符号链接

- `extractZipPureGo` / `extractTarGz`：
  - `safeJoin` 后再次检查 `filepath.Rel`，拒绝绝对路径、`..`、NUL、Windows 盘符/UNC；目录逐级校验不是符号链接；
  - 纯 Go 解压拒绝/忽略链接条目，创建文件使用 `O_CREATE|O_EXCL`，不跟随已有链接；
  - 统计条目数、单文件大小、总解压字节数，超过 limits 立即失败并清理。
- macOS `ditto` 路径：先使用 `archive/zip` 预检所有条目名、大小和符号链接目标，拒绝逃逸到 `stageDir` 之外或绝对路径链接；允许 bundle 内部相对链接但要求 `EvalSymlinks` 解析后仍在 `stageDir` 内。`ditto` 完成后再次遍历 `stageDir` 验证没有外部符号链接、条目数和解压体积在 limits 内，再交给 `findAppBundle`。预检失败时不使用未经校验的 `ditto` 结果；回退纯 Go 解压也走相同 limits。
- Android `CoveAppUpdater.kt` 下载必须校验 `checksumsUrl` 存在且唯一匹配；设置 APK 大小上限和超时；下载到应用私有目录的随机临时文件；校验完整 SHA-256 后再重命名。增加 Android package signature 校验：通过 `PackageManager.getPackageArchiveInfo` 获取 APK 签名证书，与当前安装应用签名证书比较，不匹配则拒绝安装。

### 6.6 安装与回滚（首版最小范围）

- `ApplyAndRelaunch` 前确认 `staged.NewPath` 仍位于 stage 私有目录内且无越界符号链接；替换前再次验证文件摘要。
- 保留现有替换流程；首版只修正关键错误路径：Windows 备份/回滚 `os.Rename` 失败必须返回错误并保留原程序，不得静默忽略；备份路径使用随机后缀并校验不存在；清理只删除已验证的 stage 路径。
- 事务化跨文件系统交换、健康标记、启动失败自动回滚和 macOS helper 全面重构延后到后续版本；首版继续使用现有基本回滚路径并记录脱敏错误。

### 6.7 测试与验收

- 单元测试（`httptest`/合成归档）：缺失 `SHA256SUMS.txt`、checksum 无匹配/重复、摘要不匹配、HTTP 初始 URL、重定向降级/跨域/超限、超过下载上限、慢读超时、ZIP/TAR 路径穿越、符号链接逃逸、解压条目/体积超限、固定临时路径不存在。
- `VerifyReleaseArchive` 对合法包通过，对篡改包、缺文件、额外超大文件拒绝；测试环境使用临时目录并设置 `0700` 断言。
- 安装层测试：Windows 备份重命名失败不替换；macOS 预检失败不调用 `ditto`；清理不会删除目标目录。
- Android Kotlin 测试：缺失/重复校验和、摘要不匹配、超长响应、签名证书不匹配、下载临时文件清理。
- 基础动态验证：macOS 用合成 `Cove.app` ZIP 验证 `ditto` 预检与路径限制；Windows 在隔离 VM 验证基础替换。

**验收条件：** 任何缺少有效校验和、策略外 URL、超限归档或越界路径的更新都不会进入 `UpdateReady` 或替换安装文件；校验和必须在解压/安装前完成。

---

## 7. WP5：发布工作流与签名闭环

### 7.1 tag 解析与注入防护

覆盖 `.github/workflows/release.yml`、`.github/workflows/release-mobile.yml`：

- 新增 `scripts/validate-release-tag.sh`（或 Go 小工具，纯 POSIX shell）统一校验：
  - 桌面：`^v[0-9]+\.[0-9]+\.[0-9]+(-(alpha|beta|rc)\.[0-9]+)?$`；
  - 移动：按 `ios-`/`android-`/`mobile-` 前缀后接相同严格 SemVer；
  - 长度 <= 80、仅 ASCII 字母数字 `.-`；拒绝 shell/PowerShell 元字符、换行、空值。
- 所有 `${{ ... }}` 表达式只通过 `env:` 传给脚本，在 `run:` 中引用环境变量：

```yaml
env:
  RELEASE_TAG: ${{ github.event_name == 'workflow_dispatch' && inputs.tag || github.ref_name }}
run: |
  ./scripts/validate-release-tag.sh "$RELEASE_TAG"
```

后续打包步骤通过 `env` 使用已验证的 tag，禁止 `./scripts/package-ios.sh "${{ needs.plan.outputs.tag }}" dist` 这类在 shell 源码中直接展开的写法；PowerShell 使用 `-Version $env:RELEASE_TAG`，不得用 `${{ }}` 插值。

- 将 tag 校验放到任何凭证/签名步骤之前；校验失败立即退出。增加本地脚本测试，输入含 `&`、`|`、`$()`、反引号、分号、换行、空格的合成值均非零退出，不执行后续命令。

### 7.2 权限与密钥最小化

- 根级 `permissions: contents: read`；只有最终发布 job 声明 `contents: write`，构建 job 不继承发布写权限。
- 签名凭证只注入真正调用签名工具的步骤；发布 job 不接收 Windows PFX 密码、Android keystore、iOS 证书等构建秘密。若 GitHub 环境支持，给发布 job 配置 required reviewers/environment protection。
- `scripts/package-windows.ps1` 的 `Invoke-Checked` 不再把整个 `$Arguments` 拼进异常：定义 `Get-RedactedArgs`，对 `/p` 后值统一替换为 `<redacted>`；错误只展示文件路径、脱敏参数和退出码。检查既有 CI 日志是否已泄露并更换对应凭证。
- 命令行迁移到证书存储或签名服务属于后续加固；首版先完成日志脱敏与密钥最小化。

### 7.3 签名与资产完整性 fail closed

- 打包脚本增加 CI 模式（如 `RELEASE_REQUIRE_SIGNING=1` 或 PowerShell `-RequireSigning`）：正式发布缺少预期证书、签名工具或签名验证失败时直接失败；开发/本地构建才允许 ad-hoc/unsigned 产物，并明确命名，不进入可更新资产。
- 发布前验证步骤（首版覆盖实际构建并发布的产物）：
  - Windows：`signtool verify /pa`；检查更新 ZIP 中 `Cove.exe` 已签名。
  - Android：`apksigner verify --verbose --print-certs`，确认非 debug 证书且与上次发布一致。
  - macOS：首版不新增 macOS 发布 job；若流程产出 macOS 产物，则执行 `codesign --verify --deep --strict` 和 notarization 检查；补齐 `Cove-<tag>-macos-<arch>.zip` 自动构建作为独立发布运维任务，不阻塞首版客户端 fail-closed 修复。
  - 生成 `SHA256SUMS.txt` 必须发生在所有最终产物确定之后，并在发布 job 再次核对本次发布产物与唯一校验和均存在。
- 更新元数据独立签名（Ed25519 `manifest.ed25519` + 客户端固定公钥）延后到后续版本；首版先保证缺少签名或校验失败时不发布可更新资产。

### 7.4 测试与验收

- 新增 `scripts/validate-release-tag_test.go` 或 shell 测试，覆盖合法/非法 tag 与注入字符。
- 工作流静态检查：搜索 `.github/workflows/*.yml` 中 `run:` 内直接出现的 `${{`，全部改为 `env:`；发布 job 权限单独验证。
- 在 PR 的 synthetic 构建中模拟缺少签名凭证：CI 必须失败，不能产出可更新 ZIP/APK；开发构建通过并带明确 dev 标识。
- 发布前 dry-run 列出本次发布产物矩阵并校验产物与 `SHA256SUMS.txt` 齐全；macOS 资产自动化单独跟踪。

**验收条件：** 任何有权限触发人工发布的主体都不能通过 tag 值在运行器执行额外命令；首版发布的产物必须通过签名校验，缺少签名或校验和时发布会失败。

---

## 8. WP6：仓库 setup 脚本与 `.env` 链接（首版简化）

### 8.1 首版策略：停止自动执行与自动链接

修改 `internal/config/prefs.go`：

- 保留旧字段 `RunSetupScript` 的反序列化兼容，但首版不再让它驱动自动执行。`DefaultPreferences` 中设为 `false`；加载旧 JSON 时：
  - `run_setup_script: true` -> 迁移为 `false`，记录一次性迁移提示“自动执行已改为手动确认”；
  - `run_setup_script: false` -> 保持 `false`；
  - 保存时写回 `false`（或移除该字段的写入）。
- 首版不新增 `SetupScriptMode`/`TrustedSetupScripts` 配置与信任版本管理 UI；这些进入后续版本（见 13.6）。
- 设置页文案调整为“创建 worktree 后不自动运行 setup 脚本；可在确认后手动运行”。所有 8 个 locale 同步更新。

### 8.2 拆分 worktree 创建与脚本执行

1. `git.CreateWorktree` 移除 `runSetup` 参数：只做 Git 工作树创建，不读取/执行脚本、不创建 `.env`/`.env.local` 链接。
2. 新增 `internal/workspace/setup.go`（首版最小实现）：

```go
type SetupScript struct {
    RepoPath     string
    WorktreePath string
    RelPath      string // .cove/setup.sh / .orca/setup.sh / setup.sh 中首个存在者
    AbsPath      string
    Preview      string // 前 N 行，仅用于确认展示
}
func InspectSetupScript(repoRoot, worktreePath string) (*SetupScript, error)
func RunSetupScript(ctx context.Context, script SetupScript) (string, error)
```

3. 桌面端仅在用户显式点击“运行 setup 脚本”后调用 `InspectSetupScript` 并弹出确认框，展示 worktree 路径、脚本相对/绝对路径、脚本前 N 行预览；确认后才调用 `RunSetupScript`。`RunSetupScript` 固定 cwd 为 worktree，使用 `process.ShellScript` 执行该已确认脚本，设置 2 分钟超时和进程组终止；拒绝脚本位于 worktree 外或为符号链接逃逸；输出经 WP10 脱敏后写入日志。
4. 首版移除自动 `.env`/`.env.local` 链接。需要环境文件的用户可手动复制/自行运行命令；后续版本再提供独立授权和信任版本管理。
5. 无头 `cove-serve`、远程桥接和无人值守 Bot 没有交互确认，首版一律跳过 setup 脚本，并在线程/事件中记录 `setup_skipped` 原因。

### 8.3 入口接线

- `internal/ui/runtime.go`、`internal/ui/remote_bridge.go`、`internal/core/engine.go`、`internal/ui/bots.go` 删除向 `git.CreateWorktree` 传递 `runSetup` 的路径。
- 在桌面 UI 的 worktree 操作入口提供手动“运行 setup 脚本”操作（可放在线程菜单/设置提示中）；其他入口不暴露自动执行。
- `internal/ui/settings.go` 更新设置说明和搜索关键词；新增确认弹窗文案、迁移提示文案，同步 8 个 locale。

### 8.4 测试与验收

- 配置迁移：旧 `run_setup_script:true` 加载后为禁用且不自动运行；`false` 保持禁用；默认值为禁用；JSON 往返不引入信任字段。
- 合成仓库（临时 git repo + 无害 setup 脚本写入 marker）：创建 worktree 后 marker 不存在、`.env`/`.env.local` 不被链接；手动确认后 marker 存在；取消不执行；无头/远程/Bot 路径不执行。
- 安全边界：脚本位于 worktree 外或通过符号链接逃逸时 `InspectSetupScript`/`RunSetupScript` 拒绝；确认弹窗展示脚本路径与预览。
- UI 测试：设置说明、迁移提示、确认弹窗在 Light/Dark 下渲染正常。

**验收条件：** 首版中未经用户显式确认，Cove 不执行任何仓库提供的脚本，也不自动向 worktree 暴露主仓库 `.env`；旧偏好不会恢复自动执行。

### 8.5 后续版本（v2）保留设计

`SetupScriptMode`（deny/prompt/trusted）、`TrustedSetupScripts` 内容摘要绑定与撤销 UI、`.env` 独立授权链接 UI，均作为后续增强；启用前不得自动执行脚本或自动链接环境文件。

---

## 9. WP7：Markdown 远程图片（首版简化）

### 9.1 首版策略：完全不自动加载远程图片

现状：`internal/ui/images.go:loadMarkdownImageAt` 对非本地图片调用 `readRemoteImage`，`client.Get` 直接访问任意 `http/https` URL；`imagecache.go` 会自动触发加载。agent/远程消息中嵌入的图片可在无需点击的情况下探测内网或访问云元数据地址。

首版设计：

- 取消 agent/远程消息中非本地图片的自动加载路径：
  - `renderMarkdownImageRow` 和图片缓存发现阶段不为 `http://`、`https://`、`data:image/` 发起网络请求或解码；
  - 渲染占位卡片：显示来源 host（远程 URL）或“内嵌图片未加载”（data URI）、Markdown alt 文本及操作按钮；
  - 点击“在浏览器打开”仅对 `http/https` 调用 WP3 的 `openUntrustedWebLink`，由用户主动离开应用打开；`data:` 不交给系统打开器，仅提供复制文本提示。
- 本地文件图片（工作树内、已存在且为支持的图片类型）保持现有加载行为；本地工作树边界校验继续生效。
- `readRemoteImage` 和 `imagecache` 不再由渲染路径调用；保留代码但首版不可达，避免删除导致后续 v2 回退成本。
- 远程工作区消息与本地 agent 消息使用同一策略：不可信内容不自动产生网络请求。

### 9.2 测试与验收

- UI 测试：agent 消息包含 `http://`、`https://`、`data:image/` 图片时，渲染和滚动不触发任何网络 client 调用（合成 counter 为 0），不产生解码大对象；显示占位与链接。
- 点击测试：HTTP(S) 占位链接经 `openUntrustedWebLink` 走 URL 策略；确认 `data:` 不会调用系统打开器。
- 本地图片回归：工作树内合法图片仍加载，越界路径仍被拒绝。
- Light/Dark 占位卡片渲染检查。

**验收条件：** 首版中不可信消息里的远程/内嵌图片不会自动发起网络请求或解码；用户主动点击远程链接时仍受 WP3 URL 策略约束。

### 9.3 后续版本（v2）保留设计

`RemoteImageAsk` 内联加载、`internal/security/netpolicy.go` 的公网 HTTPS/DNS 重绑定/私网拦截、重定向校验、远程图片缓存与按来源授权，均延后到后续版本；实现前保持首版“不自动加载”。

---

## 10. WP8：终端剪贴板与转义展示（首版）

### 10.1 剪贴板默认拒绝

现状：`internal/ui/app.go` 的 `defaultOpenTerminal` 与 `defaultOpenAgentTerminal` 未设置 `NoClipboardWrite`；`third_party/mygo/plugins/terminal/terminal.go:165-168,640-649` 表明默认允许程序通过 OSC 52/5522 写剪贴板。

首版设计：

- 在 `defaultOpenTerminal` 与 `defaultOpenAgentTerminal` 的 `terminal.Options` 中设置 `NoClipboardWrite: true`。
- 抽取 `terminalOptionsFor(dir, env, command)`（或等价 helper）统一构造选项，避免新增终端入口遗漏；无头测试直接断言选项值，不创建真实 PTY。
- 首版不新增用户开关；后续版本再评估逐次确认或显式 opt-in 配置。
- 保持 `ClipboardRead` 为默认拒绝（MyGo 默认 `ClipboardDeny`）。

### 10.2 终端超链接与控制序列边界

- 终端 OSC 8 超链接点击走 WP3 的 `openUntrustedWebLink`/`security.URLPolicy`；若有 `OpenURL` 回调，注入统一策略函数并在回调中展示规范化目标。
- `TerminalLogs` 仍通过 `ui.Text` 展示，不把不可信字符串当富文本/终端序列执行。
- 安全关键 UI（审批卡片、路径、命令、错误提示）统一 `security.SanitizeDisplay` 处理 C0/C1 与 bidi 控制符；终端视图自身保留真实 ANSI 渲染，剪贴板写入已默认禁止。

### 10.3 测试与验收

- 单元测试：构造两个终端入口的 options，断言 `NoClipboardWrite == true`。
- `ui.NewTester` 测试：终端不创建真实 PTY；点击终端 OSC 8 链接经过 URL 策略；剪贴板写入回调不进入系统剪贴板。
- 代码扫描：`rg "terminal.New\("` 仅允许通过统一 helper 构造。

**验收条件：** 默认配置下任何终端/agent 进程都不能写入或读取系统剪贴板；终端超链接不能绕过统一 URL 策略。

---

## 11. WP9：Git 参数与分支引用加固

### 11.1 分支名校验

现状：`internal/git/git.go:CommitWithPushStatus` 将 `branch` 直接传入 `git push --porcelain -u origin <branch>`；分支可来自持久化线程状态、远程桥接或 Bot 状态。`CreateWorktree` 也直接使用分支参数。

设计：

- 新增 `internal/git/refs.go`：

```go
func ValidateBranchName(ctx context.Context, repoRoot, branch string) error
```

先做快速 Go 校验：非空、长度不超过 255、无 NUL/控制字符、首字符非 `-`、无空格、不含 `~`、`^`、`:`、`?`、`*`、`[` 或反斜杠，无 `..`、`@{`、末尾 `.`/`.lock`、不以 `refs/` 开头等；再以隔离的 argv 调用 `git check-ref-format --branch <branch>` 作为权威校验。若目标 Git 版本参数兼容性不足，使用 `git check-ref-format refs/heads/<branch>` 并严格校验。

- 所有入口在进入 Git 命令前校验并返回可读错误：`CreateWorktree`、`CommitWithPushStatus`、`RemoveWorktree`（如涉及 branch）、`internal/ui/runtime.go`、`internal/ui/remote_bridge.go`、`internal/core/engine.go`、`internal/remote/bots_api.go`。线程加载时不信任持久化 `Branch`，显示为无效并阻止相关操作。
- `CommitWithPushStatus` 改为构造完整引用并隔离选项：

```go
refspec := "refs/heads/" + branch + ":refs/heads/" + branch
runGit(ctx, wt, "push", "--porcelain", "-u", "--", "origin", refspec)
```

若目标 Git 版本对 `--` 位置有差异，先用矩阵测试验证；至少确保 branch 已通过 `check-ref-format` 且不是选项，refspec 只指向 `refs/heads/`。提交信息继续以独立 `-m` argv 传递，避免 shell。

- `CreateWorktree` 的 `worktreePath` 继续要求绝对路径并做 `filepath.Clean`/父目录检查；不把用户输入拼入 shell 字符串。Git hooks 属于仓库信任范围，不在本工作包内禁用，但 setup/Git 错误日志按 WP10 脱敏。

### 11.2 测试与验收

- 合成临时仓库测试：合法分支名（含 `/`、`-` 中间字符）通过；前导 `-`、`..`、`@{`、空格、`:`、`~`、`^`、`?`、`*`、`[`、反斜杠、控制字符、`.lock` 后缀被拒绝；`commit` 与 `push` 在拒绝时不会调用 git（使用可注入 runner 计数）。
- 远程桥接/Bot API 测试：伪造线程 `Branch` 为选项样式时返回 `ErrInvalidInput`，不执行 `git push`。
- 回归：正常 push 到 origin 仍识别更新标记 `"refs/heads/<branch>:refs/heads/<branch>"`。

**验收条件：** Git 分支参数无法被解释为选项或额外 refspec；所有来自持久化或远程状态的分支在使用前经过同一权威校验。

---

## 12. WP10：配置、会话历史与日志数据保护（首版基础）

### 12.1 高置信度脱敏

新增 `internal/security/redact.go`（首版只做高置信度、可测试模式）：

```go
func SecretText(s string) string      // 高置信度秘密脱敏
func SecretValue(s string) string     // 环境变量/命令行赋值脱敏
func DisplayPath(path, worktree string) string // 优先相对路径，替换 home 为 ~
func SanitizeDisplay(s string) string // 审批卡片/标签的控制符清洗
```

首版规则：URL userinfo、`Authorization: Bearer ...`/`X-Api-Key`/`Cookie`、常见 token 前缀（GitHub PAT、AWS AKIA、`sk-`/`sk-ant-`、Slack token）、PEM 私钥块、敏感环境变量赋值；避免对普通代码使用泛化正则。远端事件/日志离开主机前也应用相同脱敏。

应用点：

- `internal/config.Save` / `SaveThreadMessages`：对持久化副本递归脱敏 `SavedMessage.Text`、`ReasoningSteps`、`Tools[].Command/Target/Detail`、`Approvals`、`Queue`；内存当前会话保留原文，重新加载后为脱敏内容。
- `internal/git` 错误返回、setup 输出、`internal/ui/runtime.go`/`internal/core/engine.go` 写入日志或事件前调用统一脱敏；toast 展示脱敏摘要。
- 新增 `persist_history` 偏好（默认保持现有行为）与“清除已保存历史”入口；关闭后不再保存会话消息（仍保存必要的线程元数据）。

### 12.2 文件权限、原子写与加载上限

修改 `internal/config/prefs.go`：

- 配置目录与 `threads/` 使用 `0700`，配置/线程/临时文件使用 `0600`；`writeFileAtomic` 同目录 `os.CreateTemp`，写入后 `f.Sync()`、关闭、`os.Rename`；目录 `Sync` 作为 best-effort。
- 加载前限制大小：`preferences.json` 8 MiB、单线程 JSON 64 MiB；读取使用 `io.LimitReader` 二次保护；超限返回错误并保留原文件。
- 解析失败时保留损坏文件并返回可读错误，不覆盖原文件；缺失文件才返回默认值。线程 ID 继续拒绝分隔符/穿越。
- 配置目录/临时文件路径做 `Lstat` 检查，拒绝符号链接替换（`COVE_PREFS_PATH` 用户显式指定路径按其最终路径处理）。

### 12.3 测试与验收

- 单元测试：脱敏模式表（URL userinfo、Authorization、常见 token、PEM、环境赋值、误报样例）；`Save` 后读回历史不含测试秘密；当前内存会话不被破坏。
- 权限/上限测试（Unix）：新建目录 `0700`、文件 `0600`；临时文件 rename 后权限保持；损坏 JSON 不被覆盖；超限文件被拒绝且原文件保留。
- 配置测试：`persist_history` 关闭后不写消息、清除历史入口有效；8 个 locale 文案同步。
- 写入失败测试：注入 rename/写失败后清理临时文件。

**验收条件：** 新生成的配置/会话文件仅当前用户可读；高置信度凭证不会出现在持久化历史和错误日志；超限/损坏配置不会耗尽内存或静默覆盖。

### 12.4 后续版本（v2）保留设计

更全面的秘密模式覆盖、会话/历史本地加密、跨平台 Keychain/DPAPI 集成、目录 fsync 强一致性和更细的脱敏策略报告延后到后续版本。

---

## 13. WP11：首版集成、CI 门禁与验证

### 13.1 首版发布与升级顺序

1. **先发共享安全基础：** `internal/security` + WP1 Hook capability + WP2 审批/Bot + WP3 URL 策略。桌面、`cove-serve`、远程桥接必须同一版本同时启用，避免桌面要求 token 而 resident 仍发匿名 Hook。
2. **随后发更新器/发布链路：** WP4 客户端先发并强制校验，再更新 WP5 工作流；确认本次发布的产物包含唯一 `SHA256SUMS.txt` 和已签名产物后再发布。旧客户端仍可按旧逻辑更新，新客户端拒绝缺少校验和的包。
3. **再发 WP6 迁移：** 新版本加载旧偏好时把 `run_setup_script=true` 迁移为禁用自动执行，UI 显示一次性提示；不删除已有工作树和已有 `.env` 文件，停止新的自动执行/自动链接。
4. **同批合并低成本 fail-closed 项：** WP7（禁用远程图片自动加载）、WP8（终端剪贴板默认拒绝）、WP9（Git 分支校验）、WP10（基础脱敏/权限/大小上限/历史控制）按独立 PR 合并。
5. 每个工作包独立 PR 并带对应测试；涉及 UI 的改动按 AGENTS.md 生成 Light/Dark 截图到临时目录，不提交截图。后续增强（13.6）单独排期，不阻塞首版。

### 13.2 首版测试矩阵与 CI 门禁

| 层级 | 命令/检查 | 首版要求 |
| --- | --- | --- |
| 全量编译 | `CGO_ENABLED=0 go build ./...`、`go vet ./...` | 是 |
| 单测 | `CGO_ENABLED=0 go test ./...`；Hook/UI/remote 关键包跑 `go test -race` | 是 |
| 更新器专项 | `go test ./internal/updater ./internal/ui -run 'Update|Updater|Archive'` | 是 |
| Android | Gradle unit tests：`CoveAppUpdater` 缺失校验和/大小/签名用例 | 是 |
| 工作流静态 | 扫描 `.github/workflows/release*.yml` 中 `run:` 直接 `${{`；运行 tag 校验脚本测试 | 是 |
| 安全回归 | Hook 401/400/413/429；Bot 控制符矩阵；缺失 checksum、路径穿越、固定临时路径；远程图片零请求；分支选项字符；脱敏/配置文件权限 | 是 |
| 基础动态验证 | Windows ShellExecute/基础替换、macOS 合成 ZIP `ditto` 预检、Android 校验和/签名、Linux 终端剪贴板 | 合并前记录 |

首版合并前需确认的现有集成边界：

- Claude PreToolUse Hook 的 deny JSON 格式/退出码按实际支持的 CLI 版本核对（`internal/ui/settings.go:1835-1846` 的示例）；若不支持，在适配层兼容并加合成测试。
- `internal/agent/codex.go:62,113` 以位置参数传递 session ID/prompt；在隔离环境确认以 `-` 开头的输入是否会被当作选项，必要时使用 `--` 或 provider 专用参数分隔。
- macOS `ditto` 对合成链接/相对路径 ZIP、Windows `ShellExecuteExW` 对含控制字符 URL 的行为做隔离环境验证。

### 13.3 发现项到首版工作包追踪

| 发现 | 优先级 | 首版工作包 | 首版交付 | 后续版本 |
| --- | --- | --- | --- | --- |
| Hook 端点无鉴权/可伪造事件 | 高 | WP1 | capability grant、绑定 thread/run、Host/Origin/Content-Type、撤销与过期 | — |
| Bot 单个 `&` 绕过自动审批 | 高 | WP2 | 删除 shell 字符串白名单自动审批，仅显式 permission mode | 结构化 Bot 管理工具 |
| 默认执行仓库 setup 脚本并链接 `.env` | 高 | WP6 | 禁用自动执行/自动链接；手动确认后运行 | 信任版本 UI、`.env` 授权链接 |
| Windows 外链经 `cmd /c start` | 高 | WP3 | `ShellExecuteExW`、URL 策略、调用点分层 | — |
| 更新器缺失 SHA-256 仍可用 | 高 | WP4 | 强制 checksum、唯一解析、HTTPS/重定向、失败关闭 | 签名更新元数据 |
| 发布 tag 直接插入 shell/PowerShell | 高 | WP5 | `env` 传递、严格 tag 校验、权限拆分 | — |
| ACP 审批卡片隐藏实际输入 | 高 | WP2 | `ToolInput`/digest、完整输入展开、截断二次确认 | provider 专用完整 diff 渲染 |
| Hook 畸形 JSON 返回 approve | 中 | WP1 | 严格事件/字段校验，解析失败返回错误 | — |
| Hook 审批无超时/并发上限 | 中 | WP1 | pending TTL、全局/单 grant 上限、429、撤销/断开清理 | — |
| Git push 分支参数选项/refspec 注入 | 中 | WP9 | `check-ref-format`、完整 `refs/heads/...`、参数隔离 | — |
| Markdown 远程图片自动请求任意 URL | 中 | WP7 | 完全不自动加载，显示外链/占位；点击走 URL 策略 | 内联加载、公网 SSRF 网络策略 |
| 终端 OSC 52/5522 默认写剪贴板 | 中 | WP8 | `NoClipboardWrite: true`、统一 options helper | 逐次确认/用户 opt-in |
| 审批离屏 Enter 可盲批 | 中 | WP2 | 删除全局 Enter，要求卡片聚焦/可见 | — |
| 更新下载/解压无上限、固定临时路径 | 中 | WP4 | 私有随机临时目录、O_EXCL、字节/条目/文件数上限 | — |
| 会话/工具/Git/setup 输出明文含凭证 | 中 | WP10 | 高置信度脱敏、日志脱敏、历史关闭/清理、权限 0600/0700 | 全量脱敏、本地加密 |
| 预发布标签可能作为稳定版 | 补充加固 | WP4 | 严格 SemVer、Draft/Prerelease/通道校验 | — |
| 更新替换非原子/回滚失败 | 补充加固 | WP4 | 修正 Windows 回滚错误忽略/备份路径 | 事务化安装、健康标记、完整回滚 |
| 签名失败仍发布/证书密码进日志 | 补充加固 | WP5 | `RELEASE_REQUIRE_SIGNING`、签名验证、参数脱敏、权限最小化 | 证书存储/签名服务迁移 |
| 桌面发布缺 macOS 更新资产 | 补充加固 | WP5 | 记录为独立运维项，不阻塞首版 | 补齐 macOS 构建 job 与产物预检 |
| 配置 JSON 无大小限制/fsync 不足 | 低-中 | WP10 | 大小上限、损坏文件保留、文件 sync/原子写 | 目录强同步与更多恢复策略 |

### 13.4 首版工作量与实施顺序

| 工作包 | 首版内容摘要 | 估算（单人） |
| --- | --- | --- |
| WP1 Hook capability + 严格协议 | capability、鉴权、严格 JSON、超时/并发、调用方接入 | 5–6 人日 |
| WP2 审批完整性与 Bot 策略 | 删除 Bot 白名单自动审批；ToolInput/digest；UI 展示与移除全局 Enter | 3–4 人日 |
| WP3 URL 与本地链接策略 | URL 策略、Windows ShellExecute、本地越界确认 | 2–3 人日 |
| WP4 更新器完整性/资源 | 强制 checksum、HTTPS/重定向、随机临时目录、上限、解压预检、Android 校验与签名 | 5–6 人日 |
| WP5 发布工作流 | tag env/校验、权限拆分、密码脱敏、签名 fail closed、校验和核对 | 2–3 人日 |
| WP6 setup 脚本 | 移除自动执行/自动链接、迁移、手动确认执行 | 2–3 人日 |
| WP7 远程图片 | 禁用自动加载，改外链/占位 | 0.5–1 人日 |
| WP8 终端剪贴板 | `NoClipboardWrite: true` 与统一 options helper | 0.5–1 人日 |
| WP9 Git 分支 | `check-ref-format`、完整 refspec、调用点覆盖 | 1 人日 |
| WP10 数据保护 | 高置信度脱敏、权限/大小限制、历史开关与清理 | 2–3 人日 |
| WP11 集成验证 | CI 门禁、合成测试、基础动态验证、迁移文案 | 2–3 人日 |

合计约 **25–34 人日**，计 20–30% 风险缓冲约 **30–44 人日**。单人资深工程师约 **5–8 周**；两名工程师并行（一人 Hook/审批/UI，一人更新器/发布链路）约 **3–5 个自然周**，不含签名证书/发布审批等运维等待时间。

实施顺序：先完成共享安全原语和 WP1/WP2/WP3，再并行推进 WP4/WP5 与 WP6，最后合并 WP7–WP10；每个 PR 保持独立，不把后续增强混入首版。

### 13.5 首版复杂度与成本评估

| 工作包 | 复杂度 | 主要成本驱动 |
| --- | --- | --- |
| WP1 Hook capability + 严格协议 | 高 | 桌面/无头/远程/Bot 四类调用方；并发、撤销、超时、race 测试；旧配置迁移 |
| WP2 审批与 Bot | 中高 | ACP/Hook/Bot 三条审批链路；UI 摘要绑定与展示；控制符处理 |
| WP3 URL 与本地链接 | 中 | Windows 原生 API、跨平台测试、Markdown/终端调用点清理 |
| WP4 更新器 | 高 | 三平台归档/替换、Android 签名、穿越与资源限制用例、macOS `ditto` 预检 |
| WP5 发布工作流 | 中高 | tag/权限/脱敏、签名 fail closed、发布前验证；macOS 资产与签名运营为独立成本 |
| WP6 setup 脚本 | 中 | 配置迁移、异步入口行为分叉、确认 UI 与 8 locale |
| WP7 远程图片 | 低（首版简化） | 仅移除自动加载并接入外链/占位 UI；完整网络策略延后 |
| WP8 终端剪贴板 | 低 | 统一 options helper、无头选项测试、OSC 8 接入 URL 策略 |
| WP9 Git 分支 | 低 | 权威校验、入口覆盖、refspec 回归 |
| WP10 数据保护 | 中 | 高置信度脱敏规则、持久化副本语义、权限/大小/损坏文件处理 |
| WP11 集成验证 | 中 | race/回归测试、基础平台验证记录、迁移文案 |

成本结构：编码约 55–60%，测试与合成夹具约 25–30%，基础平台验证/迁移文案约 15%。首版估算不含后续增强（约 23–37 人日）和发布签名运营、证书轮换、macOS/Android runner 等运维成本。

### 13.6 首版不做、后续版本 backlog

| 后续项 | 估算（单人） | 触发条件/说明 |
| --- | --- | --- |
| 结构化 Bot `cove_bot_manage` 工具 | 3–5 人日 | 需要恢复无人值守 Bot 自助管理时实现；保持无 shell |
| setup 信任版本 UI、`.env` 授权链接 | 3–4 人日 | 需要恢复自动 setup 体验时实现；摘要绑定脚本内容 |
| 远程图片内联加载 + 公网 SSRF 网络策略 | 3–4 人日 | 需要内联图片体验时实现；必须是公网 HTTPS 拨号策略 |
| 更新元数据 Ed25519 签名 + 事务化安装/回滚 | 5–8 人日 | 需要更强供应链与异常恢复保障时实现 |
| 全量脱敏规则、目录强同步、本地加密/Keychain | 4–7 人日 | 需要更强磁盘隐私保护时实现；不在首版承诺 |
| macOS 发布 job 与资产预检自动化 | 2–4 人日（运维为主） | 需要 macOS 应用内更新闭环时补齐；不阻塞首版 |
| 终端剪贴板 opt-in/逐次确认 | 1–2 人日 | 产品确认需要时实现；首版保持默认拒绝 |
| 完整跨平台动态验证矩阵 | 2–3 人日 | 后续版本或发布前补全 |

后续项合计约 **23–37 人日**；可按产品优先级单独排期，不应以“保持旧行为”为由在首版重新开放默认拒绝策略。

---

## 14. 决策记录与待确认事项

### 14.1 首版已确定决策

- **Hook 不使用匿名兼容模式。** 旧 Hook 配置 fail closed，统一 snippet 迁移；阻塞审批永远需要 capability 和绑定 grant；首版不提供 `COVE_HOOK_LEGACY` 绕过。
- **Bot 不做 shell 语法黑名单。** 删除字符串白名单自动审批，改用显式 permission mode；结构化主机工具属于后续版本。
- **setup 脚本首版默认禁用自动执行与自动环境文件链接。** 只保留用户显式点击、确认后执行；信任版本管理属于后续版本。
- **更新必须强制 SHA-256。** 校验和缺失/歧义/失败直接拒绝；独立签名更新元数据属于后续版本。
- **外部程序启动不经过 shell。** Windows 使用原生 ShellExecute，本地路径与 Web URL 分开策略。
- **远程图片首版完全不自动加载。** 显示外链/占位；内联加载和 SSRF 网络策略属于后续版本。
- **终端剪贴板首版默认禁止写入。** 用户 opt-in/逐次确认属于后续版本。
- **首版数据保护聚焦高置信度脱敏、权限、大小上限和历史控制。** 全量模式覆盖和本地加密属于后续版本。

### 14.2 后续版本需要产品/维护者确认

1. 是否需要在后续版本恢复无人值守 Bot 的 `cove bot`/`cove automations` 自助管理能力，并按 WP2 结构化工具方案排期。
2. 是否需要恢复 setup 脚本自动执行/`.env` 自动链接；若需要，按 `SetupScriptMode` + 内容摘要信任 UI 设计实施。
3. 是否提供远程图片内联加载 opt-in 与公网网络策略；实现前保持首版“不自动加载”。
4. 更新元数据签名密钥的保管/轮换、发布审批人，以及事务化安装/回滚的重构排期。
5. macOS 发布 job 的运行环境与签名/notarization 账户是否可用于桌面 release workflow；若暂不可用，更新 UI 需明确提示 macOS 暂无应用内更新资产。
6. 终端剪贴板是否提供用户 opt-in 或逐次确认，以及确认 UI 的交互归属。

---

## 15. 完成标准（Definition of Done）

首版每个工作包只有在以下全部满足后才能关闭：

- 设计中的拒绝路径均有合成测试，且测试不依赖公网、真实 PTY 或真实 release；
- `CGO_ENABLED=0 go build ./...`、`go vet ./...`、`go test ./...` 通过；Hook/UI/remote 关键包 `go test -race` 通过；
- 首版涉及平台的动态验证记录齐全：Windows 外链与基础替换、macOS 合成 ZIP 预检、Android 校验和/签名、Linux 终端剪贴板隔离；
- 旧数据/旧配置迁移不会自动放开默认拒绝策略，且 UI 有可理解的迁移提示；
- 新增文案同步 8 个 locale，新增配置字段有旧 JSON 兼容测试；
- 文档、设置页示例和 `README` 中的 Hook/更新/安装说明与实际行为一致。

首版退出验收需逐项确认：

1. 未授权或畸形 Hook 请求不能创建、修改或批准任何线程状态，且阻塞审批有超时/撤销；
2. Bot 不再依据 shell 字符串白名单自动批准，审批卡片展示权威输入且离屏 Enter 不能盲批；
3. 外部链接不经过 shell，来自不可信内容的本地越界链接需要确认；
4. 任何缺少有效校验和、策略外 URL、超限归档或越界路径的更新都不会进入 `UpdateReady`；
5. 发布工作流不直接拼接 tag，签名失败或缺失校验和时不会发布可更新资产；
6. 默认不执行仓库 setup 脚本、不自动链接 `.env`；手动执行必须显式确认；
7. 远程图片不自动发请求；终端默认不能写剪贴板；Git 分支名在使用前校验；
8. 配置/会话文件权限为当前用户、加载有大小上限、高置信度秘密不进入持久化历史和错误日志。

首版合并后，重新执行一次针对 Hook、更新器、发布工作流和外部进程启动的回归走查；13.6 的后续项完成后再次检查对应的远程图片、setup 信任、更新签名和持久化边界。
