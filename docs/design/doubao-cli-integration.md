# Cove 豆包 CLI（Doubao CLI）集成方案（修订版）

状态：方案设计（未实施，不含代码改动）
目标版本：官方 `@bytedance/doubao-cli`（本机实测 `2.40.2`，ACP v1）
参考文档：
- 豆包 CLI 命令参考：https://www.doubao.com/work/docs/zh-cn/articles/376493082444-cli-commands
- 在终端中使用豆包 CLI：https://www.doubao.com/work/docs/zh-cn/articles/870164132353-cli-terminal
- 快速上手：https://www.doubao.com/work/docs/zh-cn/articles/218099810377-cli-quick-start
- Orca 豆包 ACP 桥接插件：https://github.com/maolouis/orca-plugin-doubao（本地克隆走查 v0.4.2）
- 本机实测：`doubao 2.40.2`（Linux x64），`~/.local/bin/doubao` 为 npm wrapper 符号链接，原生运行目录 `~/.local/share/doubao_cli/app/current/doubao`

---

## 0. 结论摘要

豆包 CLI 当前版本已经具备成熟的可编程接入能力，Cove 应直接做成**原生 ACP Provider + 原生交互 TUI + 原生登录引导**，不引入 Orca 插件的 C shim，也不复制其非官方额度 Cookie 方案。

核心设计决策：

1. **Chat 模式走 ACP**：启动原生二进制 `doubao acp serve`，复用 Cove 现有 ACP v1 客户端、持久 worker 池、工具卡片、审批、会话恢复、模型/权限/effort 配置。
2. **协议差异在 Go 里适配**：当前 `2.40.2` 的 ACP 已直接支持四种模式（`default`、`auto`、`plan`、`bypass_permissions`）和 `session/set_mode`/`session/set_config_option`；无需 Orca 的 C shim。Cove 只需补少量 Provider 配置、模型/effort 同步、`-32002` 会话透明恢复和错误诊断。
3. **模型目录走 `doubao model list --json`**：`session/new` 也能返回模型列表，但 `sessionCapabilities` 只提供 `list`、不提供 `delete`，通用 ACP 模型探测会遗留空会话；用 CLI 结构化 `model list --json` 更合适。
4. **默认模型账号中立**：默认不传 `--model`，使用当前账号默认模型（实测为 id `9`，名称 `Auto`），模型列表按账号动态发现。
5. **登录采用 `doubao login --qr=png` 原生二维码弹窗**：参考 Orca 插件已验证的官方登录流程；取消/过期/刷新/换号隔离明确处理，不自动登出已有账号，不记录二维码或凭证。
6. **TUI 模式直接启动 `doubao`**：复用 libghostty-vt 嵌入终端；终端内 `/new`、`/resume`、`/skills`、`/permissions` 等命令保持原样。
7. **首期桌面端**：不改 `internal/core`/`internal/remote`/移动端 DTO；若移动端需要显示/选择豆包，再同步 iOS/Android Provider 枚举与解码。
8. **不做非官方额度/ Cookie 功能**：Orca 插件的额度面板依赖历史 Cookie 和未公开接口，其 README 也明确官方 CLI 暂无文档化机器可读 quota 授权；首期不复制，仅保留官方订阅页面引导。

---

## 1. 本机实测结果（2026-12-17，doubao 2.40.2）

### 1.1 安装形态与二进制位置

```text
/home/yujk01/.local/bin/doubao
  -> ~/.nvm/versions/node/v22.22.1/bin/doubao
  -> ~/.nvm/versions/node/v22.22.1/lib/node_modules/@bytedance/doubao-cli/scripts/run.cjs
```

- npm 包版本：`@bytedance/doubao-cli`，`doubao --version` 输出 `doubao 2.40.2`。
- 原生运行时：`~/.local/share/doubao_cli/app/current/doubao`（Linux XDG 数据目录；`manifest.json` 显示 `version: 2.40.2`、`target: linux-x64`）。
- 本次 ACP 功能探测全部直接使用原生二进制路径执行。
- 参考项目 README/worker 明确提示：npm wrapper 在无 TTY 子进程环境下可能挂起，因此**ACP/TUI/非交互自动化优先解析原生二进制**。
- 本机用 wrapper 对空输入管道测试 `doubao acp serve` 可响应 `initialize` 参数校验错误，但为规避 Node wrapper、更新检查提示和 stdio 继承问题，设计仍优先原生路径。

各平台原生目录（来自 Orca 插件与官方 runtime 脚本）：

| 平台 | 原生 CLI 目录 |
| --- | --- |
| Windows x64 | `%LOCALAPPDATA%\doubao_cli\app\current\doubao.exe` |
| macOS ARM64 | `~/Library/Application Support/doubao_cli/app/current/doubao` |
| Linux x64（本次实测） | `${XDG_DATA_HOME:-~/.local/share}/doubao_cli/app/current/doubao` |

### 1.2 登录状态与账号命令

本机已登录，未执行登录/登出/换号：

```text
$ doubao auth status
登录成功，账号已通过验证
用户 ID：<数字>
设备 ID：<数字>
```

```text
$ doubao auth status --verify
登录成功，账号已通过验证
...
```

- `auth status` 与 `auth status --verify` 均成功；不把真实用户/设备 ID 写入日志或 UI 之外的数据。
- `--service-status` 返回“服务任务状态：未开启……交互界面仍可能使用共享后台及 dispatch”。
- 登录命令：`doubao login --qr=small|full|png`；`--qr=png` 输出临时二维码图片路径（Orca 插件已验证）。
- 登出：`logout` 或 `auth logout`，**会停止当前账号下运行中的任务**。
- 账号命令与业务命令分离；查询帮助/版本无需登录，`model list`/`-p`/`acp serve` 等需要登录。

### 1.3 命令能力（`doubao --help` 摘要）

| 分类 | 命令 / 参数 | 说明 |
| --- | --- | --- |
| 交互 | `doubao` | 进入 TUI；支持 `/new /resume /exit /logout /model /permissions /skills /status /help` |
| 单次任务 | `-p <prompt>`、`-p -` | `-p -` 从管道读取非空 UTF-8 提示词，最多 1 MiB，最终提示词最多 262,144 码点 |
| 模型列表 | `model list [输出选项]` | 支持 `--json/--output-format`，返回模型、ID、可用 effort 和默认 effort |
| 会话管理 | `--list`、`--all`、`--limit`、`--cursor`、`-c`、`--resume`、`--export`、`delete`、`rename` | 跨目录/跨设备会话；`--export` 固定输出 `[{query,response}]` JSON 数组 |
| 服务 | `--service-start`、`--service-stop`、`--service-status`、`--service-restart` | 设备级后台服务，非 Cove 集成接口 |
| 工作目录 | `-C <目录>` | 会话工作目录；可放业务参数前后，每次仅一次 |
| 模型/强度 | `--model <ID或名称>`、`--effort <none|minimal|low|medium|high|xhigh|max>` | 名称需唯一匹配；实际档位以模型列表为准 |
| 任务权限 | `--permission-mode <ask_always|ask_risky|always_allow>` | 用于 `-p` 等任务命令；另有 `--dangerously-bypass-approvals-and-sandbox` |
| 输出 | `--output-format text|json|stream-json`、`--json` | 用于 `-p`、`--list`、`model list` |
| ACP | `acp serve` / `--acp` | ACP v1 JSON-RPC stdio；需先登录 |

