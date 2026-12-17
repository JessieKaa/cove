# Cove 窗口管理与性能优化方案

状态：方案设计（未实施，不含代码改动）
范围：Linux/X11 窗口管理交互（平铺、最大化）与整体性能/资源开销
基线：Cove `main` + mygo `v1.0.0-beta.2`（上游 `main` 相关代码一致）
实测环境：Cinnamon 6.6.7 / Muffin（X11），1920x1080，`_NET_WORKAREA = 31,0,1889,1080`

---

## 0. 结论摘要

| 优先级 | 问题 | 根因 | 方案落点 |
| --- | --- | --- | --- |
| P0 | `Super+Up/Down` 上下平铺无效，左右正常 | Cove 设置 `MinHeight: 580`，Muffin 要求目标平铺区域 ≥ 窗口最小尺寸，1080p 半高 540 < 580 | 应用侧动态最小尺寸 + 窄/矮窗口响应式布局 |
| P0 | 双击标题栏先最大化再迅速还原 | mygo Linux 后端 `dragPending` 在鼠标抬起时未清除；最大化后指针 surface 坐标跳变触发 `gdk_toplevel_begin_move`，WM 对最大化窗口开始移动时先还原 | mygo Linux 后端修复（上游 PR / 临时 fork 补丁）+ 双击状态防抖 |
| P1 | 空闲 CPU/唤醒与内存高于同类 Rust/wgpu 应用 | 多条无条件轮询（3s/5s/10s/30s）在 GUI/常驻进程持续运行；启动期 CLI/PATH 探测重；图片/Vulkan 缓存未收紧；GTK+mygo 双图形栈固定成本 | 事件驱动同步、隐藏/失焦暂停、启动探测延后与按需执行、缓存上限、Go 内存与渲染诊断 |

---

## 1. 窗口管理器的平铺/缩放决策

### 1.1 现状与证据

- `main.go:317-328` 创建窗口时固定设置：

  ```go
  Width: 1320, Height: 840,
  MinWidth: 880, MinHeight: 580,
  TitleBarStyle: mygo.TitleBarHiddenInset,
  TitleBarHeight: 40,
  StateKey: "cove-main",
  ```

- mygo Linux 后端 `internal/linux/window.go:383` 的 `applyGeometry()` 把 `MinWidth/MinHeight` 写入 `gtk_widget_set_size_request(w.win, minW, minH)`；GDK/GDK X11 同步生成 `WM_NORMAL_HINTS` 最小尺寸提示。当前运行窗口实测：

  ```text
  WM_NORMAL_HINTS: program specified minimum size: 880 by 580
  ```

- Muffin 的平铺决策在 `src/core/window.c`：

  ```c
  /* meta_window_get_tile_fractions */
  if (client_rect.width >= window->size_hints.min_width &&
      client_rect.height >= window->size_hints.min_height)
    *is_valid = TRUE;
  ```

  `handle_tile_action` → `do_tile_move` → `can_tile` → `meta_window_can_tile_top_bottom()`，校验失败直接 no-op，无报错。

- 数值对照（当前工作区 1889x1080）：
  - 左右平铺：半宽 `1889/2 ≈ 944 ≥ 880`，高 1080 ≥ 580 → 成功。
  - 上下平铺：半高 `1080/2 = 540 < 580` → 被 Muffin 拒绝。
- 同类受影响场景：
  - 1366x768 等小屏：左右半宽约 683 也低于 880；上下半高约 364 低于 580。
  - 四角平铺（Muffin 0.5×0.5）需要同时满足半宽和半高。
  - 多显示器/竖屏/不同面板位置导致工作区高度不同（如顶部面板会把 1080p 工作区高度降到约 1040，半高 520）。
  - Wayland 下合成器规则不同（部分直接忽略最小尺寸、部分拒绝），行为不一致同样存在。
- 相关非平铺问题：双击标题栏还原/最大化路径见第 2 节；两者互不影响，但都受 `WM_NORMAL_HINTS` / 窗口状态机影响。

### 1.2 设计目标

1. 在常见桌面分辨率（1920x1080、1366x768、2560x1440、3840x2160、1080x1920 竖屏）和面板布局下，左右、上下、四角平铺均能成功执行。
2. 保留“内容可用的最小窗口”，避免把窗口压到布局不可用。
3. 不修改 Cove 默认窗口尺寸（1320x840），不影响高分屏体验。

