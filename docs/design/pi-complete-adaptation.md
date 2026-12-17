# Cove Pi 完整性适配方案（修订版）

状态：方案设计（未实施，不含代码改动）
修订内容：整合 `../pi-web` 生命周期/MCP 加载优化走查、耦合性与业务入侵性评估、实测资源数据与分阶段交付
目标版本：Pi CLI `>= 1.8`（当前本机 1.10.0）；保留旧版 Pi 回退路径
参考文档：Pi 官方 `rpc.md` / `rpc-commands.md` / `rpc-extension-ui.md` / `json.md` / `mcp.md` / `extensions.md`；pi-web `AGENTS.md`、`lib/rpc-manager.ts`、`lib/mcp-lazy.ts`、`lib/mcp-reachability.ts`、`lib/mcp-settings.ts`、`lib/session-lru.ts`、`lib/session-liveness.ts`、`lib/agent-event-stream.ts`

---

## 0. 结论摘要

Pi 1.10.0 提供完整的结构化 RPC 与内置 MCP，**适合做独立的 Pi 完整性适配**。现有 Cove Pi 集成只覆盖最小路径（prompt/get_state/get_commands/compact + 部分事件解析），在用户当前配置下已出现明显缺口：命令发现每次重启 Pi（实测 4.0s，超过 Cove 现有 2s 超时）、28 个 skills 与扩展命令无来源区分、扩展 `notify/status` 被忽略、内置 MCP 不可见、模型/思考/会话控制不完整。

核心设计决策：

1. **Pi worker 池放在 `internal/agent`**，与现有 `ExecRunner.acpPool` 平级，不改通用 `Runner` 接口；通过可选能力接口向 UI 暴露 Pi 专有能力，保持低耦合。
2. **生命周期借鉴 pi-web，但参数按实测收紧**：握手/启动超时 10s、扩展绑定屏障、空闲回收 30–60s、warm worker LRU 上限 1–2、活跃标签/流租约（带续期上限）、关闭先反注册+有界 `session_shutdown`+进程组回收。
3. **MCP 采用“配置只读展示 + 按需 `pi mcp list --json` 检查 + CLI 管理”**：不自动改用户配置；pi-web 的 SDK 级 lazy MCP 在 CLI RPC 下没有直接开关，首期不复刻其扩展注入方案，改用严格 worker 生命周期 + 可选 `--no-mcp` 轻量模式控制资源成本；lazy MCP 扩展列为后续可选实验项/上游建议。
4. **业务入侵范围受控**：首期仅改 `internal/agent` 与 `internal/ui`（及 i18n/测试），不改 `internal/core`、`internal/remote`、`mobile` 协议；新增状态全部运行时不持久化；`SlashCommand`/`Event` 仅增量扩展可选字段，对其他 provider 零影响。
5. **交付分阶段**：P0（worker + 命令来源分组 + 扩展 UI 通知，3–4 人日）、P1（模型/思考、MCP 只读面板、会话控制，4–6 人日）、P2（事件补全/兼容诊断/可选实验，2–3 人日），合计约 11–16 人日（含验证）。

---

## 1. 环境与配置基线（实测）

### 1.1 运行时

- **CLI `pi` 1.10.0**：`~/.nvm/versions/node/v25.1.0/bin/pi`，Cove `internal/agent/env.go` 的 `nvmNodeBinDirs` 可探测到。
- **pi-web 内置 1.9.0**：`~/.local/share/pi-web/server/node_modules/@earendil-works/pi-coding-agent`，独立进程运行，不受 Cove 影响。
- 升级 Pi CLI 时未修改用户配置：`~/.pi/agent/{settings,mcp,models,models-store,adaptive-compaction}.json`、`npm/package.json` 哈希保持不变（`models-store.json` 运行期缓存已恢复）。

### 1.2 当前 Pi 配置要点

- `settings.json`：默认 `cpa_local / mmyds/deepseek-v4-flash`，`defaultThinkingLevel: high`，`enableSkillCommands: true`；`enabledModels` 覆盖 `cpa_local/**`、`cpa/*`、`codebuddy/*`、`acp/codebuddy/*` 等。
- 已加载扩展/包：`pi-web-access`（web_search/fetch_content/get_search_content + `websearch`/`curator`/`google-account`/`search` 命令 + `librarian` skill）、`pi-codebuddy-sdk`（provider + askCodebuddy）、`pi-acp-provider`（`acp/codebuddy/*` provider + `codebuddy` 命令）、本地 `pi-adaptive-compaction`（`adaptive-compact` 命令）、Pi 内置 `llama` 与 `mcp`。
- **被 settings 过滤未加载**（`pi list` 标 `(filtered)`）：`pi-mcp-adapter`、`@tmustier/pi-usage-extension`、`@tintinweb/pi-subagents`、`pi-goal`。
- **Skills**：28 个 `skill:*`（`~/.pi/agent/skills/imagegen`、`~/.pi/agent/skills/claude-code -> ~/.claude/skills`、`~/.agents/skills/*`、npm 包 `librarian`）。
- **内置 MCP**（`pi mcp list --json` 实测约 1.35s，会连接启用的 server）：
  - `chrome-devtools`：connected，37 tools，`exposure: codemode`，global
  - `rea`：connected，234 tools，`exposure: codemode`，global
  - `pi-dashboard`：disabled
  - `errors: []`
  - `mcp.json` 中 `imports: ["claude-code"]`、`directTools`、`protocolVersion`、`requestHeadersCommand` 是 `pi-mcp-adapter` 专有字段，内置 MCP 忽略（`ida-headless`/`agent-device` 当前未加载；chrome-devtools 按 `codemode` 暴露）。