> 注意两套权限词表不同：
> - 任务命令 `-p` / `--permission-mode`：`ask_always`、`ask_risky`、`always_allow`
> - ACP 服务 `doubao acp serve --permission-mode`：`default`、`auto`、`plan`、`bypass_permissions`
>
> Cove 做 ACP 集成时使用 ACP 模式 ID；不要把两套值混用。

### 1.4 `doubao acp serve` 实测

#### 启动参数（`doubao acp --help`）

```text
doubao acp serve [选项]
  --model <ID或名称>
  --effort <推理强度>
  -C <目录>
  --permission-mode <default|auto|plan|bypass_permissions>
  -y, --yolo
```

- 需在单独终端完成 `doubao login`。
- 当前本机直接启动 `~/.local/share/doubao_cli/app/current/doubao acp serve`，在 stdin/stdout 上完成 JSON-RPC 交互，关闭 stdin 后进程正常退出。
- `initialize` 参数需要非空 `clientInfo.name`（仅 `protocolVersion` 时收到 `-32602: Product name is required. Provide a non-empty clientInfo.name in initialize.`）。Cove 现有 ACP 客户端已发送 `clientInfo: {name:"cove", version:"1.0.0"}`，满足要求。

#### `initialize` 实测响应

```json
{
  "protocolVersion": 1,
  "agentInfo": { "name": "doubao", "version": "2.40.2" },
  "agentCapabilities": {
    "loadSession": true,
    "sessionCapabilities": { "list": {} },
    "promptCapabilities": {},
    "mcpCapabilities": {},
    "_meta": { "_ext/session/executing_session": { "v": 1 } }
  },
  "authMethods": [],
  "_meta": { "workspace": "<cwd>" }
}
```

关键点：

- `loadSession: true`，支持 `session/load` 续接。
- `sessionCapabilities` 只有 `list`，**没有 `delete`**；Cove 通用 ACP 模型探测 `probeACPModelsInDir` 每次 `session/new` 建空会话，若直接用于豆包可能积累无法清理的会话。应改用 `doubao model list --json`。
- `authMethods: []`，认证依赖先执行 `doubao login`；ACP 初始化/会话建立失败需映射到明确登录引导。

#### `session/new` 实测响应

```json
{
  "sessionId": "<UUID>",
  "modes": {
    "currentModeId": "default",
    "availableModes": [
      { "id": "default", "name": "Always ask" },
      { "id": "auto", "name": "Ask when risky", "description": "..." },
      { "id": "bypass_permissions", "name": "Allow all" },
      { "id": "plan", "name": "Plan" }
    ]
  },
  "configOptions": [
    {
      "type": "select",
      "id": "_permissions",
      "name": "Permissions",
      "currentValue": "ask_always",
      "options": [
        { "value": "ask_always", "name": "Always ask" },
        { "value": "ask_risky", "name": "Ask when risky" },
        { "value": "always_allow", "name": "Allow all" }
      ]
    },
    {
      "type": "select",
      "id": "model",
      "name": "Model",
      "category": "model",
      "currentValue": "9",
      "options": [
        { "value": "9", "name": "Auto" },
        { "value": "seed-2-2-preview", "name": "豆包 2.2 Turbo" }
      ]
    },
    {
      "type": "select",
      "id": "effort",
      "name": "Reasoning effort",
      "category": "thought_level",
      "currentValue": "medium",
      "options": [
        { "value": "low", "name": "Low" },
        { "value": "medium", "name": "Medium" },
        { "value": "high", "name": "High" }
      ]
    }
  ],
  "models": {
    "currentModelId": "",
    "availableModels": [
      { "modelId": "9", "name": "Auto" },
      { "modelId": "seed-2-2-preview", "name": "豆包 2.2 Turbo" }
    ]
  }
}
```

实测还收到 `session/update` 的 `available_commands_update`，包含内置命令与本地 skills，例如：

```json
{
  "sessionUpdate": "available_commands_update",
  "availableCommands": [
    { "name": "init", "description": "Inspect the project and create or update AGENTS.md.", "input": { "hint": "" } },
    { "name": "review", "description": "Review a merge request and provide structured feedback.", "input": { "hint": "merge_request_url_or_number" } },
    { "name": "compact", "description": "Compact the current conversation." },
    { "name": "frontend-design", "description": "...", "input": { "hint": "" } },
    { "name": "<local-skill>", "description": "从用户全局/工作区 skills 目录扫描到的 skill 命令（名称随用户配置变化）" }
  ]
}
```

说明：

- ACP 当前实际公告 **4 个模式**：`default` = Always ask，`auto` = Ask when risky，`plan` = Plan，`bypass_permissions` = Allow all。Orca 插件的 README 基于旧版本只提到 3 个模式并注入假 `auto`；当前 `2.40.2` 已原生包含 `auto`，Cove 不需要伪造模式。
- `configOptions` 同时公告 `_permissions`（任务权限值）与 `modes`（ACP 模式）。`_permissions` 没有 `category:"mode"`，与 Cove 通用 `configureACPSession` 的 mode 路径兼容（直接调用 `session/set_mode`）。
- `models.currentModelId` 为空，但 `configOption model.currentValue = "9"`；Cove 模型默认选择应参考 configOption / `model list` 的 `is_default`，不能只看 `currentModelId`。
- `session/new` 会加载工作目录及全局 skills 并广播命令；Cove 的 ACP `available_commands_update` 解析器可以直接展示（现有 `SlashCommand` 需保留 `input.hint`/来源信息，豆包不提供 source 时按 ACP 命令展示）。
- 本次探测创建的空 ACP 会话 ID 为 UUID；CLI `--list` 中的 session ID 为数字 ID，两者交互关系仍需实测，不能假设可直接互传。

#### `session/set_mode` 与 `session/set_config_option` 实测

1. `session/set_mode {modeId:"auto"}`：
   - 广播 `session/update: current_mode_update {currentModeId:"auto"}`；
   - 随后广播 `config_option_update`，`_permissions.currentValue` 更新为 `ask_risky`。
2. `session/set_mode {modeId:"plan"}`：
   - 广播 `current_mode_update {currentModeId:"plan"}`；
   - `_permissions` 变为 `"Plan uses Always ask. Leave Plan mode before changing permissions."`，只保留 `ask_always`。
3. `session/set_config_option {configId:"effort", value:"high"}`：
   - 成功更新 `effort.currentValue = "high"`，并返回/广播更新后的 `configOptions`。
4. `session/set_config_option {configId:"model", value:"seed-2-2-preview"}`：
   - 成功更新 `model.currentValue`，并返回/广播更新后的 `configOptions`。
5. 在 Plan 模式直接 `session/set_config_option {configId:"_permissions", value:"ask_risky"}`：
   - 返回 `-32602 "Invalid params: Leave Plan mode before changing permissions."`。

