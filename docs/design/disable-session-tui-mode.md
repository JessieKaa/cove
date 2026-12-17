# Cove 会话 TUI（交互式 CLI）模式关闭开关方案

状态：方案设计（未实施，不含代码改动）
范围：会话内 TUI / Interactive CLI 模式的全局开关（`ChatTab.ViewMode == 1`）
相关代码：`internal/ui/chat.go`、`internal/ui/tabs.go`、`internal/ui/runtime.go`、`internal/ui/tui_sync.go`、`internal/ui/contextmenu.go`、`internal/ui/goal_commands.go`、`internal/ui/remote_view.go`、`internal/ui/settings.go`、`internal/config/prefs.go`、`internal/i18n/locales/*`

---

## 0. 结论摘要

新增主机级偏好 `TUIEnabled`（默认开启，保持现有行为）。关闭后在 UI、启动恢复、异步新建 worktree、Goal 引导等所有入口统一禁止启动会话 TUI，并立即关闭当前已打开的 TUI PTY、把对应 tab 切回 Chat，同时仍通过现有 `syncThreadFromTUIAsync` 逻辑把 TUI 内产生的轮次合并回会话历史，避免丢消息。

开关只控制“会话 TUI 模式”。Chat 模式下的本地 CLI Agent runner 与底部终端托盘（`Ctrl+\``）属于独立功能，不受此开关影响。

---

## 1. 目标与非目标

### 1.1 目标

1. 提供一个可持久化的全局开关，用户可在设置中关闭“会话 TUI / 交互式 CLI 模式”。
2. 关闭后所有 TUI 入口隐藏或禁用，且运行时拒绝启动 TUI（不创建 PTY、不发起 CLI 进程）。
3. 关闭开关的瞬间处理已有 TUI：取消等待中的启动（`cancelTUIStart`）、关闭活跃 `AgentTerm`、把 `ChatTab.ViewMode` 归 0 并同步 TUI 中已产生的对话轮次。
4. 应用重启后保持关闭状态；启动恢复路径不会自动进入 TUI 视图。
5. 默认开启，旧偏好文件/旧会话数据无迁移成本；重新开启后恢复所有入口。
6. 覆盖桌面本地与远程/移动端展示一致性（远程 TUI 本就处于 unsupported 状态）。

### 1.2 非目标

- 不关闭 Chat 模式调用本地 `claude`/`codex` 等 CLI Agent 的能力（那是 Cove 核心工作流）。
- 不关闭底部终端托盘（`Ctrl+\`` 的独立终端）——如需一并控制，应另设独立开关，避免语义混淆。
- 不删除已保存的 `TUIStartedAt` / 会话历史数据，以支持重新开启后的恢复与历史同步。
- 不改变远程主机/移动端协议；仅同步本地偏好与 UI 行为。

---

## 2. 配置与数据模型

### 2.1 Preferences 字段

`internal/config/prefs.go` 的 `Preferences` 新增三态指针字段（与 `BotsResidentEnabled`、`MobileSyncEnabled` 风格一致）：

```go
TUIEnabled *bool `json:"tui_enabled,omitempty"`
```

默认值帮助函数：

```go
// TUIOn reports whether interactive CLI (TUI) mode is enabled (default true).
func (p Preferences) TUIOn() bool {
    return p.TUIEnabled == nil || *p.TUIEnabled
}
```

设计要点：
- 缺省（旧版 JSON 无该字段）解析为 `true`，保持现有行为。
- 显式写入 `false` / `true`；不引入新版本号或强制迁移。
- 字段命名使用正向语义 `tui_enabled`，避免双重否定。

### 2.2 App 状态与持久化