- **性能/资源实测**：
  - `get_commands`/`get_state`（完整配置）：约 **4.0s**；`--no-extensions --no-skills` 0.19s；`--offline` 无改善（耗时来自扩展/技能加载）。
  - 裸 RPC worker（`--no-mcp --no-extensions --no-skills`）111 MiB RSS；启用扩展/技能但 `--no-mcp` 184 MiB；完整 worker 212 MiB；其 eager MCP 子进程约 468 MiB（`npm exec chrome-devtools-mcp` 234 + `chrome-devtools-mcp` 106 + `rea` 127），合计约 **680 MiB**。

### 1.3 现有 Cove Pi 集成与缺口

已实现：
- `internal/agent/pi.go`：`buildPiArgs`、`startPi`、`FetchPiModels`/`parsePiModels`（解析 `pi --list-models` 文本表格）
- `internal/agent/pi_rpc.go`：`startPiRPC`（`--mode rpc`）、`get_state` 恢复校验、`prompt`、`select/confirm/input/editor` → 问题卡片
- `internal/agent/pi_commands.go`：`piCommands`（`callPiCommand` 每次另起子进程查 `get_commands`）、`compact`
- `internal/agent/pi_stream.go`：文本/thinking/工具调用/usage/图片/部分重试/压缩/队列/会话名/thinking/custom entry 状态
- `internal/ui/runtime.go:1563`：`EventCommands` → `Thread.AvailableCommands`；`internal/ui/slashcommands.go` 扁平展示
- `internal/ui/runtime.go:364`：Pi 模型目录走 `FetchPiModels`

缺口：
1. `SlashCommand` 仅 `Name/Description/InputHint`，丢弃 `source/sourceInfo`；28 skills 与 8 扩展命令混排。
2. RPC 仅用 `prompt/get_state/get_commands/compact`；模型/思考/队列/会话/压缩/导出等 API 未用。
3. 扩展 UI 的 `notify/setStatus/setWidget/setTitle/set_editor_text` 被直接忽略。
4. 无内置 MCP 展示/管理，`builtin:mcp` 未识别。
5. 每次命令发现重启进程且 2s 超时（实测 4s）。
6. 配置/版本边界未建模（内置 MCP 与 adapter 字段差异、filtered 包、Pi 版本）。
7. `get_state` 仅取 `sessionId`/`disposition`；会话状态（model/thinking/isCompacting/queue/messageCount）丢弃。
8. 事件覆盖不全（`message_end` 仅 assistant；custom message/entry、`extension_error`、`bash_execution_update`、`agent_before_settle` 未映射）。

---

## 2. 参考实现走查：pi-web 的生命周期与 MCP 优化

pi-web 是 Node 服务端**进程内嵌入 Pi SDK**，与 Cove（Go + CLI `pi --mode rpc`）形态不同，但生命周期策略可移植。

### 2.1 会话生命周期（`lib/rpc-manager.ts`、`session-lru.ts`、`session-liveness.ts`、`agent-event-stream.ts`）

- **注册表 + 启动去重**：`__piSessions` 保存 `sessionId -> AgentSessionWrapper`；`__piStartLocks` 让同会话并发启动共用一个 Promise；不存在 alive wrapper 才创建，创建失败立即 `dispose`。
- **wrapper 状态**：`isRunning()` 综合 pending prompt、streaming、compacting、bash running；`agent_end`/`agent_settled`/`auto_compaction_end`/`compaction_end` 重置 idle timer；`touch()`/`setSessionLease()` 更新 `lastUsedAt`。
- **扩展绑定屏障**：`beginExtensionBinding()` 异步绑定扩展，但 `prompt`/`steer`/`follow_up`/`get_commands`/队列操作先 `waitUntilReady()`，避免扩展未就绪时调用。
- **空闲与租约**：`PI_WEB_IDLE_TIMEOUT_MS` 默认 10 分钟（`0` 关闭时间回收）；活跃 SSE（`mode=active`）打开时持租约并在心跳续租（TTL 45s，`MAX_LEASE_RENEWALS=120` 约 30 分钟后停止续租，防半开连接钉住）；passive 流不持租约。
- **LRU 上限**：`PI_WEB_MAX_IDLE_SESSIONS` 默认 8（`0` 关闭）；`evictSessionsOverCap()` 只淘汰 idle/non-running/non-leased/non-shutting-down 的 wrapper，`lastUsedAt` 最旧优先，保留正在创建的 `keepId`；新 wrapper（含子会话）注册时触发。
- **有界关闭**：`destroy()` **先 unregister 再从 registry 移除**（防挂起扩展/MCP 让 wrapper 永久可达），取消 timer/订阅，发送 `session_shutdown` 等扩展清理（`PI_WEB_SESSION_SHUTDOWN_TIMEOUT_MS` 默认 5s），超时仍 `dispose`；SIGINT/SIGTERM 关闭 SSE 流、并行 shutdown、3s 宽限后退出。
- **设置/工具热更新**：全局设置应用到活 wrapper；影响工具定义的设置让 idle session `reload()`；`set_tools` 启用 `codemode`/`tool_search` 后翻转 MCP 可达性门并 `reload()` 重新绑定扩展。

### 2.2 MCP 加载优化（`lib/mcp-lazy.ts`、`mcp-reachability.ts`、`mcp-settings.ts`、`mcp-runtime-config.ts`）