### 1.3 方案 A（推荐，应用侧动态最小尺寸）

#### A1. 计算动态最小尺寸

在 `main.go` 创建窗口前及窗口所在显示器变化时，用 mygo 公共 API `mygo.Screen.PrimaryDisplay()` / `mygo.Screen.Displays()`（已在 `examples/launcher/main.go:226` 和 `window_state.go` 内部使用）读取工作区，再计算：

```text
preferredMinW = 880
preferredMinH = 580
floorMinW     = 600     // 允许窄屏左右平铺；配合紧凑布局
floorMinH     = 320     // 允许 768p 上下平铺；配合紧凑布局
tileRatio     = 0.48    // 留 2% 给 WM 边框、取整、动画误差
safetyPx      = 8

limitW = floor(workArea.Width  * tileRatio) - safetyPx
limitH = floor(workArea.Height * tileRatio) - safetyPx
minW   = clamp(limitW, floorMinW, preferredMinW)
minH   = clamp(limitH, floorMinH, preferredMinH)
```

计算结果示例：

| 工作区 | 上下半高 | 计算 minH | 左右半宽 | 计算 minW |
| --- | ---: | ---: | ---: | ---: |
| 1889x1080（当前） | 540 | 510（原 580） | 944 | 880 |
| 1920x1040（顶部面板） | 520 | 491（原 580） | 960 | 880 |
| 1366x728（顶部面板） | 364 | 341（原 580） | 683 | 647（原 880） |
| 1080x1920（竖屏） | 960 | 580 | 540 | 518 |

#### A2. 应用方式

- 创建窗口时传入计算后的 `MinWidth/MinHeight`（`mygo.WindowOptions` 静态字段）。
- 窗口显示后仍可调用 mygo 已有的 `Window.SetMinimumSize(width, height)`（`window.go:1351`）兜底修正：
  - 触发时机：首次 `WhenReady`、`OnResize`/`OnMove` 后所在显示器变化、`OnRestore`（从最小化恢复）以及设置/缩放变化时；仅在值变化时调用，避免频繁重排。
  - 需要验证：Linux `SetMinimumSize` 通过 `applyGeometry` 更新 GTK size request 与 X11 `WM_NORMAL_HINTS`，确认 Muffin 能立即读到新值（用 `xprop WM_NORMAL_HINTS` 验证）。
- 对多显示器：以窗口当前所在显示器工作区为准；mygo 未暴露显示器变化事件时，可在 `OnMove` 内做轻量去抖（200ms）重算，或仅在启动与窗口状态变化时重算（先保证单屏场景）。

#### A3. 窄/矮窗口响应式布局

当前 Cove 没有资源宽度/高度断点（仅手动折叠侧栏/差异面板）。最小尺寸下调后需要补一套紧凑布局，避免 600x320 下控件溢出：

- 内容宽度断点（以 mygo UI 的 `c.Size`/容器宽度信号驱动，走 `ui.Show`/`s.Dynamic`，避免频繁重建）：
  - `< 760px`：自动隐藏导航栏文字/次级按钮，侧边栏变为可覆盖抽屉或自动收起（保留用户手动开关优先）。
  - `< 1000px`：差异面板（`ShowDiff`）默认收起；打开时改为覆盖式而非分栏收缩聊天区。
  - 聊天头部：隐藏次要徽标，只保留标题、状态和关键操作。
- 高度断点：
  - `< 520px`：设置/引导页内容可滚动；终端托盘最大高度限制为内容高度的 40%；模态/命令面板内边距收紧。
- 所有弹层仍使用 `components.ClampPosition` 保证不越界。
- 用户手动展开的面板在窗口恢复大尺寸后按原状态恢复（避免响应式修改污染偏好）。

### 1.4 方案 B（备选，mygo 上游改动）

若希望保持 Cove 静态最小尺寸，可在 mygo `WindowOptions` 增加 `TileFriendlyMinSize` 之类的能力，由 Linux 后端在 `applyGeometry`/`x11.go` 写入 `WM_NORMAL_HINTS` 时把最小尺寸钳制为“不超过当前工作区 48%”，同时以 GTK size request 维持内部布局下限。风险：WM 可能把窗口缩到内部下限以下导致内容溢出，需要 mygo 与 Cove 同时保证布局不破。优先级低于方案 A。