设计结论：

- Cove 权限切换统一走 `session/set_mode`（`default` / `auto` / `plan` / `bypass_permissions`），由 CLI 同步 `_permissions`；**不要直接写 `_permissions` configOption**，避免 Plan 模式冲突和状态不一致。
- 模型/effort 走 `session/set_config_option`（id `model` / `effort`）；Cove 现有 `configureACPSession` 已能识别 `category:"model"` 和 `category:"thought_level"` 的 select 配置项，实测响应也包含 `configOptions`，可直接复用。
- 必须在 `session/prompt` 之前等待 `set_mode`/`set_config_option` 的 RPC 回复，避免豆包返回 session busy；Cove 的 `configureACPSession` 顺序已满足。
- `plan` 属于只读模式，必须保留 Cove 的 `requiredReadOnlyACPMode` 保护，不能被通用的“mode unavailable”回退逻辑静默放弃。

### 1.5 `doubao model list --json` 实测

命令：

```text
doubao model list --json
```

- 进度/诊断日志位于 stderr（或混入终端显示），stdout 最终结果行是 JSON：

```json
{
  "type": "result",
  "subtype": "success",
  "is_error": false,
  "result": {
    "type": "model_list",
    "models": [
      {
        "id": "9",
        "name": "Auto",
        "is_default": true,
        "efforts": ["low", "medium", "high"],
        "default_effort": "medium"
      },
      {
        "id": "seed-2-2-preview",
        "name": "豆包 2.2 Turbo",
        "is_default": false,
        "efforts": ["low", "medium", "high"],
        "default_effort": "high"
      },
      {
        "id": "person-deepseek-v4-1-flash-261017",
        "name": "DeepSeek V4.1 Flash",
        "is_default": false,
        "efforts": ["low", "medium", "high", "xhigh", "max"],
        "default_effort": "high"
      }
    ]
  }
}
```

实测 20 个模型，包含：

- 默认 `Auto`（id `9`），`is_default: true`，efforts `low/medium/high`，默认 effort `medium`。
- 豆包/DeepSeek/Kimi/GLM/Qwen/MiniMax/Step/MiMo 等模型；不同模型的 efforts 范围不同（如 `low/medium/high`、`low/medium/high/xhigh/max`、`low/high/xhigh`、`low/high/max`）。
- 结构稳定，适合直接解析为 Cove `ModelChoice` + 每模型 effort 选项。

### 1.6 非交互 `-p --output-format stream-json` 实测

命令（临时目录，简单文本提示，使用 `--permission-mode ask_risky`）：

```text
doubao -C <tmpdir> -p "只回复两个字符：OK" --output-format stream-json --permission-mode ask_risky
```

stdout 为 4 行 JSONL：

```json
{"type":"system","subtype":"init","session_id":"<numeric>"}
{"type":"stream_event","session_id":"<numeric>","message_id":"<id>","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"OK"}}}
{"type":"assistant","session_id":"<numeric>","message":{"id":"<id>","role":"assistant","content":[...]}}
{"type":"result","subtype":"success","is_error":false,"session_id":"<numeric>","result":{"type":"text","content":"OK"},"log_id":"...","message_id":"...","tool_calls_truncated":false}
```

stderr 为约 28 行 `[cli-chat] {level,eventName,...}` 运维日志（`im_task_started`、`SSE_*`、`cli_task_finished` 等）。

结论：

- 非交互 `stream-json` 结构与 Claude/Codex 风格相似，但本次只验证了纯文本单轮；工具调用、权限询问、thinking、usage 的 JSON schema 尚未采样，首期仍应以 ACP 为主。
- `session_id` 为数字 ID；可通过 `doubao delete <session_id> --yes` 删除（本次探测会话已删除）。
- 非交互 URL/提示词参数需严格传 argv；`-p` 的提示词作为一个完整参数传入，含空格需引号（Go `exec.Command` 直接传参即可）。
- ACP 会话 ID 为 UUID，与 CLI `-p`/`--list` 数字 session_id 的对应关系尚未证实；不要混用两套 ID。

### 1.7 `--list --json` 与 `--export`

`doubao --list --limit 2 --json` 实测 stdout 为单行结果：

```json
{
  "type": "result",
  "subtype": "success",
  "is_error": false,
  "result": {
    "type": "session_list",
    "count": 2,
    "sessions": [
      { "session_id": "<numeric>", "title": "...", "updated_at": "2025-10-24T15:03:02+08:00" },
      { "session_id": "<numeric>", "title": "...", "updated_at": "2026-12-09T23:39:42+08:00" }
    ],
    "next_cursor": "<opaque>",
    "has_more": true
  }
}
```

- 会话历史 JSON 可解析；`--export <session-id>` 帮助说明固定输出 `[{query,response}]` JSON 数组（本次未对真实会话导出）。
- 可作为后续历史导入/导出功能的数据源，但需先确认 ACP UUID 与 CLI 数字 ID 的映射问题；首期不做自动历史合并。

### 1.8 参考项目（Orca 桥接插件）验证的有效经验

项目：`https://github.com/maolouis/orca-plugin-doubao` v0.4.2

| 经验 | 内容 | Cove 是否采用 |
| --- | --- | --- |
| 原生二进制优先 | 不直接信任 npm wrapper；定位 `.../doubao_cli/app/current/doubao[.exe]` | 采用 |
| ACP 模式翻译 | Orca 只发 `set_config_option(mode)` 且期望 `auto`，shim 转 `set_mode` 并伪造 mode 选项 | 不采用 shim；Cove 直接调用 `session/set_mode`，使用真实 `auto` |
| 多余 argv 忽略 | Orca Kimi 槽位会传 `acp`/`--dangerously-skip-permissions`，豆包拒绝未知参数 | 不传额外参数；Cove 直接控制 `acp serve` |
| 版本伪装 | Orca 要求 Kimi >=2.5.0，shim 返回 `kimi, version 2.5.1` | 不采用；Cove 不伪造版本 |
| `session/delete` 兼容 | Orca 模型探测依赖 delete，shim 返回 `{}` 兜底 | 不采用；Cove 用 `model list --json`，不依赖 ACP delete |
| `-32002` 会话恢复 | 共享后台服务重启导致 `session/prompt` 返回 Resource not found 时，`session/load` 后重试一次 | 采用，需在 Go ACP 层实现 |
| 模型默认与失效回退 | 默认不传 `--model`；显式模型被拒后不带 `--model` 重试一次，不循环 | 采用，按 ACP/CLI 错误映射 |
| effort 时序 | 必须在 prompt 前等待 effort 切换完成；模型不支持的档位向下选最近可用档位 | 采用 |
| 登录流程 | `doubao login --qr=png` 捕获 PNG 路径、原生展示、取消/过期/刷新、30s auth 缓存、换号需确认 | 采用（Cove 原生 UI） |
| 账号隔离 | 换号前关闭旧的豆包子进程/worker；清除旧模型/usage 缓存；新账号要求新会话 | 采用 |
| 环境变量隔离 | 从共享豆包子进程剥离调用方 per-chat 身份变量，避免共享服务串会话 | 采用（不传 Cove per-thread 身份变量） |
| watchdog | 无输出告警、可选 abort、工具活跃期延长、崩溃快速熔断、stderr 诊断（如 `auth_unavailable`） | 采用轻量 Go 实现，首期不照搬 C shim |
| 非官方额度 | Cookie、quota API、`package_entitlement_groups` 解析，README 也标注无官方授权来源 | 首期不采用 |
| 安装/诊断 | npm 安装与更新提示、平台限制、运行时硬链接诊断 | 采用安装/更新基础；硬链接诊断列为低优先级可选 |