- **问题**：SDK 内置 MCP 扩展在 `session_start` 连接所有 enabled server，即使会话不可调用；空闲 wrapper 因此持有每 server 一个子进程（AGENTS 记录每 server ~60–65MB，泄漏 wrapper 即泄漏子进程；实测 2 children → 0，shutdown 16ms）。
- **Lazy MCP（默认，`PI_WEB_MCP_LAZY=0` 回退 eager）**：
  - 注入 builtin factories，把 `createMcpExtension({loadConfig})` 的 servers 在 lazy 模式置空；注册 `mcp-lazy` factory（排在 mcp 之前）；
  - 会话启动不注册任何 server；`connect(names?)` 读取 `mcp.json` → 过滤可达/请求/未注册 → 调用 SDK `pi.registerMcpServer(name, config)` 注册并连接 → 有界轮询 `pi.getAllTools()` 等待 `mcp__<server>__*` 出现（默认 4s）→ 返回已连接名单；幂等；
  - 触发点：模型调用 `tool_search`（`pi.on("tool_call")`）或用户 `/mcp-connect [server]`（RPC `mcp_connect` → `mcpControls.connect`）；
  - `before_agent_start` 写入 `mcp_lazy` prompt section 列出已配置未连接的 server 并提示 `tool_search`，全部连接后移除；
  - 代价：连接前 `get_tools` 看不到 `mcp__*` 工具；MCP 设置页读 `mcp.json` 不受影响。
- **可达性过滤**：`hidden` 永不连接；`direct` 总是连接；`codemode`/`deferred` 需要会话工具集能调用间接工具（`toolNames` 为 `undefined` 默认 true，`[]` false，含 `codemode`/`tool_search` true）；未知 exposure 保守保持可达。`set_tools` 改变间接可达性时 `inner.reload()`。
- **配置/状态分离**：`listMcpServers(cwd)` 直接调用 SDK 的 `loadMcpConfig`（与 Pi 同配置解析/trust），**不连接 server**；`mutateMcpServer` 支持 `add/remove/toggle/exposure/check/login/logout/trust`：写配置走 SDK writer，`check` 才执行 `mcp list --json`，login 走 SDK CLI（pending URL/状态），项目级校验 project trust，extension 来源只读。
- **对 Cove 的启示与边界**：
  - 可直接移植：worker 注册/去重、扩展绑定屏障、idle+LRU+租约、先反注册+有界关闭、项目 trust 校验、MCP 配置读取与检查分离。
  - 不能直接照搬：`createMcpExtension({loadConfig})`/`createLazyMcpRegistrar` 是 SDK 进程内工厂 API；CLI RPC 没有 `--mcp-lazy`/per-session 配置覆盖，内置 MCP 默认 eager。若随附 Pi 扩展替换内置 MCP（类似 `pi-mcp-adapter`），需自行实现连接逻辑并耦合 Pi Extension API/第三方包，维护成本高；首期采用 worker 生命周期控制 + 可选 `--no-mcp` 轻量模式，lazy MCP 作为后续实验/上游建议。

---

## 3. 目标与非目标

### 3.1 目标

1. **持久 Pi RPC worker**：同会话/线程复用单个 `pi --mode rpc` 进程；启动/命令/状态查询/模型列表不再每次重启；解决 2s 超时与 4s 启动成本；带泄漏防护（idle/TTL、LRU、租约、进程组清理）。
2. **完整能力发现**：`get_commands` 保留 `source/sourceInfo`（skill/extension/prompt，builtin/local/npm，user/project）；`get_state` 全字段；结构化模型/思考列表与切换。
3. **内置 MCP（Pi >=1.8）**：只读展示 server 状态/工具/exposure/source/errors；按需 `pi mcp list --json`；管理通过 `pi mcp add/remove/login/logout` CLI（用户确认），不改写用户配置；adapter/内置 MCP 冲突与字段忽略只读诊断。
4. **扩展 UI 完整中继**：对话框 → 问题卡片；`notify/setStatus/setTitle/set_editor_text/setWidget` 有界映射。
5. **会话能力**：命名、fork/clone/switch、统计、压缩（含自定义指令/auto compaction）、重试控制、steer/follow_up/clear_queue、export_html。
6. **低耦合低入侵**：核心逻辑收敛在 `internal/agent/pi_*.go`，UI 能力驱动；不改 `Runner` 接口、不改 core/remote/mobile 协议、不持久化 Pi 运行时状态。
7. **版本/能力自适应**：Pi 0.82/1.8/1.10 通过握手探测能力，缺方法优雅降级。

### 3.2 非目标

- 不替换 Pi 的模型/provider 认证体系；不复制凭证；不实现 MCP 协议客户端。
- 不复刻 Pi TUI 的 `ctx.ui.custom()` 交互面板（RPC 模式不支持，降级提示）；不实现主题/快捷键编辑器。
- 不自动启用被过滤的扩展包，不自动改写 `mcp.json`/`settings.json`/`imports`/`directTools`。
- 首期不改 remote/mobile/core DTO，不做跨端 Pi 状态同步。
- 不在首期随附 lazy MCP 扩展（保留独立实验特性）；不做 24/7 常驻带 MCP 的 Pi worker。
- 不保证 Pi <1.8 的完整能力（保留基础 prompt/stream 回退）。

---

## 4. 目标架构

### 4.1 分层与依赖边界