### 1.5 验收标准

- 在当前 1920x1080/Cinnamon X11：`Super+Up`、`Super+Down` 成功上下平铺；`Super+Left/Right` 保持成功；两两组合成四角平铺成功。
- `xprop WM_NORMAL_HINTS` 显示的最小尺寸 ≤ 工作区半宽/半高（留取整余量）。
- 手动把窗口缩到最小：600x320（或当前计算下限）下无控件重叠、裁切、不可点击；恢复大尺寸后布局正常。
- 窗口状态保存/恢复（`StateKey: cove-main`）不受影响：重启后普通尺寸与最大化状态正确还原。
- 多显示器/不同工作区：移动到另一显示器后重新计算的最小尺寸生效。
- 回归：双击标题栏、最大化按钮、拖拽标题栏移动、边缘 5px 缩放（mygo `resizeEdge`）均正常。

---

## 2. 双击标题栏最大化

### 2.1 根因链（已定位）

1. Cove 标题栏使用 mygo UI 的 `DragWindow` 手势（`internal/ui/nav.go:138`、`internal/ui/chat.go:403` 等）。
2. 双击第一下按下：`ui/titlebar.go:130-145` 的 `windowControls()` 在 `clicks != 2` 时调用 `startDrag()`；Linux 后端 `internal/linux/window.go:1351` 对免装饰窗口只设置 `dragPending = true`，等待指针移动 ≥ 8px 才 `gdk_toplevel_begin_move`。
3. 第一下松开时，Linux 后端没有任何路径清除 `dragPending`（只在 `checkDragStart` 的有键移动/无键移动分支清除，`window.go:1376-1394`）。
4. 双击第二下 `clicks == 2` → `TitleBarDoubleClicked()`（`window.go:1581`）→ `gtk_window_maximize()`；`dragPending` 仍为 `true`，`w.press` 为第二下按下的位置。
5. X11 窗口居中时最大化会移动并放大窗口，指针在 surface 内的相对坐标跳变数百 px；第二下按住期间任意移动事件都会满足 8px 阈值，触发 `beginMove()` → `_NET_WM_MOVERESIZE`；Mutter/Muffin/KWin 对最大化窗口开始交互移动时会先还原到原尺寸，于是出现“先最大化再迅速恢复原大小”。

对比各平台：

| 平台 | StartDrag 实现 | 双击实现 | 是否存在此状态残留 |
| --- | --- | --- | --- |
| macOS | `internal/darwin/window_drag.go`：`theDrag` 状态机，`mouseDown`/`mouseUp` 重置；优先 `performWindowDragWithEvent:` | `performZoom:`（原生，遵循 `AppleActionOnDoubleClick`） | 否 |
| Windows | `internal/windows/window.go:1880`：立即发送 `WM_NCLBUTTONDOWN`/`HTCAPTION`；双击走系统 NC 处理 | 系统 `WM_NCLBUTTONDBLCLK` / `DefWindowProc`，检查 `WS_MAXIMIZEBOX` | 否 |
| Linux | `internal/linux/window.go:1351`：免装饰延迟到移动阈值；`dragPending` 无释放清理 | mygo 自己计数并用 `gtk_window_maximize`/`unmaximize` | 是 |

次要问题：

- Linux 双击计数由 mygo 用 `GtkSettings` 的 `gtk-double-click-time/distance` + GDK 事件时间实现（`internal/linux/surface.go` + `internal/platform/clicks.go`），不读取桌面“双击标题栏行为”偏好；macOS 会遵循 `AppleActionOnDoubleClick`。
- `IsMaximized()` 读取 GDK 缓存的 toplevel state，X11 下最大化请求异步生效，连续快速双击可能读到旧状态。

### 2.2 方案设计

#### P0-1：mygo Linux 后端修复 `dragPending` 生命周期（根治）

建议向上游 mygo 提 PR；若合并周期不可控，在 Cove 侧以最小 fork/patch（`replace github.com/egoist/mygo => ./third_party/mygo` 或 vendor 单文件补丁）落地，并跟踪上游。

修复点：