- `internal/ui/app.go`：
  - `App` 新增 `TUIEnabled bool`（`NewApp` 默认 `true`，与 `BotsResidentEnabled` 初始化方式一致）。
  - `ApplyPreferences` 读取 `p.TUIOn()`；`savePreferences` 写入 `TUIEnabled: &a.TUIEnabled`（注意构造 `config.Preferences` 时的指针字段，避免取局部变量地址出错）。
  - 新增统一方法 `setTUIEnabled(on bool)`：
    1. 若值未变化直接返回；
    2. 更新 `a.TUIEnabled`；
    3. 关闭时调用 `a.closeAllTUIModes()`（见 3.2）；
    4. 调用 `savePreferences()` + `markScreen()`/`markChat()`/`markSettings()` 触发 UI 刷新（保持现有信号粒度）。
- 偏好读取时机：`ConnectResident` 已在窗口创建前加载偏好；`WhenReady` 创建窗口后即保证 `a.TUIEnabled` 已生效，避免首帧闪现 TUI 入口。

---

## 3. 运行时行为

### 3.1 启动前守卫（运行时兜底）

统一入口 `internal/ui/runtime.go` 的 `ensureAgentTUI(th, restart)`：
- 开头检查 `if !a.TUIEnabled { return }`；不修改 `th.tuiUsed`/`th.tuiStartedAt`、不设置 `AgentTermCmd`、不调用 `openAgentTerminal`。
- 对 `restart == true`（TUI 内 Restart 按钮）同样拒绝。
- 异步路径 `createStandaloneWorktreeAsync(repo, th, openInTUI)`：即使调用时传入 `openInTUI=true`，在 goroutine 回调与最内层 `ensureAgentTUI` 均重新检查当前 `a.TUIEnabled`；关闭时按 `openInTUI=false` 空白会话创建。

### 3.2 关闭开关时的即时清理

新增 `App.closeAllTUIModes()`（在 UI 线程执行，可安全遍历全部 `Panes`/`Tabs`/`Threads`）：

1. 遍历所有 `pane.Tabs`：
   - 若 `tab.ViewMode == 1`：调用 `tab.cancelPendingTUISync()`，将 `tab.ViewMode = 0`，同步 `tab.ensureViewModeSig().Set(0)`（如已创建）。
   - 若 `tab.sessionLinkOpen` 打开则关闭它。
2. 遍历 `a.Threads` 中 `th.AgentTerm != nil || th.cancelTUIStart != nil || th.tuiUsed` 的线程：
   - 调用 `syncThreadFromTUIAsync(th, false)`（让 TUI 内已产生的轮次在关闭前触发一次捕获；若正有活跃 run，现有函数会自动跳过，不阻塞）。
   - 调用 `th.closeAgentTUI()`：取消 pending start、关闭 PTY、保留 `sessionRelease`、`cacheGeneration` 失效（复用现有实现，无需新逻辑）。
   - 记录需要等待释放的 `sessionRelease`，若需要可复用 `syncTUIThreadsBeforeClose` 的短超时同步流程或异步等待，不在 UI 线程长时间阻塞；关闭后通过 `markChat()` 刷新。
3. 清理完成后调用 `a.Sync()`/`markScreen()`，确保 TUI 视图卸载并切回 Chat（首帧不会重新挂载已关闭的 TUI）。

注意：
- `closeAgentTUI()` 会触发 PTY 子进程终止；避免在持有 `App` 锁或遍历 map 时调用，先收集列表再处理。
- 不重置 `th.SessionID`、不删除历史消息。
- 不因关闭开关而中断正在运行的非 TUI agent turn（`RunHandle` 保持运行，Chat 视图继续接收流式更新）。

### 3.3 启动与恢复路径

- 偏好加载后若 `TUIEnabled=false`：
  - `syncPendingTUIThreadsOnStartup()` 仍允许运行以只读方式捕获旧 TUI 轮次并合并历史（该路径不启动 PTY），但不得把任何 tab 的 `ViewMode` 恢复为 1。
  - 加载 tabs/layout 后强制所有 `tab.ViewMode = 0`（当前 `SavedTab` 不持久化 `ViewMode`，恢复默认即 0；需在 `restoreTabs`/`openTab` 处加防御性归零或依赖默认值，并在测试中固定该行为）。
  - `renderAgentTUIView` 不再被调用（`showTUI()` 在关闭时直接返回 `false` 作为第二道防线）。