---

## 2. 目标与非目标

### 2.1 目标

1. 将豆包 CLI 注册为 Cove 内置 Provider（`ProviderDoubao = "doubao"`，名称 `Doubao` / `Doubao CLI`）。
2. Chat 模式通过 `doubao acp serve` 实现流式回复、工具调用、权限审批、模型/effort 切换和会话恢复。
3. TUI 模式通过 `libghostty-vt` 启动 `doubao`，支持本地 `/new`、`/resume`、`/skills`、`/permissions` 等原生交互。
4. 正确发现模型、默认模型、模型级 effort 范围和权限模式；模型/effort 失效可安全回退。
5. 登录采用原生二维码弹窗，支持登录状态探测、取消、刷新、过期处理；账号切换有明确确认与会话隔离。
6. 对豆包共享服务重启导致的 `-32002 sessionNotFound` 做透明恢复。
7. 保持纯 Go、`CGO_ENABLED=0`；不引入 Node 运行时依赖、C shim 或 WebView。
8. 不记录二维码/凭证/完整对话流量；错误信息可诊断且不暴露敏感数据。

### 2.2 非目标

- 不复制 Orca 插件的 C shim 二进制或 Kimi 槽位伪装。
- 不做豆包网页/桌面 Cookie 抓取、额度查询、自动续期或非官方 quota 面板。
- 首期不实现移动端 Provider 枚举与远程 Provider 同步（按需第二阶段）。
- 首期不实现豆包历史会话自动导入；`--list --json`/`--export` 仅作为后续数据源。
- 不依赖 `--service-start` 后台服务作为本地编程接口。
- 不在首期实现 ACP `session/delete` 伪造/写操作；不删除用户豆包历史。
- 不自动执行 `doubao login`/`logout`/更新等改变账号或中断运行任务的操作；需用户明确触发。

---

## 3. 目标架构

```text
Cove UI (Agents/Settings/Chat/Composer)
  └─ internal/agent ProviderDoubao
       ├─ ACP Client (纯 Go) ──> 原生 doubao acp serve
       │     ├─ initialize / session/new / session/load
       │     ├─ session/set_mode
       │     ├─ session/set_config_option (model / effort)
       │     ├─ session/prompt / cancel
       │     ├─ available_commands_update -> Cove slash commands
       │     └─ -32002 -> session/load -> retry prompt once
       ├─ Model catalog: doubao model list --json
       ├─ Auth/Login: auth status / login --qr=png / logout
       └─ TUI: BuildInteractiveCommand -> doubao（libghostty-vt）
```

### 3.1 Provider 注册点

| 模块 | 需要修改的内容 |
| --- | --- |
| `internal/agent/types.go` | 新增 `ProviderDoubao`；`BinaryName` 返回 `doubao`；加入 `cliProviders`；`DetectCLIs` 识别原生路径/覆盖路径 |
| `internal/agent/acp_cli.go` | 新增 `ProviderDoubao` 的 `acpConfig`：`Label: "doubao acp serve"`、`ProviderName: "Doubao"`、`Args: []string{"acp", "serve"}` |
| `internal/agent/acp_sessions.go` | 将 `ProviderDoubao` 加入持久 ACP 能力集合（使用 `session/load` 恢复） |
| `internal/agent/acp.go` / `acp_pool.go` | 复用现有 RPC、模式/配置、流式事件；补充豆包 `-32002` 重试、模型默认/回退、effort 约束 |
| `internal/agent/models.go` / `acp_models.go` | 豆包模型目录优先调用 `doubao model list --json`，避免 `session/new` 空会话探测 |
| `internal/agent/permissions.go` | 定义豆包模式 ID/标签/危险标记/默认模式及别名映射 |
| `internal/agent/interactive.go` | `BuildInteractiveCommand` 支持豆包原生 TUI |
| `internal/agent/install.go` / `update.go` | npm 包 `@bytedance/doubao-cli` 安装/更新规格、Node>=18 与平台限制、原生路径探测 |
| `internal/agent/auth.go`（或新增 doubao_auth.go） | `auth status` 解析与 30 秒缓存、二维码登录进程管理 |
| `internal/ui/model.go` / `icons.go` | `ProviderDoubao` 加入 `availableModels`；官方品牌图标；描述 key |
| `internal/ui/settings.go` / `runtime.go` | 登录二维码弹窗/账号状态；打开头部 IDE 等入口无需特殊逻辑（复用外部编辑器配置） |
| `internal/i18n/locales/*.json` | Agent 描述、权限/模型/登录/错误文案（8 语言） |
| 测试 | synthetic ACP server、fake CLI (`model list`/`auth`/`login`/`stream-json`)、UI headless 测试 |

### 3.2 原生二进制解析优先级

建议顺序：

1. 用户显式配置路径（如需新增设置项/环境变量 `COVE_DOUBAO_BINARY`；兼容 `DOUBAO_ACP_CLI_EXE` 测试覆盖）。
2. 平台原生位置：
   - Windows：`%LOCALAPPDATA%\doubao_cli\app\current\doubao.exe`
   - macOS：`~/Library/Application Support/doubao_cli/app/current/doubao`
   - Linux：`${XDG_DATA_HOME:-~/.local/share}/doubao_cli/app/current/doubao`
3. PATH 中的 `doubao`（兼容用户/测试路径），但启动 ACP 前应验证其版本/入口，并优先原生目标；如果只有 npm wrapper，需评估无 TTY 风险并在启动失败时给出明确错误。
4. 通过能力探测缓存结果：`version`、`acp serve` 支持、`model list --json` 支持、`login --qr=png` 支持；探测在后台线程，带超时，不阻塞 UI 帧。

---

## 4. 权限模式设计（按实测修订）

### 4.1 ACP 模式映射

实测 `session/new.modes.availableModes`：

| Cove 模式 ID | ACP modeId | 英文标签 | 中文标签 | 危险标记 |
| --- | --- | --- | --- | --- |
| `default` | `default` | Always ask | 始终询问 | false |
| `auto` | `auto` | Ask when risky | 按需询问 | false |
| `plan` | `plan` | Plan | 计划/只读 | false（只读保护） |
| `bypass_permissions` | `bypass_permissions` | Allow all | 全部允许 | true |