| 层 | 职责 | 允许 | 禁止 |
| --- | --- | --- | --- |
| `internal/agent/pi_*` | Pi RPC worker/池、协议解析、命令/状态/模型/MCP/扩展 UI、版本探测 | 依赖 `internal/agent` 通用类型与 `internal/process` | 依赖 `internal/ui`、`internal/core`、`internal/remote` |
| `internal/agent` 通用 | `Runner` 接口、`ExecRunner` 聚合 ACP/Pi pool 生命周期 | 新增可选接口供 UI 类型断言 | 修改 `Runner.Start` 签名、强制所有 provider 实现 Pi 方法 |
| `internal/ui` | `/` 菜单分组、会话状态/模型/MCP/会话操作 UI、租约通知 | 通过能力接口/DTO 使用 agent 能力 | 在共享 UI 大量新增 `case ProviderPi`；直接读写 Pi 配置 |
| `internal/core` / `internal/remote` / `mobile` | 保持现有协议 | 仅后续独立阶段评估 | 首期修改 DTO/协议 |
| `internal/config/prefs.go` | 可选 Pi 偏好（路径/TTL 等，默认兼容） | 增量 `omitempty` 字段 | 持久化 Pi 运行时状态/MCP 工具清单 |

### 4.2 接口契约（概念，非最终代码）

保持 `Runner` 不变（`Start(ctx, RunRequest, onEvent)`）。新增可选接口，由 `ExecRunner` 实现，UI 通过类型断言或能力注册获取：

```go
// 通用能力描述（与 provider 无关，UI 依此显示入口）
type ProviderCapabilities struct {
    CommandSources   bool // commands carry source/sourceInfo
    StructuredModels bool // get_available_models/set_model
    ThinkingControl  bool // set_thinking_level
    SessionOps       bool // rename/fork/clone/stats/export
    MCPStatus        bool // 可读取 MCP 状态
    ExtensionUI      bool // 中继 notify/status/title
}

// Pi 会话控制器的可选接口（ExecRunner 内部按 provider 路由）
type SessionController interface {
    Commands(ctx context.Context, key SessionKey) ([]SlashCommand, error)
    State(ctx context.Context, key SessionKey) (SessionState, error)
    Models(ctx context.Context, key SessionKey) ([]ModelChoice, error)
    SetModel(ctx context.Context, key SessionKey, provider, modelID string) error
    SetThinking(ctx context.Context, key SessionKey, level string) error
    // 会话操作：Fork/Clone/SessionName/Stats...
    Touch(key SessionKey)            // 命令/提示/读取更新 lastUsedAt
    SetLease(key SessionKey, expires time.Time) // 活跃 UI/流租约
    CloseThread(threadID string)     // 已存在的可选接口，扩展覆盖 Pi pool
}

// MCP 控制（独立可选接口，避免和会话控制耦合）
type MCPController interface {
    MCPStatus(ctx context.Context, workdir string) ([]PiMCPServer, error) // 异步、缓存
    // 管理操作（确认后）：Add/Remove/Login/Logout 或统一 Action
}
```

数据模型（均为增量/运行时）：

```go
type SlashCommand struct {
    Name, Description, InputHint string
    Source     string // "skill" | "extension" | "prompt" | ""
    SourceInfo CommandSourceInfo
}
type CommandSourceInfo struct {
    Path, Source, Scope, Origin, BaseDir string
}

type SessionState struct { // 运行时状态，不写 SavedThread
    Model *ModelChoice; ThinkingLevel string
    IsStreaming, IsCompacting bool
    SteeringMode, FollowUpMode string
    SessionID, SessionName string
    AutoCompaction bool; MessageCount, PendingMessageCount int
}

type PiMCPServer struct { // 只读视图
    Name, Scope, Source string
    Enabled bool; Exposure, Transport, State string
    Tools []string; Error string
}
```

### 4.3 持久 RPC worker 池生命周期

**Worker key**：`provider=pi` + 规范化 `Workdir` + `Thread/SessionID` + WSL/host 环境 + Pi 版本/配置指纹（`settings.json`/`mcp.json` mtime+size 或 hash；版本变化时使缓存失效）。

**创建与握手**：
1. `startOrReuse(key)`：已有 alive worker 直接返回；并发启动用 per-key start lock 合并；失败清理。
2. 启动 `pi --mode rpc [--session ...] [--model ...] [--thinking ...]`（保留用户扩展/技能；不加 `--no-extensions`；`--no-mcp` 仅轻量模式）。
3. 握手：发送带 `id` 的 `get_state`，等待响应，超时 **10s**（可配置）；读取版本/能力（`clear_queue`、模型/thinking、`pi mcp` 等通过响应/命令探测）；记录 `capabilities`。
4. **扩展绑定屏障**：`get_commands`/`get_state`/prompt/steer 等依赖扩展的方法在首次成功前等待 worker ready（或重试到 ready）；UI 显示“Pi 正在加载扩展…”状态。
5. 握手成功后注册到池，按需 prefetch `get_commands`/`get_available_models`（缓存）。