- 关闭开关时仍在进行中的 `openAgentTerminal` 异步回调：回调内再次检查 `a.TUIEnabled`；若已关闭则立即 `th.closeAgentTUI()` 并丢弃结果，防止 PTY 泄漏。

### 3.4 重新开启

- 仅恢复 UI 入口；不自动把历史 tab 切回 TUI，不自动重启之前被关闭的 PTY。
- 之前强制切回 Chat 的 tab 保持 Chat；用户可手动选择 TUI。
- 偏好写回 `true` 后立即 `markChat()`/`markScreen()`。

---

## 4. UI 落点与交互

### 4.1 设置页开关

放在 `Settings → Chat`（`internal/ui/settings.go` 的 `renderSettingsChat`，已包含 `Show hook output`）：

- 标题/描述（新增 i18n key，8 个 locale 同步；示例文案）：
  - `settings.chat.tui`: `"Enable TUI / interactive CLI mode"`
    `"Allow switching a conversation to the terminal-based interactive CLI (TUI). Turning this off closes running TUI sessions and keeps conversations in Chat mode."`
  - 中文：`"启用 TUI / 交互式 CLI 模式"`；`"允许把会话切换到终端交互式 CLI（TUI）。关闭后会结束正在运行的 TUI 会话，并让对话保持在 Chat 模式。"`
- 控件：`components.Switch(pal, "sw-enable-tui", a.sig.tuiEnabled, label, func(on bool){ a.setTUIEnabled(on) })`。
- 搜索匹配关键词：`"tui"`, `"cli"`, `"interactive"`, `"terminal"`, `"终端"`, `"交互"`。
- 开关切换无需确认弹窗；关闭时若有活跃 TUI 会话，通过 toast 提示“已关闭 N 个 TUI 会话”（可选新增 `toast.tuiDisabledCount`，若新增需同步 8 locale；亦可复用现有 `toast.tuiStarted` 相关命名空间，首版可不加 toast）。

### 4.2 需要隐藏/禁用的入口

| 位置 | 现状 | 关闭时行为 |
| --- | --- | --- |
| `internal/ui/chat.go:916` 子头部 `Chat / TUI` Segmented | 始终渲染 | 不渲染该 Segmented（保留 Chat）；`modeSig` watcher 增加 `next == 1 && !a.TUIEnabled` 时回退到 0，防止外部信号写入 |
| `internal/ui/chat.go:1128`、`chat.go:984` TUI 相关提示/按钮 | 点击可进入 TUI | 不显示；`renderThreadSubheader` 的 TUI 分支不出现 |
| `internal/ui/contextmenu.go:718` 新建工作树菜单/弹窗 `newWorktree.openTUI` | 可选择 Open in Terminal | 隐藏该选项；`submitNewWorktreeModal` 忽略 `openInTUI=true` |
| `internal/ui/goal_commands.go:42,95` `goal.openTUI` 按钮/菜单项 | 可切换到 TUI | 隐藏按钮/菜单项；`goal.tuiOnly` 提示保留（或追加文本说明 TUI 已关闭，新增 i18n key 时同步 8 locale） |
| `internal/ui/remote_view.go:175` 远程分段的 TUI 项 | 已 `SegmentedWithDisabled` 标注 unsupported | 保持 disabled；若未来远程主机下发偏好，再按主机能力隐藏 |
| `internal/ui/tabs.go showTUI()` | 依据 `ViewMode == 1` | 增加 `if !a.TUIEnabled` 条件需通过 App 或调用点守卫（`showTUI` 是 `*ChatTab` 方法，可保持 `ViewMode` 归零并由调用处统一守卫；推荐在渲染入口 `chat.go` 与事件入口双重校验） |
| 键盘/命令面板/外部触发 | 当前无独立 TUI 快捷键 | 任何后续新增动作都走统一 `canEnterTUI()` 检查 |