1. **必做：鼠标抬起/取消时清除 `dragPending`**
   - 在 `internal/linux/surface.go` 的 `buttonEvent` 处理 `PointerUp`（左键）时调用窗口方法清除 `w.dragPending`；同时清 `w.press.hasPressed`（保留现有 `forgetPress` 逻辑）。
   - `grabBroken()`、`SurfaceBlur`、窗口 `Hide`/`Close`、指针离开（`LeaveNotify`）也清除。
   - 更优实现：把 `dragPending` 绑定到本次 press 的事件指针/时间戳（例如记录 `press.serial` 或 `press.event` 引用），`checkDragStart` 仅对匹配的当前 press 生效；这样任何新 press/释放天然使旧状态失效。
2. **必做：避免“窗口位置变化”被误判为指针移动**
   - `checkDragStart` 目前使用 surface 本地坐标 `(x, y)` 与 `w.press.x/y` 比较；窗口被 WM 移动/最大化后坐标基准改变会放大位移。改为：
     - 用 screen/root 坐标差判断阈值（X11 可由 GDK 事件根坐标或 `w.toWidget` 反向计算；Wayland 无全局坐标时退化为 surface 坐标），或
     - 在 `stateChanged`（最大化/全屏/平铺/还原）与 `laidOut` 检测到窗口尺寸/位置变化时重置 `w.press.x/y`（并取消未完成的 `dragPending`）。
   - 两道防线同时加，避免未来同类几何变化再次触发误拖拽。
3. **建议：双击切换防抖与真实状态**
   - `TitleBarDoubleClicked` 记录“请求中目标状态”（`pendingMaximize bool` + 截止时间，如 300ms，与 `window_state.go` 的 settle 时间同量级）：在请求未确认前再次双击，以“目标状态”而非缓存 `IsMaximized()` 决定动作；收到 `stateChanged` 对应状态或超时后清除。
   - 可选：若 `w.IsMaximized()` 与 GDK 当前 state 不一致，直接读取 `gdk_toplevel_get_state`（已有绑定 `cbToplevelState` 使用的 `gdkToplevelGetState`）。
4. **可选（P2）：遵循桌面双击偏好**
   - 通过 GIO `GSettings`（GTK 已加载 `libgio`）读取：
     - Cinnamon：`org.cinnamon.desktop.wm.preferences action-double-click-titlebar`（当前值 `toggle-maximize`）
     - GNOME/Mutter：`org.gnome.desktop.wm.preferences action-double-click-titlebar`
   - 映射：`toggle-maximize` → 现有行为；`maximize` → 仅最大化；`minimize` → `gtk_window_minimize`；`none` → 无操作。KDE/XFCE 可后续补充。
   - 读取失败时回退现有 toggle 行为。

#### P0-2：Cove 侧可做的临时缓解（在 mygo 未升级前）

- mygo 提供 `Element.OnWindowDoubleClick(fn)`（`ui/titlebar.go:96`）可在 `DragWindow` 句柄上接管双击动作。可用于：
  - 在 Cove 标题栏（`nav.go`/`chat.go`/`diffpanel.go` 等所有 `DragWindow` 区域）统一调用自定义 `toggleMaximized()`，加入防抖与“双击期间忽略拖动”保护。
  - 注意：该接口只替换双击动作，无法清除第一下点击设置的 `dragPending`；因此只能降低“重复切换”概率，无法根治“最大化后被拖动事件还原”。**必须配合 P0-1 才完整**。
- 若上游修复周期很长，Cove 可考虑在标题栏双击后短暂（约 200ms）禁用拖动：无法从应用层访问 `dragPending`，故不可行；因此仍以上游补丁为最终方案。

#### 验证与测试

单元/状态机测试（mygo，fake 平台可覆盖）：
1. press → `StartDrag` → release → 第二次 press + motion：不调用 `beginMove`。
2. press → `StartDrag` → motion ≥ 8px（同一次按下）：调用一次 `beginMove`。
3. double-click 第二下按住移动：不调用 `beginMove`，窗口仅最大化。
4. `TitleBarDoubleClicked` 连续调用/双击期间第二次触发：按目标状态防抖，不来回切换。

手工集成测试（X11）：

| 操作 | 期望 |
| --- | --- |
| 标题栏空白处静止双击 | 最大化后保持最大化；再次双击恢复原尺寸并保持 |
| 双击时带轻微抖动/第二下按住小幅移动 | 只最大化/还原，不触发移动、不还原 |
| 双击后继续按住拖动 | 已最大化窗口不因微小抖动还原（需明确产品语义：是否允许拖动标题栏取消最大化） |
| 单击标题栏后松开，再在内容区拖拽 | 不移动窗口 |
| 双击标签/按钮/输入框 | 不触发窗口最大化 |
| 最大化状态下双击标题栏 | 还原一次并保持 |