**生命周期与回收（借鉴 pi-web，按实测收紧）**：
- `isRunning`：有 pending prompt、流式事件进行中、compacting、bash 运行、等待审批/提问均视为忙碌，不回收。
- 空闲超时：默认 **30–60s**（建议 45s，可用环境变量/偏好配置；Pi 启动 4s，过短回收会频繁冷启动，过长占用 184–680 MiB）。仅在初始空闲/事件 settle 后计时；`agent_end` 不是最终空闲，使用 `agent_settled`（含 retry/compaction/队列收敛）重置。
- LRU 上限：默认 **1–2 个 warm worker**（建议 2；`0` 关闭上限；按机器内存/用户偏好可调），只淘汰 idle、非运行、非租约、非 shutting-down 的 worker，最旧 `lastUsedAt` 优先，保留正在创建/正在交互的 key。
- 租约：UI 当前活跃标签/打开的流为 worker 设置租约（TTL 45s，心跳续租，续租上限约 30 分钟防止半开连接钉住）；失焦不强制回收但停止续租；关闭标签释放租约。
- 触摸：每条 RPC 命令、lease 续期、prompt 开始时 `Touch` 更新 `lastUsedAt`。

**关闭与泄漏防护**：
- `CloseThread(threadID)`：关闭该线程绑定的 Pi worker（复用现有 `tui_sync.go`/`desktop_runs.go` 调用点，打开 TUI/删除线程/停止后台运行时触发）。
- `shutdown()` 幂等：先 **unregister** 从池移除 → 取消 idle timer/订阅 → 若运行中按需 abort（有界）→ 发送 `session_shutdown`/或终止 RPC（等待上限 5s）→ `dispose`/关闭 stdin → 超时强杀进程组（含 `npm exec`/MCP 子进程）→ 等待退出。
- 进程级关闭：`ExecRunner.Close()` → `piPool.CloseAll()`（对齐 pi-web 关闭顺序），宽限 3s 后强制终止子进程组；`main` 退出流程复用现有 `Runner.Close`。
- 崩溃/EOF：worker 退出立即清理注册项；下个请求重新启动（不重复泄漏）；错误 stderr 截断脱敏后上报。

**设置/工具变化**：Pi 配置指纹变化、模型/thinking 默认变化、工具 allowlist 变化（如切换到无 codemode/tool_search 的会话）时，空闲 worker 回收重建；不尝试在 RPC 内热 `reload`。

### 4.4 版本与能力探测

| Pi 版本 | 行为 |
| --- | --- |
| `>=1.10` | 完整：builtin MCP、`get_commands.sourceInfo`、`clear_queue`、新事件、`pi mcp list --json` |
| `>=1.8 <1.10` | 完整 MCP 支持；缺 `clear_queue` 等按探测降级 |
| `<1.8` | 无内置 MCP（隐藏 MCP 面板；保留 `/mcp` 扩展命令显示）；命令 sourceInfo 缺失时使用旧扁平展示；worker 握手可用 |
| `<=0.82` | 基础 prompt/stream/commands/resume；无结构化模型（保留 `--list-models` 文本解析），无 MCP 面板 |

探测方式：优先依据 `pi --version`/RPC 响应字段与命令是否存在；对未知响应忽略不报错；`pi mcp` 子命令不存在时禁用 MCP 控制器。

### 4.5 命令与 Skills 展示

- `get_commands` 通过 worker 获取并解析完整字段；`/` 菜单分组：本地命令（goal/compact/review/fork）→ **Skills**（`source=="skill"`，保留可调用 `skill:name` 形态或显示为技能名+可插入 `skill:` 前缀）→ **Extensions**（`source=="extension"`）→ **Prompt templates**（`source=="prompt"`）。
- 来源标签：`builtin` / `user` / `project` / `npm:<pkg>`（来自 `sourceInfo.source/origin`），搜索匹配名称/描述/来源/包名。
- 菜单默认高度/滚动沿用现有，分组标题清晰；28 skills 不挤占 composer。
- 其他 provider 无 `source` 字段时维持原有单组行为。

### 4.6 模型 / 思考 / 会话 / 队列 / 压缩

| 能力 | Pi RPC | Cove 行为 |
| --- | --- | --- |
| 模型列表 | `get_available_models`（结构化：provider/id/name/contextWindow/maxTokens/reasoning/thinkingLevels） | 替换/补充 `--list-models` 文本解析；缓存；失败回退文本 |
| 切换模型 | `set_model` / `cycle_model` | 模型选择器直接调用 worker，状态实时更新 |
| 思考级别 | `get_available_thinking_levels` / `set_thinking_level` / `cycle_thinking_level` | 暴露可用级别；在会话头部/模型选择器选择 |
| 状态 | `get_state` + `thinking_level_changed`/`session_info_changed` | 更新运行时 `SessionState`；头部状态芯片 |
| 队列 | `steer`/`follow_up`/`clear_queue`/queue modes | 复用现有队列 UI，通过 RPC 执行 |
| 会话 | `new_session`/`switch_session`/`fork`/`clone`/`set_session_name`/`get_session_stats`/`get_messages`/`get_entries`/`get_tree`/`export_html` | fork/clone 复用现有 fork UI；命名/stats/export 提供入口；不覆盖 CustomTitle（仅在无自定义标题或用户确认时同步） |
| 压缩/重试 | `compact`（含 customInstructions）/`set_auto_compaction`/`set_auto_retry`/`abort_retry` | 现有 compact 命令升级；状态事件已有部分；补 auto/retry 控制 |

### 4.7 扩展 UI 协议

| 方法 | Cove 映射 |
| --- | --- |
| `select/confirm/input/editor` | 保持现有 QuestionCard；`timeout` 透传/超时默认值 |
| `notify` | `EventExtensionUI` → toast/状态行；按 level（info/warning/error） |
| `setStatus` | keyed 状态 map（`mcp-auth`、curator 等）→ 会话状态芯片，`undefined` 清除 |
| `setTitle` | 会话 header 状态提示（不覆盖 Cove 自定义标题策略） |
| `set_editor_text` | composer 为空时填入草稿，否则提示 |
| `setWidget` | 文本 widget 转只读可折叠块/忽略并记录日志 |