- 默认模式优先 `default`（始终询问）。
- `auto` 对应 `_permissions.currentValue = ask_risky`；`default` 对应 `ask_always`；`bypass_permissions` 对应 `always_allow`；`plan` 强制 `ask_always` 且禁止改权限。
- `IsAutoApproveMode`: 仅 `bypass_permissions` 视为自动批准；`auto` 仍需风险操作确认，不能误判为自动批准。
- `NormalizePermissionMode`: 将跨 Provider 的 `ask/plan/bypass/full-access` 等别名映射到上述四个 ID。
- 若用户选择 `plan`，Cove 的 read-only 模式校验必须生效；禁止静默降级到可写模式。
- 模式切换前若当前是 `plan`，先切换到目标非 plan 模式，再设置 `_permissions`（实际上 Cove 只调用 `set_mode` 即可，由 CLI 处理）。

### 4.2 TUI 与非交互命令的权限差异

- TUI：使用交互 `/permissions`（始终询问/按需询问/全部允许）；不向 `doubao` 命令行传 `--permission-mode`，除非实测交互模式接受并生效（文档将 `--permission-mode` 列在任务选项下）。
- `-p` 非交互：`--permission-mode` 使用 `ask_always|ask_risky|always_allow`，与 ACP mode ID 词表不同；若未来做 one-shot fallback，需要单独映射。
- ACP：`session/set_mode` 使用 `default|auto|plan|bypass_permissions`，不要在 ACP 中发送 `--permission-mode ask_*` 词表。

---

## 5. 模型与推理强度设计

### 5.1 模型目录

优先使用：

```text
doubao model list --json
```

- 解析 stdout 中最终 `type:"result"` JSON；忽略 stderr 的 `[cli-chat]` 日志行。
- `result.models[]` 字段：
  - `id`：模型 ID（保存/发送用，例如 `9`、`seed-2-2-preview`）
  - `name`：展示名称（如 `Auto`、`豆包 2.2 Turbo`）
  - `is_default`：账号默认模型
  - `efforts`：该模型合法 effort 列表
  - `default_effort`：该模型默认 effort
- 不硬编码模型列表，不假设模型 ID 跨账号固定。
- `session/new` 的 `models.availableModels` 与 `configOptions[model]` 作为运行期校验/同步：若 CLI 目录与 ACP 不一致，以 ACP session 当前公告的 options 为准（并刷新 UI 缓存）。

### 5.2 默认模型与模型失效

- 默认配置不传 `--model` 启动 ACP；让账号选择默认模型（实测 ACP default 对应 model `9`/`Auto`）。
- 若用户显式选择模型：
  1. 通过 `session/set_config_option {configId:"model", value:modelID}` 应用并等待回复；
  2. 若返回未知/不可用模型错误，则回退到当前账号默认模型（`is_default` 或 ACP `currentValue`）一次，记录诊断；
  3. 不能循环重试或卡死整个 turn；回退后更新 UI 选中模型并提示用户。
- `currentModelId` 可能为空字符串；默认选中逻辑使用 `configOption("model").currentValue` / `is_default`，不要依赖空字符串。

### 5.3 Effort（推理强度）

- 每个模型合法 effort 不同（实测有 `low/medium/high`、`low/high/xhigh`、`low/medium/high/xhigh/max` 等）。
- 切换模型后，把当前 effort 约束到模型支持的档位：
  - 若请求档位存在则使用；
  - 若不存在，按预定义等级顺序降级到最近可用档位（或模型 `default_effort`，实现时固定策略并在测试中覆盖）；
  - 更新 UI 选项，不发不合法值。
- 设置 effort 使用 `session/set_config_option {configId:"effort", value:<effort>}`；必须在 `session/prompt` 前完成并等待回复。Cove 现有 `effortConfigOption` 已识别 `category:"thought_level"` 的 select 配置项，需验证它与豆包的 `id:"effort"` 配合。
- 记录提示：若服务端只返回 `config_option_update` 但无 configOptions 的异常情况，按现有 ACP 兼容策略处理。

### 5.4 Slash 命令 / Skills

- ACP 实测会发送 `available_commands_update`，包含 `init`、`review`、`compact` 及本地 skills（如 `frontend-design`、`karpathy-guidelines` 等，取决于扫描到的 skill 目录）。
- Cove 更新现有 ACP command 解析，保留 `name`、`description`、`input.hint`；若豆包未提供 `source/sourceInfo`，按内置/skill 规则展示，不丢弃命令。
- 终端 TUI 专属命令（`/new`、`/resume`、`/exit`、`/logout`、`/model`、`/permissions`、`/skills`、`/status`、`/help`）不得作为普通 prompt 发送给 ACP；`/model`、`/permissions` 由 Cove 控件承担，`/new/resume` 由会话管理承担，`/skills` 在 TUI 保留。
- 豆包会读取当前目录 `AGENTS.md` 并扫描全局/工作区 skills 目录（`~/Doubao/skills`、`~/.agents/skills`、`~/.codex/skills`、`~/.workbuddy/skills`、`~/.claude/skills`、`~/.trae/skills`、`~/.gemini/skills` 及工作区对应目录）；Quick Chat/不同 worktree 目录会造成发现的 skills 不同，文档与 UI 应说明。

---

## 6. ACP 会话生命周期与恢复

### 6.1 会话创建 / 持久化

- 使用 Cove ACP pool（`startACPWithPool`），`supportsACPCLISessions` 纳入 `ProviderDoubao`；复用 `acpSessionPool` 的 idle/LRU/lease/shutdown 机制。
- 保存 ACP `sessionId`（UUID）到 Thread.SessionID；重启/恢复时通过 `session/load`（`loadSession: true`）恢复。
- 不把 `doubao --list` 的数字 session ID 自动当 ACP session ID 使用；两者关系需进一步验证（见开放问题）。
- 首次 `session/new` 的 `cwd` 使用 thread 的 `WorktreePath`/QuickDir；需要 `-C` 时以 ACP 参数或进程 cwd 同步，避免 cwd 与目录不一致（pinned 行为需测试）。

### 6.2 `-32002 Resource not found` 透明恢复

参考 `orca-plugin-doubao/docs/prompt-session-recover.md`，豆包共享后台重启会丢活跃会话，但本地记录仍在：

1. 在 `ProviderDoubao` 的 `session/prompt` 调用处捕获 RPC error code `-32002`（或 message `Resource not found` / `sessionNotFound`）。
2. 保存当前 `sessionId`、`cwd`、原 prompt blocks/req 信息。
3. 向同一 ACP 进程发送 `session/load {sessionId, cwd, mcpServers:[]}`（参数名和必填项需按 ACP/豆包实测）。
4. load 成功后，用原始 prompt blocks 重发 `session/prompt` 一次，保留 Cove 原请求回调/事件流；重试失败则原样返回错误。
5. 只重试一次，防止服务故障时形成重试风暴。
6. 不吞掉首次 streaming 更新；若重试前已经收到了部分输出，需要决定保留已展示文本或标注恢复，默认保留已收到内容并继续。

### 6.3 模型失效与进程故障

- ACP 子进程退出/崩溃：
  - 返回明确错误并释放 pending 请求；
  - 复用现有 `agentProcess`/进程组回收；
  - 可加轻量熔断：短时间内连续快速退出 N 次停止自动重启，展示 last stderr 摘要（如 `auth_unavailable` → 引导登录），避免重启风暴。