回归平台：Cinnamon/Muffin X11（本机）、GNOME Wayland（同 `dragPending` 分支）、macOS、Windows。验收要求：p95 下双击 20 次全部正确切换，无“闪一下还原”。

---

## 3. 性能优化

### 3.1 基线数据（本机实测）

| 指标 | GUI `cove` | 常驻 `cove serve` |
| --- | ---: | ---: |
| 空闲 CPU（长时平均） | 约 0.25% 单核 | 约 0.015% 单核 |
| 5s 采样 CPU | 0 tick | 1 tick（0.2%） |
| RSS / PSS | 260 MiB / 185 MiB | 44 MiB / 25.5 MiB |
| 峰值 VmHWM | 420 MiB | 44 MiB |
| 线程 / fd | 41 / 45 | 16 / 13 |
| 文件映射 | 127 MiB（含 libLLVM 37 MiB、二进制、GTK 栈、字体） | 29 MiB |
| 匿名内存 | 132 MiB（含 63 MiB 图形缓冲、24.5 MiB heap、18 MiB Go heap） | 15 MiB |
| 磁盘缓存 | `~/.cache/mygo/vulkan/*.bin` 54 MiB |  |

对比结论（详见上一轮分析）：zeron（zgx/Rust/wgpu）为空闲 0.00% CPU、单层渲染、无 GTK、无 Go GC、无脏数据不定时器、事件驱动；Cove 的高开销主要来自：GTK+mygo 双图形栈、Go 运行时高水位、多组无条件定时器（3s/5s/10s/30s）与启动期大量 CLI/PATH 探测、以及未收紧的缓存。

### 3.2 目标（建议验收阈值）

在 1920x1080 本机、空闲窗口可见且无后台 agent 运行：
- GUI+常驻合计空闲平均 CPU ≤ 0.1% 单核；10 秒采样至少 8 个采样点为 0 tick/进程。
- 10 分钟空闲内 GUI 进程自愿上下文切换增量 ≤ 当前的 30%；周期性子进程 `git`/`gh`/shell 探测次数为 0（无对应界面/任务时）。
- GUI RSS（稳定后）≤ 200 MiB，峰值 VmHWM ≤ 320 MiB；GUI+常驻 PSS ≤ 150 MiB。
- 磁盘：`~/.cache/mygo/vulkan` 管线缓存 ≤ 10 MiB 或可配置上限。
- 流式输出延迟、首帧时间、交互帧率不劣化（人工+帧日志抽查）。

### 3.3 方案分项

#### A. 轮询与唤醒收敛（应用侧，收益最快）