说明：`ctx.ui.custom()` 在 RPC 模式不可用；如 `/mcp setup` 等扩展面板需在 Pi 终端/CLI 操作，UI 给出提示并展示 `notify` 输出。

### 4.8 MCP 适配策略

- **只读列表（默认不连 server）**：`internal/agent/pi_mcp.go` 读取 Pi 的配置解析结果（`~/.pi/agent/mcp.json` + 已 trust 的 `.pi/mcp.json`，遵循启用/scope/来源；可用 `pi mcp list --json` 作为结构化校验源）。`PiMCPServer` 展示 name/scope/source/enabled/exposure/transport（脱敏：只显示 command 基名或 URL host，不展示 env/header 值）/工具数/状态/错误。
- **按需检查**：用户点击“刷新/检查”或打开 MCP 面板时后台执行 `pi mcp list --json`（超时 15–20s，可取消；结果缓存 30–60s；注意会连接所有 enabled server 并拉起子进程；禁止 UI 线程同步调用与启动阶段自动调用）。失败保留上次结果并显示错误/stderr 摘要。
- **管理操作**：`pi mcp add <name> ...`、`remove <name>`、`login <name>`、`logout <name>`（后台执行 + 结果刷新）；写入项目级需已 trust 且用户确认；不直接编辑 `mcp.json`。extension 来源 server 只读。
- **兼容诊断（只读）**：检测 `pi-mcp-adapter` 是否加载/过滤及其与内置 MCP 并存冲突；检测 `mcp.json` 中 adapter 专有字段（`imports`/`directTools`/`requestHeadersCommand`/`protocolVersion`）并在内置 MCP 模式下提示被忽略，不自动迁移；提示 `pi mcp list` 与 `pi list` 包过滤状态。
- **资源控制**：首期不实现 lazy MCP 扩展；通过 worker idle TTL/LRU/租约限制常驻成本；可选 `--no-mcp` 轻量会话模式（用户明确选择，MCP 面板隐藏/标注）；若未来要 lazy，仅作为独立带 feature flag 的实验并需 Pi Extension API 版本兼容测试；向上游提出 RPC 级 lazy/可达性钩子需求。
- **可达性**：首期列出所有配置 server 并显示 enabled/disabled/exposure，不在客户端按工具 allowlist 过滤（Cove 的 Pi 会话工具集通常保持默认）；如后续支持工具集切换，则变化时重建 worker 而不是模拟 `inner.reload`。

---

## 5. UI / 交互与 i18n

1. `/` 菜单分组与来源标签（见 4.5）。
2. 会话头部：Pi 状态芯片（模型、thinking、压缩中/队列数量、扩展状态 key），点击打开模型/thinking 选择或状态详情；仅当 provider 能力支持时渲染。
3. 设置页：Pi 区域（MCP 管理入口/只读列表刷新、Pi 版本/路径状态、可选 worker 空闲时间/上限设置），不放用户凭证。
4. MCP 面板：见 4.8；工具清单默认折叠仅显示数量，支持搜索/展开（rea 234 工具）。
5. 会话操作：复用现有 fork/compact/close 入口，新增命名/stats/export 入口（若有）。
6. 所有新增用户文案（状态、MCP、分组标签、扩展 UI 提示）同步 8 个 locale 文件，更新 `TestCatalogKeyAndPlaceholderParity`；Light/Dark 截图验收。
7. 对非 Pi provider：无 `sourceInfo`/不支持能力时 UI 行为与现状一致。

---

## 6. 性能与资源预算

| 指标 | 目标/预算 |
| --- | --- |
| Worker 启动握手 | 10s 超时（本机扩展加载约 4s）；首次请求等待 ready；命令/状态缓存后查询 <100ms |
| Worker 常驻内存 | 实测基准：裸 111 MiB / 扩展无 MCP 184 MiB / 完整 worker 212 MiB；eager MCP 子进程约 468 MiB（当前配置），必须在会话/worker 回收时一并结束 |
| Warm worker 上限 | 默认 2（可配置 0=不限，按内存敏感度可设 1）；禁止照搬 pi-web 的 8（本机配置 8 个将达数 GB） |
| 空闲回收 | 默认 45s（30–60s 可配）；活跃标签/流持租约（TTL 45s、心跳续租、最多约 30 分钟）不回收 |
| MCP 检查 | `pi mcp list --json` 后台异步，约 1.35s（本机）；缓存 30–60s；单飞避免并发重复连接；面板打开/刷新触发 |
| 资源上限 | 关闭应用/线程/切 TUI 时确保 worker 与 MCP 子进程全部回收（进程组）；不残留进程；worker 峰值内存计入日志（debug 模式） |

pi-web 参考数据（用于校准设计，不是 Cove 直接复用）：空闲超时 10min、LRU 8、租约 TTL 45s/续租上限 120、shutdown 超时 5s、进程退出宽限 3s；其 lazy MCP 使 `read,bash` 会话 0 子进程、2 children→0 回收 16ms。Cove 因每 worker 进程成本高（Node + 扩展 + MCP 子进程），需要比 pi-web 更严格的 TTL/LRU。

---

## 7. 配置与数据模型变更（最小化）