`internal/ui/agents.go:240` 的 “New session” 打开的是空白快捷会话（`NewSessionQuick`），不属于 TUI，保持可用。

### 4.3 UI 文案与 i18n

- 新增 key 至少包括：`settings.chat.tui`、`settings.chat.tuiDesc`（如需要可加 `toast.tuiDisabled`）。
- 所有 8 个语言文件（`en`, `zh-Hans`, `zh-Hant`, `ja`, `ko`, `es`, `fr`, `de`）必须同步，通过 `TestCatalogKeyAndPlaceholderParity`。
- 关闭开关后不渲染 `chat.modeTUI`，因此无残余 TUI 入口文案。

---

## 5. 一致性与边界情况

1. **竞争条件**：
   - 用户在异步 `createStandaloneWorktreeAsync(openInTUI=true)` 完成前关闭开关：回调内检查 `a.TUIEnabled`，关闭时创建普通 Chat 视图，不再 `ensureAgentTUI`。
   - 用户正在 TUI 中运行 agent，关闭开关：`closeAllTUIModes` 取消 pending start/关闭 PTY、切回 Chat；正在运行的 `RunHandle`（Chat 模式的 run）不受影响；TUI 已写入的轮次在关闭前通过同步捕获合并。
   - 连续快速切换开关：`setTUIEnabled` 幂等；关闭清理只执行一次，开启不自动重启 PTY。
2. **数据安全**：
   - `closeAgentTUI` 现有逻辑会保留 `sessionRelease` 与 `cacheGeneration` 失效，确保后续 Chat turn 重新加载会话；不丢失会话 ID。
   - `TUIStartedAt` 旧数据保留：只读恢复路径仍可捕获历史；不新写。
3. **多窗口/多端**：
   - 偏好是主机级；桌面所有窗口共享（当前单主窗口场景）。远程 workspace 的 TUI 支持受远程主机限制；本地开关不改变远程协议。
   - 移动端无需改动；桌面关闭后不会新建 TUI，远程原本不支持 TUI。
4. **无头测试兼容**：
   - 现有测试（`TestCompactWindow...`、`DisableLiveTerminal` 等）默认 `TUIEnabled=true`，行为不变。
   - 新增测试中关闭 TUI 时通过 `app.DisableLiveTerminal()` 避免真实 PTY。

---

## 6. 测试与验收

### 6.1 单元测试（无头）

- `internal/config`：`TUIOn()` 缺省为 true、显式 false/true 解析、JSON 往返。
- `internal/ui`：
  1. 默认 `TUIEnabled=true`：Chat/TUI Segmented 可见，`ensureAgentTUI` 不因新 guard 改变现有 mock 测试。
  2. 关闭开关：`Settings → Chat` 的 Switch 状态更新；`chat.modeTUI` 不可见；`newWorktree.openTUI` 项不可见；`goal.openTUI` 不可见；再次开启后入口恢复。
  3. 关闭开关且存在 `ViewMode=1` 的 tab：tab 强制归 0、`renderAgentTUIView` 不挂载；mock 的 TUI term/ PTY 被 `closeAgentTUI` 调用；`tuiUsed`/历史同步行为符合预期。
  4. 偏好持久化：Save→Load 后 `TUIEnabled=false` 保持；旧 prefs JSON（无字段）解析为 true。
  5. 异步路径：模拟 `submitNewWorktreeModal(..., true)` 在关闭状态下不设置 `ViewMode=1`、不调用 `ensureAgentTUI`。
- i18n：`TestCatalogKeyAndPlaceholderParity` 通过。
- 复跑 `CGO_ENABLED=0 go build/vet/test ./...`；注意仓库基线已有 2 个 UI 测试失败（与本方案无关），需在验收记录中区分。

### 6.2 手工验证