| 位置 | 现状 | 方案 |
| --- | --- | --- |
| `internal/ui/resident.go:50-79` | GUI 每 3s 调 `d.client.Sync` + `mgr.SyncAllSidecars()`（读 bots 工作区/租约/目标文件） | 改为事件驱动：优先使用 resident → desktop 推送（复用现有 yamux 会话上加 SSE/stream 或沿用 `botChanges` 触发）；兜底心跳 30–60s 且仅在窗口可见/聚焦时运行；`SyncAllSidecars` 只在 `botChanges` 或 Bots 视图打开时执行；`OnBlur`/`OnMinimize`/`OnHide` 暂停，`OnFocus`/`OnRestore`/`OnShow` 立即补一次 |
| `internal/ui/overlap.go:21-70` | 活跃 5s / 空闲 30s，全量 `git.WorktreeOverlaps`；每 worktree 一次 `git status --untracked-files=all`（大仓库成本高），共享文件最多 8 次 `git diff` | 触发式优先：在 agent turn 完成、消息 diff 变化、线程激活时触发；纯周期降为活跃 15s、空闲 120s；`--untracked-files=normal`（或忽略未跟踪目录）降低扫描；窗口失焦/最小化暂停；仅保留同一仓库 ≥2 worktree 且至少一个活跃运行 |
| `internal/ui/pullrequest.go:41`、`prdiscovery.go:60` | 固定 30s 全量 `discoverPRs`，最多 3 并发 `gh`/`git` | 仅在有 GitHub remote 且有可见线程/PR 面板时轮询；无 PR 相关界面时 5min 兜底；命中 `OnBlur`/`OnMinimize` 暂停；结果缓存 5min 保留；刷新时复用分支信息，减少重复 git 子进程 |
| `internal/bots/runtime.go:107` | 调度器固定 10s ticker（周期读租约文件/锁） | 改为“下次到期时间驱动”：`time.AfterFunc(nextHint)`，上限 60s；租约续期对齐到期时间；仅租约持有者跑调度；无 bots/无任务时不启动 ticker |
| `internal/ui/quota.go:32` | 15min 周期读取，已按 tracked 与 retryAt 控制 | 保持；确认未启用跟踪时不调度；错误退避已有 `retryAt`，补充页面不可见时延迟刷新 |
| `internal/ui/update.go:72`、`agent_update.go:189` | 启动后 3s/4s 各一次网络+子进程检查 | 延后到启动后 8–15s 且窗口空闲时执行；两项串行/单飞；开发者版本跳过网络；无已安装 provider 时跳过 agent 版本探测 |
| `internal/ui/runtime.go:384-434` | 启动即 `HydrateShellPATH`（`$SHELL -l -i -c`，2.5s+1.5s 超时）、`DetectCLIs` 20 个 provider、`ProbeAuthStatus`、安装命令预览 | 首帧后延后 1–2s 执行；优先使用缓存/上次结果先行渲染；`ProbeAuthStatus` 与安装命令预览按需触发（打开 Agents/Settings 页或首次发起对话时）；无插件/未安装 provider 跳过；登录 shell 探测仅在 PATH 缺少已知目录时执行并缓存结果（TTL） |
| 常驻服务 | 空闲 16 线程/0.015% CPU，但被 GUI 3s 拉取 | 保持常驻语义；同步改为推送或长轮询后自身无空闲定时器；验证 `zeron` 式“无脏数据无定时器” |

降级/恢复规则统一：`OnFocus`/`OnShow`/`OnRestore` 恢复轮询并立即刷新一次；`OnBlur` 降低频率到 1/4；`OnMinimize`/`OnHide` 暂停所有非必需定时器（保留 agent 运行流与审批事件处理）。

#### B. 渲染与缓存（框架层 + 应用层）

1. **Vulkan 管线缓存治理（mygo 上游 + 应用配置）**
   - 现状：`~/.cache/mygo/vulkan/<hash>.bin` 54 MiB 单文件，疑似包含 GTK GSK 与 mygo 两套管线/多场景状态。
   - 方案：mygo 增加缓存大小上限（如 8–16 MiB）与版本 key 变更清理；Cove 在启动后对旧版本 hash 目录做清理（仅清理非当前 hash，需 mygo 暴露当前缓存路径或约定目录结构）；提供 `COVE_DISABLE_GPU_CACHE=1` 诊断开关。
   - 收益：降低磁盘占用与首帧读入内存（缓存会被映射/读取）；不改变画质。
2. **双图形栈验证（mygo 上游调研项）**
   - 当前 Linux 路径：mygo 用自研 Vulkan renderer 画到 dmabuf（`internal/linux/surface.go` 的 `GdkDmabufTexture`/`GtkGraphicsOffload`），GTK GSK 再用 Vulkan 合成（`internal/linux/gpu.go` 设置 `GSK_RENDERER`）。
   - 方案：在 mygo 侧做可复现实验（同一场景对比）：
     a) 现状（mygo Vulkan + GSK Vulkan）；
     b) `GSK_RENDERER=cairo` 合成（mygo 渲染不变）是否降低 GPU/显存/线程，或增加 CPU 合成；
     c) 参考 `dmabufSafe` 条件评估 Wayland/X11 差异。
   - 若 (b) 在 X11 下空闲/常驻内存或线程更优，则由 mygo 在 X11 桌面默认选择。
3. **应用侧缓存上限**
   - `internal/ui/imagecache.go:18-19`：本地缓存 32 MiB/256 条、远程 32 MiB/256 条 → 建议 16 MiB/128 条，并在窗口隐藏 5 分钟后清空未固定（未选中/未打开预览）的条目；保持 LRU 语义。
   - 对话/终端：终端回滚按 mygo 默认；确认关闭终端托盘后释放 PTY 与 VT 状态（已有行为，补测试）。
   - 字体：保留系统字体映射（约 7 MiB CJK，收益小，不处理）。