- 无输出 watchdog（可选但推荐）：
  - 默认仅告警不发杀进程；参考 shim 的 `warn=180s`、工具调用 `tool_call`/`tool_call_update` 活跃期延长、`abort` 可配置关闭；
  - 不改写豆包协议，不注入假 `session/update`；通过 Cove `EventLog`/状态展示告警；超过阈值时由用户取消或按配置中止。
- 完整 ACP 流量日志默认关闭，仅在诊断开关（如 `COVE_DOUBAO_ACP_LOG_FULL=1`）开启并限长/轮转；不记录 QR/凭证/用户输入密钥。

---

## 7. 登录、账号切换与认证状态

### 7.1 Auth status

- 命令：`doubao auth status`（日常状态探测）与 `doubao auth status --verify`（登录完成后/用户手动验证）。
- 参考插件经验：避免频繁并发 `--verify`（在线验证冲突/超时会返回临时错误）；默认使用本地 `auth status`，结果缓存约 30 秒，force 时强制刷新。
- 输出文本解析（多语言）：
  - 成功关键词：`登录成功`、`已通过验证`、`logged in`；
  - 未登录/失效：`未登录`、`尚未登录`、`expired`、`logged out`、`not logged in`；
  - 用户 ID：`用户 ID/User ID` 后的数字（只用于去敏展示/账号变更检测，不持久化到日志）；
  - 临时冲突/超时（`conflict`、`无法在线复核`、`稍后重试`、`timeout`）归类为 `unknown`，不误报未登录。
- 认证状态显示：已登录（可显示脱敏 `<user id>` 后四位/星号）、未登录、未知、登录中/二维码等待、过期、失败。

### 7.2 二维码登录

- 官方命令：`doubao login --qr=png`（已验证帮助存在；参考插件已实际使用）。
- 设计流程（Cove 可复用）：
  1. 用户点击“登录豆包”；
  2. 若已登录，不自动退出，直接显示已登录提示；
  3. 启动原生二进制 `doubao login --qr=png`，仅捕获 stdout/stderr 中的 PNG 路径（限制输出长度），校验文件为有效 PNG（大小上限 2 MiB，PNG magic）；
  4. 复制到 Cove 自有临时目录（如临时缓存），在原生弹窗/设置面板显示 `ui.Image` 二维码；
  5. 用户扫码；进程退出码 0 后执行 `doubao auth status --verify` 确认登录；
  6. 成功后清理临时二维码，刷新模型目录、清空旧账号状态/上下文，提示新会话；
  7. 失败/过期/取消时清理临时文件并显示可重试状态。
- 限制：同一时刻只允许一个登录进程/二维码；二维码约 2 分钟过期（参考插件的超时）；取消只终止 Cove 自己启动的登录子进程；二维码和凭证永不写入日志、Thread 或持久化偏好。
- 备选（首期最小实现）：打开嵌入终端执行 `doubao login` 由用户手动扫码；但原生 PNG 弹窗体验更好，且插件已验证 `--qr=png` 存在。

### 7.3 账号切换（显式确认）

豆包 CLI 当前同一时间只支持一个活跃账号（登录另一个账号需要 logout）。设计：

- 设置/账号面板提供“切换账号”，必须二次确认（提示会中断当前运行的豆包任务）。
- 流程：
  1. 关闭/终止 Cove 自有的旧账号 ACP workers（`ExecRunner.CloseThread`/关闭豆包 pool），只终止 Cove 自己启动的子进程；
  2. 等待退出（有界超时）；
  3. 执行 `doubao logout`；
  4. 启动 `doubao login --qr=png` 显示新二维码；
  5. 登录成功后重新获取 `model list`，清空模型/认证缓存，旧 Thread 继续使用时需重新校验/新会话。
- 换号后不允许旧会话静默继续到新账号；至少要求新会话或明确重启 ACP worker；旧会话保留历史展示但发送前要求重新绑定/新建。
- 不在后台自动执行 logout；`logout` 的“停止当前账号下运行任务”副作用需提示用户。

---

## 8. 调用方环境变量与共享服务隔离

参考 Orca shim：豆包可能复用共享后台服务；如果子进程继承调用方的 per-chat 身份变量，共享服务可能把某个会话身份固定/串到其他会话。

Cove 实现要求：

- 启动豆包 ACP/TUI/非交互子进程时，不传递不必要的 Cove 内部身份变量（如 `COVE_HOOK_URL`、`COVE_THREAD_ID`）；如果通用 `newCLIProcess` 默认附加，则对 ProviderDoubao 明确过滤。
- 如果环境中存在 Orca 的 `ORCA_AGENT_SESSION_ID`、`ORCA_TERMINAL_HANDLE`、`ORCA_BOT_TOOLS_TOKEN` 等身份变量，不主动将其注入豆包子进程（可做通用 sanitize 列表）。
- ACP worker 缓存 key 必须覆盖 cwd、账号代际/登录状态、必要启动参数；换号或 cwd 变化不复用旧 worker。
- 不通过环境变量传凭证/二维码；认证由官方 CLI 自己管理。

---

## 9. TUI 模式设计

- `BuildInteractiveCommand` 新增 `ProviderDoubao`：
  - 基础命令：原生 `doubao`，工作目录通过 `cmd.Dir` 设置（必要时使用 `-C <worktree>`；需避免同时设置不一致）；
  - 不附加 `--permission-mode`、`--model`、`--effort` 等未经交互模式实测支持的参数；默认进入 TUI 使用 `/model`、`/permissions` 操作，避免启动参数导致未知参数退出；
  - `/resume` 会话 ID 使用豆包 CLI 会话体系（数字 ID），与 ACP UUID 的兼容需验证；首期 TUI 启动 `doubao` 后由用户 `/resume`，不自动传 ACP session ID；
  - 登录通过独立登录流程完成；TUI 本身也可显示 `/status`。
- 会话 TUI 模式仍受 Cove 现有 TUI 开关（`TUIEnabled`）约束；隐藏/禁用逻辑自动复用 Provider 判断。
- 豆包 TUI 需要 TTY，使用 `libghostty-vt` 嵌入终端；不能在 ACP/非交互路径运行 TUI。

---

## 10. 安装、更新与平台

### 10.1 安装

- npm 包：`@bytedance/doubao-cli`，命令：
  ```text
  npm install -g @bytedance/doubao-cli --registry=https://registry.npmjs.org/
  ```
  官方 README 建议 `--foreground-scripts` 以便 npm 安装脚本读取终端输入（首次安装或没有运行中实例时可省略；Cove 安装预览需考虑）。
- 前提：Node.js >= 18、npm、curl、tar；平台支持：Windows x64、macOS ARM64、Linux x64（非支持平台给出明确提示）。
- `internal/agent/install.go` 增加 `ProviderDoubao` 的 npm 安装规格；安装命令预览和更新入口复用现有 Agent Updates UI。
- npm 全局安装后原生运行时目录：
  - Linux 实测 `${XDG_DATA_HOME:-~/.local/share}/doubao_cli/app/current/doubao`
  - Windows/macOS 按参考插件路径；检测应验证原生二进制存在与可执行权限。