- `agent.SlashCommand`：新增 `Source`、`SourceInfo`（omitempty/零值兼容）；`agent.Event`：新增扩展 UI/状态等事件（旧消费者忽略未知 kind）。
- 运行时状态：`Thread` 可增加 Pi 运行时字段（`piState`、`piStatuses`）或放入独立 UI state；**不写入 `config.SavedThread`**；`AvailableCommands` 保持运行时；MCP 列表/工具清单不持久化。
- `ExecRunner`：内嵌 `piPool`，实现 `Close()`/`CloseThread()` 扩展，与 `acpPool` 同层；`CloseThread` 现有调用点自然覆盖 TUI 切换与线程关闭。
- 可选配置：`Preferences` 如需要仅增加 Pi worker TTL/LRU/路径等可选字段（默认值兼容）；也可先用环境变量（`COVE_PI_IDLE_TIMEOUT_MS`、`COVE_PI_MAX_WARM`、`COVE_PI_BINARY`）避免提前改偏好 schema。
- **禁止**：修改 `internal/core`、`internal/remote`、`mobile` 协议；修改用户 Pi 配置文件；把 Pi 专属字段加入通用 `Runner` 接口。

---

## 8. 分阶段实施计划（含成本/收益）

| 阶段 | 内容 | 估算 | 收益/验收 |
| --- | --- | ---: | --- |
| **P0-1** | Pi worker 池（注册表/启动锁/10s 握手/扩展绑定屏障）、idle 45s/LRU 2/租约接口/关闭清理/进程组回收；`get_commands`/`get_state`/模型列表走 worker，修复 2s 超时与 4s 冷启动重复开销 | 2–3 人日 | 本机 Pi 1.10 不超时；二次查询 <100ms；关闭无残留子进程 |
| **P0-2** | `SlashCommand` source/sourceInfo 解析；`/` 菜单按 Skills/Extensions/Prompt 分组与来源标签；`builtin:mcp/llama` 标识；旧版回退 | 1–1.5 人日 | 36/36 命令分类正确；28 skills 可发现；其他 provider 不变 |
| **P0-3** | 扩展 UI：notify/setStatus/setTitle/set_editor_text/setWidget 事件与 UI 呈现；`get_state` 全字段状态更新 | 1–1.5 人日 | `/adaptive-compact`、`/mcp` 等有可见反馈；无 UI 阻塞 |
| **P1-1** | 结构化模型/thinking：`get_available_models`、`set_model`、`set_thinking_level`、状态芯片、模型选择器接入（失败回退 `--list-models`） | 1–2 人日 | cpa/cpa_local/acp/codebuddy 模型/思考可切换；不重启会话 |
| **P1-2** | 内置 MCP：只读面板（配置读取 + 异步 `pi mcp list --json` 刷新缓存）、CLI 管理操作（确认/项目 trust）、adapter 冲突与字段诊断 | 1.5–2.5 人日 | 面板展示 3 个 server/37+234 tools/disabled；刷新非阻塞；不改 `mcp.json` |
| **P1-3** | 会话/队列/压缩：set_session_name、fork/clone/switch、stats、export_html、compact 自定义指令、auto_compaction/abort_retry、steer/follow_up/clear_queue 入口 | 1–2 人日 | 对应 RPC 生效；命名不覆盖 CustomTitle；fork/压缩回归通过 |
| **P2** | 事件补全（extension_error、custom message/entry、bash_execution_update、agent_before_settle/turn）；版本兼容矩阵与诊断；可选 `--no-mcp` 轻量模式；i18n/截图/回归 | 2–3 人日 | mock 0.82/1.10 均通过；错误/自定义 entry 不丢不崩 |
| **P3（可选实验）** | lazy MCP：评估随附 Pi 扩展替换内置 MCP 或推动上游 RPC lazy/可达性钩子；特性开关隔离 | 独立评估 | 资源收益需覆盖维护成本后才启用 |

**合计**：P0+P1+P2 ≈ **9.5–15.5 人日**（加 1.5–3 人日验证约 11–18 人日，单人 2.5–4 周）。**ROI 最高为 P0-1/P0-2/P0-3**（修复升级回归 + 释放 28 skills/8 扩展可见性）；P1-2 MCP 面板对当前 271 tool 配置价值大但需遵守异步/缓存与资源预算；P3 默认推迟。

---

## 9. 测试与验证

### 9.1 自动化（无头/可控）
- 扩展 `TestHelperPi*` 风格 mock RPC 服务：
  - 1.10 fixture：延迟 4s 启动、`get_commands`（skill/extension/prompt/builtin/sourceInfo）、`get_state` 全字段、`get_available_models`、`set_model`/`set_thinking_level`、`steer`/`follow_up`/`clear_queue`、`compaction_*`、`extension_ui_request` 全方法、`extension_error`、custom message/entry。
  - 0.82 fixture：无 `clear_queue`/无 `mcp`/无 sourceInfo → 回退不报错。
  - 生命周期：并发启动去重、握手超时不误杀/超时报错、扩展绑定屏障、空闲 TTL、LRU 驱逐（只淘汰 idle）、租约保护与续租上限、先反注册后关闭、`session_shutdown` 超时兜底、进程组子进程清理（模拟挂起子进程）。