#### C. 内存与 Go 运行时（需先 Profile）

1. **先测量再调参**：增加仅本地开发可用的诊断入口（环境变量 `COVE_PPROF_ADDR=127.0.0.1:0` 时启动 net/http/pprof + 周期性 `runtime.ReadMemStats` 日志；默认关闭，不改变发布行为）。
   - 采集 10 分钟空闲、流式输出、长对话滚动、终端打开 4 个场景的 heap/alloc/goroutine profile。
2. **降低固定与峰值内存**：
   - 上述启动探测延后/按需化（少启动并发 goroutine 与登录 shell 缓冲）。
   - 收敛 markdown 渲染缓存/消息信号对象：检查 `syncAgentEvent` 与消息 `syncSignals` 是否保留已不可见线程的 UI 状态；为隐藏线程释放派生缓存/信号（保留持久化消息）。
   - 考虑 `debug.SetMemoryLimit`（如 512 MiB 软上限）作为防峰值保护；`GOGC` 维持默认，避免牺牲流式 CPU。
3. **不推荐的方向（已评估）**
   - 将 GUI 拆分出 engine/bots 到常驻进程：可降低 GUI 峰值但需要大范围状态桥接重构，且常驻内存仍存在；收益/风险比低，列为长期架构项，不纳入本轮。

#### D. 启动路径优化

- `main.go:296` 的 `ConnectResident` 保留（20s 超时）；首帧渲染不受影响的较重工作全部延后：
  - `cacheBundledTerminal` 继续异步；`RefreshCLIStatus`、`CheckAgentUpdates`、`StartQuotaPolling` 统一在首帧 + idle（约 1–2s）后调度。
  - 首帧前只做：连接 resident、加载偏好、创建窗口、挂载 UI。
- 目标：窗口可见时间（TTI）不劣化，首帧后 300ms 内无 `git`/`gh`/shell 子进程。

### 3.4 度量与验证脚本化

提供/执行统一测量流程（文档定义，后续实现脚本）：
1. 启动 Cove，等待 20s 稳定。
2. 采样 10 分钟：
   - 每 5s 读取 `/proc/<pid>/stat` 计算 CPU tick；
   - 每 10s 读 `status`/`smaps_rollup` 记录 RSS、PSS、VmHWM、线程；
   - 每 5s 记录 `/proc/<pid>/status` 的 `voluntary_ctxt_switches`/`nonvoluntary_ctxt_switches` 增量；
   - 记录周期内子进程数量（`ps --ppid`）、`/proc/<pid>/io` 增量、`~/.cache/mygo/vulkan` 大小。
3. 场景矩阵：窗口可见空闲、窗口失焦、最小化、流式回复（固定 fixture）、长对话滚动、终端托盘打开、移动端同步开启/关闭。
4. 通过标准：满足 3.2 阈值；`CGO_ENABLED=0 go test ./...` 全绿；无审批/轮询数据丢失、无 UI 按钮丢失点击（沿用既有 `ui.NewTester` 语义；所有信号更新保持逐帧合并）。

---

## 4. 实施顺序、估算与风险

### 4.1 阶段划分

| 阶段 | 内容 | 预计工作量 | 依赖 |
| --- | --- | --- | --- |
| Phase 1（P0） | 动态最小尺寸计算 + `SetMinimumSize` 兜底（A1/A2） | 0.5–1 天 | 无 |
| Phase 1（P0） | 紧凑布局断点（A3） | 2–4 天 | 需要在各视图加尺寸信号驱动 |
| Phase 1（P0） | mygo 补丁：`dragPending` 清理 + 坐标基准修复 + 双击防抖；Cove 升级 mygo | 1–2 天（上游 PR）或 1 天 fork 补丁 + 回归 | 需 upstream/ fork 维护决策 |
| Phase 2（P1） | 轮询事件驱动化：resident 同步、overlap、PR、scheduler、更新检查；隐藏/失焦暂停 | 3–5 天 | 需补事件源（resident 推送）与回归 |
| Phase 2（P1） | 启动探测延后与按需化（CLI/PATH/auth/更新） | 1–2 天 | 无 |
| Phase 3（P2） | 图片缓存收紧、Vulkan 缓存治理（mygo）、pprof 诊断与内存收敛 | 2–4 天 | mygo 上游配合 |
| Phase 3（P2） | 双图形栈实验（GSK 渲染器对比）+ 可选双击偏好适配 | 2–3 天 | mygo 上游配合 |