### 10.2 更新

- `doubao update`（官方 README）或重新 npm install；注意：
  - 交互启动发现新版本可能提示 `Y/N`，自动更新/ACP 子进程应规避交互提示（探测/设置参数或使用无提示环境；实施前实测）。
  - `doubao --version` / `--help` 不检查更新，可用于安全的版本探测。
  - `update` 可能请求退出运行中实例并中断任务；Cove 更新 Agent 前需提示影响，不自动终止不属于 Cove 的豆包进程。
- `doubao --version` 返回 `doubao 2.40.2`；版本能力缓存（ACP 支持、model list json、login qr）避免每帧探测。

---

## 11. 与现有 Cove 代码的对接要点

### 11.1 Provider/模型/权限

- `internal/ui/model.go` `availableModels` 增加：
  ```go
  {Provider: ProviderDoubao, Name: "Doubao", Label: "Doubao CLI", CLI: "doubao", DescKey: "onboarding.agentDoubaoDesc"}
  ```
  （最终名称/中文显示可按品牌规范调整，建议显示 `豆包 CLI` 或 `Doubao CLI`；保持 `Provider` ID 为 `doubao`）。
- `internal/agent/permissions.go`：
  - 增加 `ModeDoubaoDefault/Auto/Plan/Bypass` 常量；
  - `PermissionChoices` 按实测四模式；`DefaultPermissionMode` 返回 default；`NormalizePermissionMode` 做跨 Provider 映射；`IsAutoApproveMode` 只认 bypass；`PermissionOption.Danger` 标记 bypass；
  - 若 ACP `availableModes` 与静态集合变化，现有 `resolveACPMode` 保留降级/日志，不伪造未公告模式。
- `internal/agent/models.go`：`DefaultModels(ProviderDoubao)` 使用 `doubao model list --json` 解析；`ProviderDoubao` 加入 `FetchWorkspaceModels`/通用 ACP 模型发现路径时避免重复 `session/new` 空会话；模型列表含 effort 元数据（`ModelChoice` 是否扩展 effort 字段需配合 UI/模型选择器实现）。
- `internal/agent/types.go`：`DetectCLIs` 刷新适配：
  - `BinaryName(ProviderDoubao)="doubao"`；
  - 原生路径探测优先，覆盖 `COVE_DOUBAO_BINARY`（或复用 `DOUBAO_ACP_CLI_EXE`）；
  - `CLIStatus.Path` 指向原生二进制而非 npm wrapper；
  - 版本/能力字段可复用现有 `CLIStatus` 或缓存探测结果。
- `internal/agent/interactive.go`：`BuildInteractiveCommand` 增加 `ProviderDoubao` 分支返回 `doubao`（必要时原生路径解析）；在 Windows WSL 下沿用现有 WSL 管道/路径转换；需注意原生路径位于 Windows 宿主时 WSL 转换限制（首期桌面原生，WSL 可选）。

### 11.2 事件/UI 行为

- ACP session/update 现有映射已覆盖文本、thinking、tool_call、plan、usage、session config；豆包自定义 `_ext/session/executing_session` 等 `_meta` 可忽略或转入 `EventLog`，不可导致解析失败。
- `available_commands_update` 已由 ACP 命令模块解析；确认 `input.hint` 映射到 `SlashCommand.InputHint`，保留本地 skills 命令（`frontend-design`、`karpathy-guidelines` 等）。
- `EventSessionConfig` 展示模型/effort/权限：现有 configEvent 仅部分 provider 处理；为豆包在 `configEvent` 中保留 model/effort 变化，确保设置 UI 与模型/effort picker 同步 `config_option_update`。
- `openThreadInIDE`/外部编辑器配置独立于 Provider，无需改动；豆包聊天工具卡片/文件预览等复用现有 ACP 事件即可。
- `Thread.SessionID` 存 ACP UUID；acp pool 关闭/账户切换时调用现有 `CloseThread`/`profile` 清理。
- 登录/账号管理 UI 建议放在 Settings → Agents → 豆包详情或 Agents 管理区；错误提示进入现有 toast/错误卡片体系；二维码弹窗为原生 modal（复用 `components.Modal`/`ui.Image`，遵循 DESIGN.md 色彩与间距）。

### 11.3 远程/移动端

- `internal/core.Snapshot.Agents` 会带出 `ProviderDoubao`；iOS `CoveModels.swift` 和 Android `CoveModels.kt` 当前 Provider enum 是封闭集合；若不更新，移动端可能无法解码/显示新 Provider。
- 首期范围建议：桌面端集成；若产品要求 mobile/remote 支持，必须同步：
  - iOS/Android enum、显示名、图标/颜色、Provider 解析/编码；
  - 移动端模型/权限选择器读取 `AgentInfo` 能力；
  - 测试远程 CreateThread Provider 参数和会话恢复。
- 若不更新移动端，需在远程快照中为未知 Provider 做安全降级（至少不崩溃）；上线前决定。

---

## 12. 测试与验证计划

### 12.1 自动化测试（无网络、无真实模型调用）

synthetic fake ACP/fake CLI fixture（参考 Orca 插件的 `tests/fake_doubao.c`，Cove 可使用 Go/POSIX 脚本或纯 Go test server）：

1. **Provider 检测**：模拟原生路径、PATH wrapper、`COVE_DOUBAO_BINARY` 覆盖；`--version` 解析；不支持平台/未安装状态。
2. **ACP initialize/session/new**：mock 返回实际 schema：
   - `modes` 四模式；
   - `configOptions` `_permissions`、`model`（多模型）、`effort`（模型可选档位）；
   - `models.currentModelId` 为空但 configOption 有默认值；
   - `availableCommands` 通知解析。
3. **模式/设置**：
   - `session/set_mode` 为 default/auto/plan/bypass，验证直接使用 `set_mode` 而非 `_permissions`；
   - plan 模式下发送权限变更被拒绝的处理；
   - `session/set_config_option effort/model` 在 prompt 前等待返回；
   - effort 不可用时向模型支持档位降级。
4. **模型**：
   - `model list --json` 解析真实输出形状（含前置 stderr 日志和 `is_default`/`efforts`/`default_effort`）；
   - 模型失效错误 → 一次默认模型回退，不循环；
   - 模型目录发现不产生 `session/new` 空会话（断言未调用 session/new）。
5. **会话恢复**：
   - 首次 `session/prompt` 返回 `-32002 Resource not found`，mock 接收 `session/load`，第二次 prompt 正常返回并转发流事件；
   - reload 失败时原错误透传，不无限重试。
6. **进程/诊断**：
   - 子进程快速崩溃熔断、stderr `auth_unavailable` 错误映射；
   - 无输出告警/取消（使用短测试阈值，纯 Go 无 sleep 过久，或 synthetic timer）。
7. **认证/登录**：
   - fake `auth status` 中文/英文成功/未登录/过期/冲突超时/用户 ID 解析；
   - fake `login --qr=png` 输出 PNG 路径、PNG magic/大小校验、取消/过期/刷新状态机、临时文件清理、并发点击不重复启动；
   - 账号切换确认后关闭旧 worker、logout、重新登录、清缓存流程。