| 场景 | 期望 |
| --- | --- |
| 默认设置启动 | 行为与当前一致，Chat/TUI 切换、New worktree 的 Open in Terminal、Goal Open TUI 均可正常进入 TUI |
| 设置中关闭 TUI 开关 | 入口立即消失；已打开的 TUI 被关闭并同步消息到 Chat；应用可继续正常 Chat 收发 |
| 关闭状态重启应用 | 保持关闭；旧 TUI 线程历史仍可显示；不自动打开 PTY |
| 关闭状态打开新建工作树弹窗 | 无 Open in Terminal 选项；创建后进入 Chat |
| 关闭后重新开启 | 入口恢复；之前 tab 保持 Chat 模式，手动可切回 TUI；不自动重启旧 PTY |
| Light/Dark 截图 | 设置开关行、关闭后的 chat header、新建工作树弹窗渲染正常 |

---

## 7. 实施拆点（未来代码改动清单）

| 文件 | 改动 |
| --- | --- |
| `internal/config/prefs.go` | 新增 `TUIEnabled *bool`、`TUIOn()`；补齐 prefs 测试 |
| `internal/ui/app.go` | `App.TUIEnabled` 字段、初始化/加载/保存；`setTUIEnabled`、`closeAllTUIModes` |
| `internal/ui/runtime.go` | `ensureAgentTUI`、`createStandaloneWorktreeAsync` 回调与异步启动 TUI guard；`syncPendingTUIThreadsOnStartup` 保持只读同步 |
| `internal/ui/chat.go` | 隐藏 Chat/TUI Segmented；`modeSig` watcher guard；`renderAgentTUIView` 防御 |
| `internal/ui/contextmenu.go` | 隐藏 `newWorktree.openTUI` 项 |
| `internal/ui/app.go` | `submitNewWorktreeModal` 忽略 `openInTUI` |
| `internal/ui/goal_commands.go` | 隐藏 `goal.openTUI` 按钮/菜单项 |
| `internal/ui/tabs.go`、`internal/ui/tui_sync.go` | 必要时补充 ViewMode 归零/同步路径 |
| `internal/ui/settings.go` | `renderSettingsChat` 增加 Switch 行与搜索关键词 |
| `internal/i18n/locales/*.json` | 8 个语言文件同步新增 key |
| `internal/ui/*_test.go`、`internal/config/prefs_test.go` | 新增无头测试与偏好测试 |

工作量估算：配置与运行时守卫 0.5–1 天；UI 入口与设置 0.5 天；关闭清理/同步逻辑与测试 1–1.5 天；i18n 与截图验证 0.5 天。

---

## 8. 风险与备选方案

| 风险 | 缓解 |
| --- | --- |
| 关闭开关打断 TUI 内未落盘输出 | 关闭前调用现有 TUI 同步并在 close 后走 `sessionRelease` 等待；PTY Close 前先取消 pending；若同步失败仍保留 `SessionID` 以便后续 Chat 重载 |
| 仅隐藏 UI 入口、其他路径仍可启动 | 统一 `ensureAgentTUI` + `createStandaloneWorktreeAsync` + 渲染入口多层 guard；`App.TUIEnabled` 为单一事实源 |
| 用户误关后找不到旧 TUI 会话 | 保留历史合并与 `SessionID`；重新开启后仍可在 Chat 看到全部轮次并手动切 TUI |
| 与“关闭本地终端托盘/CLI Agent”混淆 | 设置项标题明确 `TUI / interactive CLI mode`，描述说明只影响会话 TUI；其他能力另设独立开关 |
| 远程同步语义不清 | 首版仅桌面本地执行；远程 workspace 维持现有 unsupported；后续如需主机级策略，通过既有 status 同步字段下发 capabilities |

备选方案：若未来需要全局“禁用所有 CLI 与终端能力”（包括 Chat Agent 与终端托盘），可在本开关之上增加策略层 `Capabilities{AgentCLI, TerminalTray, SessionTUI}`，本方案的 `TUIEnabled` 作为其中一个子集，避免多个布尔值散落。