### 4.2 风险与缓解

| 风险 | 影响 | 缓解 |
| --- | --- | --- |
| 最小尺寸过低导致 UI 挤压/不可用 | 用户体验下降 | 紧凑布局与最小尺寸同批上线；设 600x320 硬下限；逐视图截图验收 |
| Linux `SetMinimumSize` 未及时更新 `WM_NORMAL_HINTS` | 平铺仍失败 | 优先在创建窗口前用动态值；补充 `xprop`/Muffin 实测；必要时等 GTK layout 后再次应用 |
| 托盘/同步改事件驱动后丢状态 | 移动端/bots 状态陈旧 | 保留 30–60s 兜底心跳；审批与持久化路径不变；`ui.NewTester` 与既有远程测试覆盖 |
| `OnBlur` 暂停轮询导致后台状态不更新（如 PR CI 变化） | 用户切回时信息滞后 | 恢复焦点时立即刷新；只暂停 UI 展示轮询，不暂停 agent 运行/批准/持久化 |
| mygo fork 维护成本 / 上游不合并 | 长期分叉 | 先提上游 PR；补丁控制在单文件小改；若分叉则固定版本并记录升级 checklist |
| Go 内存限制调优影响 CPU/延迟 | 流式卡顿 | 先 profile，`GOMEMLIMIT` 仅作保护上限；不以牺牲流式为代价 |
| GTK/GSK 渲染器切换副作用 | 黑屏/花屏/性能回退 | 仅作为 mygo 上游实验项，默认不切；有 A/B 数据后再决定 |

### 4.3 完成定义（DoD）

1. 三个问题分别有代码改动 + 自动化测试（平铺：渲染/行为测试或集成脚本；双击：mygo 状态机单测 + X11 手工清单；性能：基线/优化后对比报告）。
2. 本机 Cinnamon X11 验证通过，并至少回归 GNOME Wayland 会话一次。
3. 性能对比数据写入仓库文档并附采样脚本与原始数据（如 `docs/design/` 或 tests 输出目录）。
4. 未引入 CGO，保持 `CGO_ENABLED=0 go build/vet/test ./...` 通过。

---

## 5. 附录：关键代码位置索引

Cove：
- `main.go:317-328` 窗口选项（MinWidth/MinHeight/TitleBar/StateKey）
- `internal/ui/nav.go:138`、`internal/ui/chat.go:403`、`internal/ui/diffpanel.go:35` 等 `DragWindow` 标题栏区域
- `internal/ui/overlap.go:21`、`internal/ui/pullrequest.go:41`、`internal/ui/prdiscovery.go:60`
- `internal/ui/resident.go:43`、`internal/ui/quota.go:32`、`internal/ui/update.go:72`、`internal/ui/agent_update.go:189`
- `internal/ui/runtime.go:384`、`internal/ui/imagecache.go:18`
- `internal/agent/env.go:411` 登录 shell PATH 探测
- `internal/bots/runtime.go:107` 调度器 ticker
- `internal/remote/server.go:551` SSE 15s 心跳

mygo（v1.0.0-beta.2 / 上游 main 同）：
- `internal/linux/window.go:383` `applyGeometry`（GTK size request）
- `internal/linux/window.go:1351-1394` `StartDrag`/`beginMove`/`checkDragStart`
- `internal/linux/window.go:1553` `useCSD`（X11 下免装饰）
- `internal/linux/window.go:1581` `TitleBarDoubleClicked`
- `internal/linux/window.go:1906/1965/2003` `laidOut`/`xConfigured`/`stateChanged`
- `internal/linux/surface.go` 点击计数与 `buttonEvent`/`motionEvent`
- `internal/platform/clicks.go` 双击计数
- `internal/linux/gpu.go`/`dmabuf.go` GSK 渲染器与 dmabuf 合成
- `ui/titlebar.go:88-145` `DragWindow`/`windowControls`
- `window.go:1351` `SetMinimumSize`；`window.go:2282+` 窗口事件；`window_state.go` StateKey 恢复