8. **TUI**：`BuildInteractiveCommand` 生成 `doubao` 命令与目录，不附加未知参数；WSL/Windows 路径测试（沿用现有 provider 测试模式）。
9. **UI headless**：Provider 出现在 onboarding/Agents/Settings/模型/权限选择器；登录状态和二维码弹窗 Light/Dark 渲染（截图放 `/tmp`，不提交）；i18n 8 语言 parity；已有 Provider 无回归。
10. **旧测试回归**：`internal/agent`、`internal/ui`、`internal/i18n`、`cmd/cove-serve` 全量通过（仅允许已存在的两个 baseline UI 测试失败）。

### 12.2 真实 CLI 冒烟（手工，有账号/有网络）

- `doubao --version`、`--help`、`acp --help`、`model list --json`、`auth status`。
- 启动 `doubao acp serve` 并完成 ACP `initialize`、`session/new`、一条无工具文本 prompt、工具调用+审批、模型切换、effort 切换、`plan` 模式拒绝写操作、取消运行。
- 测试 `session/prompt` 遇到 `-32002` 的恢复（可通过重启服务/受控 mock 复现）。
- 测试 `doubao login --qr=png` 的二维码显示/扫码/取消/过期/切换账号；测试 `logout` 对运行任务影响。
- 验证 ACP UUID session 重启恢复（`session/load`）与 `--list` 数字 session ID 关系。
- 验证 npm wrapper 与原生二进制在 Cove 实际子进程环境下的行为差异。

---

## 13. 分阶段实施计划与工作量

### Phase 0：能力与协议钉定（约 0.5 人日）

- 用真实 CLI（本机已具备 2.40.2）确认：
  - 原生二进制路径解析（Windows/macOS/Linux）、无 TTY wrapper 行为；
  - ACP modes/models/effort 交互（已初步实测，补齐 `session/load`、prompt、工具/审批事件 schema）；
  - `doubao model list --json` 解析；
  - `auth status`/`login --qr=png` 输出；
  - 版本最低支持（建议以实际 `acp serve` 能力探测，暂定 >=2.38，具体按测试）；
  - ACP UUID 与 `--list` 数字 ID 关系。
- 产出 synthetic fixtures（ACP JSON-RPC 响应、model list JSON、auth/login 输出、stream-json 样例）。

### Phase 1：桌面端完整 Chat + TUI + 登录（约 3–5 人日）

- Provider 注册、原生二进制探测、ACP config/持久池、模式/模型/effort 映射。
- `-32002` 会话恢复、模型失效回退、基础 watchdog/崩溃熔断与错误映射。
- `login --qr=png` 原生二维码弹窗、auth 状态缓存、显式账号切换隔离。
- TUI 交互启动、Slash 命令/Skills 展示、i18n 8 语言、品牌图标、设置/模型/权限 UI。
- 自动化测试 + 真实 CLI 冒烟 + Light/Dark UI 截图检查。

### Phase 2：增强与跨端（约 1–2 人日）

- 历史导入：基于 `--list --json` / `--export`（需先解决 ACP UUID/数字 ID 映射）。
- 非交互 `stream-json` 低版本 fallback 解析（如需支持不提供 ACP 的旧版；当前 2.40.2 已支持 ACP）。
- 远程/mobile Provider 枚举、界面与认证状态透传。
- 可选诊断/健康面板（参考 Orca 的 watchdog 统计/运行时硬链接检查/日志轮转），以及官方若发布结构化 quota 后再接入额度展示。

---

## 14. 风险、缓解与待决事项

| 风险/问题 | 影响 | 缓解 |
| --- | --- | --- |
| 原生安装路径/平台差异 | 找不到正确二进制，或 npm wrapper 无 TTY 挂起 | 多路径探测 + 环境变量/设置覆盖 + 版本能力探测 + 明确错误；优先原生 |
| ACP 协议版本演进 | modes/configOptions/schema 字段变化 | 以 `initialize`/`session/new` 公告为准，不硬编码未公告模式/模型；订定 synthetic contract tests |
| 共享服务重启导致 `-32002` | 回合失败、对话中断 | 实现 `session/load` + prompt 一次重试 + 诊断提示 |
| 账号切换串会话/缓存污染 | 新账号复用旧 worker/模型/会话 | 显式确认；关闭 Cove 自有旧 worker；清模型与认证缓存；新会话 |
| 登录二维码/凭证泄露 | 隐私问题 | 临时自有目录 + PNG magic/大小校验 + 成功后清理 + 不记录日志/偏好 |
| 更新交互提示/中断任务 | 自动进程卡死或任务中断 | 后台/ACP 子进程避免交互更新提示；更新前提示；`--version/--help` 用于安全探测 |
| 模型/effort不兼容 | 请求报错或会话卡住 | 账号级 `model list` + 模型级 efforts + 切换后等待回复 + 未知模型回退一次 |
| Plan 模式配置冲突 | `_permissions` 修改返回 -32602 | 只通过 `session/set_mode` 切模式；尊重 plan 只读锁定；不直接写 `_permissions` |
| 模型探测 `session/new` 遗留空会话 | 服务端会话积累 | 用 `doubao model list --json` 获取目录，不进行 ACP 空会话探针 |
| 移动端未知 Provider | 远程快照解码失败/不显示 | 首期桌面；如需移动端同步更新 Swift/Kotlin enum；否则远程过滤/降级 |
| 共享服务环境变量串号 | 多会话身份污染 | 不向豆包子进程传 Cove/Orca per-chat 身份变量；worker key 含 cwd/账号 |
| 非官方 quota/Cookie 合规与维护 | 隐私与后续失效 | 不实现；只提供官方订阅页面入口 |

### 已确认实施决策（按建议定案）

1. **Provider 展示名**：UI 显示 `豆包 CLI`，内部 Provider ID 为 `doubao`。
2. **最低支持版本**：按能力探测（`acp serve` + `model list --json` 支持）；不硬编码最低版本号，能力不足时提示升级。
3. **登录首期实现**：采用原生 `doubao login --qr=png` + PNG 二维码弹窗流程。
4. **账号切换后旧 Thread 处理**：采用“本地历史只读 + 引导新建豆包会话”；关闭旧 Cove 自有 worker，清模型/认证缓存，不自动重绑定或跨账号续聊。
5. **首期范围**：桌面端优先；不包含移动端/远程 Provider 枚举更新，远程快照对未知 Provider 做安全降级，移动端枚举列为 Phase 2。
6. **ACP UUID 与 CLI 数字会话 ID**：默认分离管理。`Thread.SessionID` 只保存 ACP UUID；`--list`/`--export` 数字 ID 仅作为后续独立历史导入源，不互相传递。Phase 0 验证映射后，Phase 2 再决定是否互通。
7. **模型 effort 元数据**：采用混合方案。`doubao model list --json` 填充 `ModelChoice.Efforts` / `DefaultEffort` 作为会话前目录；ACP `configOptions` / `config_option_update` 作为运行期权威实时覆盖；登录/换号时刷新缓存。