- MCP JSON/配置 fixture：chrome-devtools/rea/pi-dashboard、disabled、errors、234 tools 脱敏；无 `pi mcp` 时隐藏；刷新单飞/缓存/取消。
- UI 无头测试（`ui.NewTester`、Light/Dark、`app.DisableLiveTerminal()`、不 sleep）：`/` 菜单分组与来源、状态芯片、设置开关、MCP 面板、会话操作；既有测试全通过（仓库当前基线有 2 个既有失败：`TestComposerPopoversAnchorTightlyAboveTrigger`、`TestClickingToolFileRowOpensRightDiffPanel`，需区分）。
- i18n parity：8 locale 同步，`TestCatalogKeyAndPlaceholderParity` 通过。
- 命令：`bash -lc 'files=$(git ls-files -m -o --exclude-standard "*.go" | grep -v "^third_party/"); gofmt -l $files; CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test ./...'`（`third_party/mygo` 上游 Go 1.27 泛型方法导致全仓 gofmt 解析报错，排除）。

### 9.2 本机真实 Pi 1.10 冒烟
- `get_commands` 36 条分类正确；`/` 菜单 Skills(28)/Extensions(8，含 builtin `mcp`/`llama`)；
- `/adaptive-compact`、`/mcp` 等命令有可见反馈；
- MCP 面板：`chrome-devtools` connected 37、`rea` connected 234、`pi-dashboard` disabled；刷新后台执行不阻塞；`pi mcp add/remove/login/logout` 经确认后生效；`mcp.json` 哈希在仅查看/刷新时不变；
- 模型/thinking 切换（cpa_local/cpa/acp/codebuddy）通过 RPC；会话命名/fork/stats/export/compact；
- worker 行为：首轮启动约 4s 内成功；重复请求 <100ms；关闭窗口/线程/打开 TUI 后无残留 `pi`/`chrome-devtools-mcp`/`rea` 进程；
- 配置哈希保持不变（适配本身不写 Pi 配置）。

---

## 10. 风险、缓解与成本收益

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 4s 扩展启动 + worker 常驻内存（最高约 680 MiB） | 冷启动等待/内存上涨 | 10s 握手、缓存/预取、idle 45s、LRU 2、租约上限、可选 `--no-mcp`；debug 日志观测；不随附 8 个 warm worker |
| 内置 MCP 与 adapter 字段/实现冲突 | MCP 行为与预期不符 | 只读诊断提示（`imports`/`directTools` 被忽略、adapter filtered/loaded 冲突）；不自动改配置；`sourceInfo.source` 识别 builtin |
| `pi mcp list --json` 连接所有 server 的副作用/耗时 | 启动慢/进程瞬增 | 仅显式刷新/打开面板异步执行；单飞+缓存+超时取消；不自动周期轮询 |
| RPC 不支持 `ctx.ui.custom()` 等 | 扩展面板不可用 | 对话框/notify/status 中继；UI 提示到 Pi CLI/终端操作；记录限制 |
| Pi 版本漂移（pi-web 1.9 / CLI 1.10 / 0.82） | 方法/字段缺失 | 握手能力探测 + 旧版回退 + mock 多版本 fixtures；可配置 Pi 路径 |
| 业务/UI 入侵扩大 | UI 回归/维护成本 | 能力驱动 UI、Pi 逻辑集中在 agent 层、runtime-only 状态、首期不动 core/remote/mobile；P0 先验证最小闭环 |
| 随附 lazy MCP 扩展的维护耦合 | 上游 Extension API 变化 | 默认不做（P3 实验+feature flag）；优先推动上游 RPC lazy 钩子 |
| 基线测试失败干扰 | 验收噪声 | 明确 2 个既有失败与本方案无关，新测试独立文件；全量结果与基线对比 |

**收益汇总**：修复 Pi 1.10 升级后的命令发现超时/退出回归；28 skills + 8 扩展命令可见可搜；MCP 3 server/271 tools 状态透明且可管理；扩展命令有反馈；自定义 provider 模型/思考完整可用；会话能力对齐；长期结构与 Pi 官方 RPC 对齐，降低后续升级成本。

---

## 11. 完成定义（DoD）与待确认决策

### DoD
1. Worker 池：本机 Pi 1.10 下 4s 启动不超时；二次查询 <100ms；idle/LRU/租约/关闭回收无残留子进程；`CloseThread`/`App.Close` 覆盖。
2. `/` 菜单：Skills/Extensions/Prompt 分组与来源正确（36/36）；旧版/其他 provider 回退正常。
3. MCP：只读面板展示当前配置与按需检查结果；管理操作经确认且不改用户配置（除用户操作）；adapter 冲突/字段诊断可见。
4. 扩展 UI：notify/setStatus/setTitle/set_editor_text 有映射；对话框保持；`extension_error`/custom entry 不丢。
5. 模型/思考/会话控制通过 RPC；状态芯片/统计/命名/fork 正常；i18n parity；Light/Dark 截图通过。
6. 自动化 mock 0.82/1.10 + 生命周期测试通过；真实 Pi 1.10 冒烟通过；Pi 配置哈希在只读流程中不变。

### 待确认决策（实施前拍板）
1. Worker 默认参数：idle TTL 45s、LRU 2 是否接受（可按内存偏好暴露设置）。
2. 是否首期提供 `--no-mcp` 轻量会话模式；MCP 管理操作首期是否包含 add/remove/login/logout（只读面板优先）。
3. 目标 Pi 最低版本（建议 >=1.8 启用内置 MCP；<1.8 仅基础聊天）。
4. 是否将 Pi worker 池同时用于 bots/resident（放在 `ExecRunner` 默认即覆盖；需确认 bots 的 Pi 任务不依赖每 turn 重启隔离）。
5. 会话命名与 Cove `CustomTitle` 的优先级策略（建议不覆盖非空自定义标题）。
