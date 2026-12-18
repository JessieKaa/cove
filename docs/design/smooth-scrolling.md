# Cove 平滑滚动优化方案

状态：方案设计（未实施，不含业务代码改动）  
基线：Cove `main`（`third_party/mygo` 随仓 vendored，`go.mod` 使用 `replace github.com/egoist/mygo => ./third_party/mygo`）  
范围：Cove 桌面 UI + vendored MyGo `ui` 滚动引擎；移动端原生滚动不在本次范围  
相关代码：`third_party/mygo/ui/input.go`、`wheel.go`、`virtual.go`、`list.go`、`scrollto.go`、`scrollstate.go`、`scrollbar.go`、`scrollkeys.go`、`internal/ui/chat.go`、`bots.go`、`remote_bots.go`、`remote_view.go`、`questions.go`

---

## 0. 结论摘要

当前“没有平滑滚动效果”由三个独立原因叠加：

1. **虚拟列表绕过了 MyGo 的滚轮缓动。** `ui.List` 在 `engine.scroll` 中直接调用 `virtual.scroll -> scrollBy`，没有进入 `wheelScroll` 的 150ms ease-out；聊天记录、侧边栏、Diff 文件列表、Bots 列表、模型列表等主区域全部使用 `ui.List`。
2. **程序化跟随没有传动画参数。** `FollowEnd()` 没有配 `FollowAnimation(ui.Smooth)`；聊天/Bots 的 `ForceScrollBottom`、`ScrollToEnd()`、问题卡片 `ScrollTo`/`ScrollIntoView` 都使用立即跳转。
3. **其他路径保持直接偏移。** 触摸板精确事件（`Precise`）按输入事件直接 `scrollBy`；滚动条拖拽、键盘滚动没有缓动/惯性；系统 `ReduceMotion` 下所有滚动立即生效。

推荐拆成两期：

- **一期（核心手感 + 可选开关）**：在 MyGo 中让垂直虚拟列表复用 `wheelScroll` 的 150ms ease-out；Cove 聊天/Bots/远程列表补 `FollowAnimation(ui.Smooth)` 和 `ScrollTo(..., ui.Smooth)`；新增单个“平滑滚动”用户开关（默认开启，受系统 `ReduceMotion` 约束）。预计 7–12 人日。
- **二期（可选增强）**：滚动条拖拽惯性、键盘滚动缓动、触摸板/滚轮统一速度模型。预计 3–5 人日，不与一期绑定。

---

## 1. 目标与非目标

### 1.1 目标

1. 鼠标滚轮在虚拟 `ui.List` 上产生与普通 `ScrollView` 一致的缓动效果：按帧推进、支持连续滚动叠加和反向取消、最终精确落到目标偏移。
2. 聊天/Bots/远程列表的自动跟随、回到底部、问题跳转具备平滑动画；用户向上滚动后保持阅读位置，不被流式更新拉回底部。
3. 保持触摸板精确滚动（`Precise`）跟随手指的直接手感，不重复叠加惯性。
4. 保持 `ReduceMotion`、`ScrollSnap`、`OnScroll` handler、滚动链（子容器到父容器）、横向 `sideScroll`、虚拟行高动态测量的既有语义。
5. 提供一个独立、持久化的“平滑滚动”总开关：默认开启，关闭后所有拟启用平滑的滚动立即生效；系统 `ReduceMotion` 始终优先。
6. 不改变滚动条视觉、列表虚拟化策略、API 兼容性和移动端原生组件。

### 1.2 非目标

- 不把虚拟 `ui.List` 改成普通 `ScrollView`（会失去行按需渲染和长列表性能）。
- 不实现浏览器式全平台惯性滚动模型；一期的动画范围限定为非精确鼠标滚轮。
- 不修改终端 `libghostty-vt` 的 scrollback 行为。
- 不改动移动端 SwiftUI/Jetpack Compose 的滚动实现。
- 不在本次修改滚动条视觉样式或键位绑定。
- 不按页面拆分为多个细粒度开关（例如滚轮/跟随/跳转各自独立）；只提供一个总开关，降低配置和测试复杂度。

---

## 2. 现状与根因

### 2.1 滚轮路径

`third_party/mygo/ui/input.go` 的 `engine.scroll(p, dx, dy, precise)` 顺序：

1. 调用命中元素到祖先的 `OnScroll` handler；
2. 遇到虚拟列表（`x.onScroll != nil && x.virt != nil`）时调用 `virtual.scroll`；
3. 对普通滚动容器判断 `style.scrolls()` 后：
   - `!precise && !reduceMotion`：`e.wheelScroll(id, dx, dy)`，使用 `wheel.go` 的 150ms 三次缓出 `1-(1-f)^3`；
   - `precise` 或 `reduceMotion`：直接 `e.scrollBy`。

`third_party/mygo/ui/virtual.go:261` 把 `x.onScroll = v.scroll`，而 `v.scroll` 在 `virtual.go:435-455` 直接调用 `v.scrollBy(float64(dy))` 并返回 `true`。结果：

- `ui.List`（聊天、侧边栏、Diff 文件列表、Bots、模型/会话列表、远程历史）的滚轮直接按事件跳 40–50 DIP，无 150ms 缓动；
- 普通 `ScrollView`（Settings、命令面板、部分弹窗）的鼠标滚轮已有缓动，但触摸板精确事件仍是直接跟随。

### 2.2 程序化滚动路径

- `ui.ScrollState.ScrollTo(x, y, a...)` 无 `a` 时立即生效；只有传 `ui.Smooth` 才创建 motion track。
- `ui.List.ScrollTo(i, align, a...)` 只有传动画才调用 `virtual.glideTo`；`ScrollToEnd()` 当前无参数，直接 `v.show(v.n-1, style.End)`。
- `ListElement.FollowEnd()` 只有在同时调用 `FollowAnimation(a)` 后才设置 `v.glide`；`virtual.followEnd` 只有 `v.glide != nil` 才会产生 `lagFrom`/`glideAt` 缓动，否则下一帧直接钉到末尾。

Cove 当前调用点：

| 位置 | 现状 | 影响 |
| --- | --- | --- |
| `internal/ui/chat.go:146-173` | `ui.List(...).FollowEnd()` 无 `FollowAnimation`；`ForceScrollBottom` 使用 `st.ScrollTo(0, math.MaxFloat32)` + `list.ScrollToEnd()` | 流式输出/新消息/发送消息直接贴底 |
| `internal/ui/chat.go:215-217` | 回到底部按钮 `pane.chatList.ScrollToEnd()` | 立即跳到底部 |
| `internal/ui/bots.go:1494-1544` | `renderBotTranscriptList` 同样 `FollowEnd()` 无动画，按钮/强制滚动无动画 | Bot 对话滚动与聊天一致跳变 |
| `internal/ui/remote_bots.go:935-948` | 远程 Bot transcript 同问题 | 移动端远端对话跳变 |
| `internal/ui/remote_view.go:218` | 远程历史 `FollowEnd()` 无 `FollowAnimation` | 远程会话新消息直接跳 |
| `internal/ui/questions.go:1134` | `pane.chatList.ScrollTo(index, style.Start)` 无动画；`ScrollIntoView` 未设置 `Animation` | 问题卡片/详情跳转生硬 |
| `internal/ui/sidebar.go:179` | 虚拟 `ui.List` | 滚轮直接跳；无代码调用点需改，依赖 MyGo 修复 |
| `internal/ui/diffpanel.go:158-208` | Diff 文件列表是 `ui.List` | 滚轮直接跳；Diff 编辑器 `SetScrollY` 另行处理 |

### 2.3 其他直接滚动路径

- **滚动条拖拽**：`third_party/mygo/ui/scrollbar.go:773-824` 的 `dragBar` → `dragTo` 线性映射直接 `scrollBar`/`scrollBy`，无释放惯性。
- **键盘滚动**：`third_party/mygo/ui/scrollkeys.go` 直接 `scrollBy`/列表 `scrollBy`。
- **触摸板**：平台 `Precise: true` 的 `PointerScroll` 走直接 `scrollBy`；macOS 依赖系统 momentum 事件，Linux 取决于 GDK/Wayland/libinput 事件粒度。
- **ReduceMotion**：`input.go` 的 `!e.reduceMotion` 关掉 wheel glide，`scrollto.go:195` 与 `virtual.glideTo` 在 `reduceMotion` 下直接跳转。

---

## 3. MyGo 层设计：虚拟列表滚轮缓动

### 3.1 核心约束

当前 `wheelGlide` 只适配节点 `scrollX/scrollY`：

```go
type wheelGlide struct {
    id           nodeID
    gen          uint32
    start        time.Time
    dx, dy       float32
    toX, toY     float32
    lastX, lastY float32
}
```

`newWheelGlide` 读取 `e.x(id).scrollX/scrollY`，`glideWheels` 调用 `e.scrollBy(g.id, ddx, ddy)`。虚拟列表的实际位置由 `virtual.anchor/off` 和 `virtual.bar()` 管理，节点上的 `scrollY` 不承载列表偏移，因此必须把 glide 抽象为“逻辑滚动目标 + 步进函数”，不能直接复用现有实现。

### 3.2 建议抽象

在 `third_party/mygo/ui` 内部新增虚拟感知的滚动步进接口（不暴露给应用层）：

```go
// 逻辑滚动目标：普通容器读取 xe.scrollX/Y，虚拟列表读取 virtual.bar()
type scrollTarget interface {
    offset(id nodeID) (x, y float32)
    step(id nodeID, dx, dy float32) bool
}

// virtual 实现：
func (v *virtual[T, K]) wheelScrollBy(dy float32) bool
func (v *virtual[T, K]) wheelCanScroll(dy float32) bool
```

设计要点：

1. **读取逻辑偏移**：统一使用现有 `scrollto.go` 的 `scrollOffset(xe)`/`scrollLimits` 思路，普通容器取 `xe.scrollX/Y`，虚拟列表取 `v.bar()` 的 offset/max。
2. **目标构造**：`newWheelGlide` 使用逻辑 offset 计算 `toX/toY`；虚拟列表一期只处理垂直 `dy`，`dx != 0`（Shift+滚轮/横向 sideScroll）保持现有直接路径，避免改变横向行为。
3. **步进**：
   - 普通容器继续 `e.scrollBy`；
   - 虚拟列表调用 `v.wheelScrollBy(dy)`，内部复用 `v.scrollBy(float64(dy))`，并在用户手势开始时设置 `v.userMoved = true`、`v.noteUser()`；
   - 每帧步进不重复调用 `noteUser()`，避免把 `EndReached`/`FollowEnd` 语义放大。
4. **边界判断**：进入 glide 前用 `v.wheelCanScroll(dy)` 检查 `n>0`、`dy>0 && !v.atEnd`、`dy<0 && (v.anchor>0 || v.off>0)`；不能滚动时返回 `false`，让 `engine.scroll` 继续尝试父容器，保持滚动链。
5. **行高变化修正**：`wheelGlide.shifted` 读取当前逻辑 offset；虚拟列表在滚动中测量新行导致 `bar()` 变化时，目标按差值修正，落到最终位置时不跳跃。
6. **用户接管**：
   - 反向滚轮：`wheelScroll` 已支持取消旧目标并叠加新位移，虚拟列表沿用；
   - 直接触摸板/键盘/滚动条操作：`stopWheel(id)` 中断 glide，再执行直接滚动；
   - 到达边界：停止 glide，不残留动画。
7. **不改 snap**：虚拟列表存在 `ScrollSnap` 时保持当前 `e.snap.notch` 直接路径，避免与 snap 动画竞争。
8. **不改 `ReduceMotion`**：`reduceMotion` 或 `precise` 时保持现有直接 `v.scroll` 路径，不让触摸板出现拖尾。

### 3.3 `engine.scroll` 分支调整

`third_party/mygo/ui/input.go:1527-1555` 当前虚拟列表分支在 `OnScroll` 后直接返回。建议改为：

```text
OnScroll handler（保持最高优先级）
  ↓ 未消费
虚拟列表：
  - precise || reduceMotion || snap != nil || dx != 0
      → 现有 v.scroll 直接路径
  - 否则 vertical dy != 0：
      → wheelCanScroll(dy)
          → 不可滚动：返回 false，交给父容器
          → 可滚动：e.wheelScrollVirtual(id, 0, dy)（或统一 wheelScroll 逻辑目标）
  ↓
普通 ScrollView 现有逻辑不变
```

### 3.4 程序化 API 补充（可选但建议）

现有 `ListElement.ScrollToEnd()` 无动画参数，建议做**向后兼容的 variadic 扩展**：

```go
func (l *ListElement[T, K]) ScrollToEnd(a ...Animation)
```

- 无参数：保持当前 `show(v.n-1, style.End)` 行为；
- 有参数且非 `ReduceMotion`：记录 `following=true`，调用 `glideTo(v.n-1, style.End, a)`；
- `ScrollTo`、`FollowAnimation`、`ScrollState.ScrollTo(..., ui.Smooth)` 保持原签名；
- 对外不新增必须使用的 API，Cove 可按场景逐步迁移。

---

## 4. Cove 侧设计

### 4.1 一期必改调用点

1. **聊天列表** `internal/ui/chat.go`
   - `list.FollowEnd().FollowAnimation(ui.Smooth).Key(...).TrackScroll(st)`
   - `ForceScrollBottom`：
     - 使用 `st.ScrollTo(0, math.MaxFloat32, ui.Smooth)`；
     - 若保留 `list.ScrollToEnd()`，改用 `list.ScrollToEnd(ui.Smooth)`（依赖 3.4）；
   - 回到底部按钮：`pane.chatList.ScrollToEnd(ui.Smooth)`；
   - 用户手动向上滚动时继续依赖 `FollowEnd` 的 `userMoved` 停止跟随；保持现有 `HoldPlace` 与滚动位置测试。
2. **Bots 列表** `internal/ui/bots.go:1494-1544`
   - `FollowEnd().FollowAnimation(ui.Smooth)`；
   - `forceScroll` 与回到底部按钮改 `ScrollTo(..., ui.Smooth)` / `ScrollToEnd(ui.Smooth)`。
3. **远程 Bots** `internal/ui/remote_bots.go:935-948`
   - 同步 `FollowAnimation(ui.Smooth)` 和按钮/forceScroll 平滑。
4. **远程历史** `internal/ui/remote_view.go:218`
   - 按消息流是否实时增长追加 `FollowAnimation(ui.Smooth)`；若历史只加载一次，可保持无跟随。
5. **问题跳转** `internal/ui/questions.go`
   - `ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start, Animation: &ui.Smooth})`；
   - `pane.chatList.ScrollTo(index, style.Start, ui.Smooth)`。

### 4.2 一期不改调用点

- `internal/ui/sidebar.go:179`：虚拟列表滚轮由 MyGo 3 节直接受益，不改业务代码。
- `internal/ui/diffpanel.go:158-208`：Diff 文件列表由 MyGo 滚轮修复受益；Diff 预览编辑器内部 `SetScrollY` 跳转另开范围。
- `internal/ui/settings.go`、`onboarding.go`、`commandpalette.go`、`inbox.go` 等普通 `ScrollView`：保留现有 `wheelScroll` 逻辑。
- `internal/ui/bots_modals.go`、`tabs.go` 等显式 `ScrollTo(0,0)`/列表切换重置：保持立即归零，避免弹窗/切换场景拖尾。
- `internal/ui/chat.go:3949`（终端 tray 自动贴底）可按产品体验纳入二期，避免一期改动面扩散。

### 4.3 非目标边界

- 不把 `ui.List` 替换成 `ScrollView`。
- 不统一改 `ui.Scrollbar` 行为；滚动条拖拽惯性放二期。
- 只引入一个总开关，不按滚动入口拆多个配置项；`ReduceMotion` 继续作为系统级无障碍开关。

### 4.4 平滑滚动总开关

#### 4.4.1 配置模型

在 `internal/config/prefs.go` 的 `Preferences` 增加三态布尔字段（与 `TUIEnabled`/`BackgroundRuns` 风格一致）：

```go
SmoothScrolling *bool `json:"smooth_scrolling,omitempty"`
```

辅助方法与默认值：

```go
func (p Preferences) SmoothScrollOn() bool {
    return p.SmoothScrolling == nil || *p.SmoothScrolling
}
```

- 默认值：**开启（true）**；旧配置没有该字段时按 `true` 处理，保持新版本默认启用平滑滚动的产品体验。
- 用户关闭后保存 `false`；重新开启保存 `true`。
- 不新增版本号或强制迁移；该字段由现有 `Save`/`Load` 自动持久化。
- 若产品决定首版严格保持旧行为，可把缺省值设为 `false`；字段、设置页和运行时逻辑保持不变。默认值作为发布前唯一需要确认的产品开关。

#### 4.4.2 MyGo 运行时开关

MyGo 当前 `ui.Preferences` 已有 `ReduceMotion` 等系统偏好，但没有应用自定义的滚动偏好。建议新增零值安全的字段和窗口 setter：

```go
// third_party/mygo/ui/material.go
type Preferences struct {
    // ...现有字段...
    // NoSmoothScrolling disables the app's opt-in scroll glide/animation.
    NoSmoothScrolling bool
}
```

在 engine 中维护有效判定：

```text
smoothEnabled = !prefs.ReduceMotion && !prefs.NoSmoothScrolling
```

- `ReduceMotion` 优先级高于用户开关：系统要求减少动效时，即使用户打开开关也立即滚动。
- MyGo 入口：
  - `ui.Window` 增加 `SetSmoothScrolling(on bool)`（或等价 `SetNoSmoothScrolling`）；内部将 `NoSmoothScrolling` 合并进 `windowHost.preferences()`，并调用 `e.setPreferences(...)`。
  - 或 `mygo.WindowOptions` 增加初始值并在 `NewWindow` 后设置；`main.go` 创建窗口时传入 `app.SmoothScrolling`，确保首帧生效。
  - `ui.Tester` 支持 `SetPreferences(ui.Preferences{NoSmoothScrolling: true})` 或 `SetSmoothScrolling`，供无头测试使用。
- 有效判定覆盖所有平滑路径：
  - `input.go`：非精确滚轮进入 `wheelScroll` 前检查 `smoothEnabled`；
  - `wheel.go`：关闭时不再创建 glide，并清理当前进行中的 glide；
  - `scrollto.go` / `virtual.go`：`ScrollState.ScrollTo`、`List.ScrollTo`、`ScrollToEnd`、`FollowAnimation` 在关闭时直接落到目标；
  - 普通 `ScrollView` 现有 150ms wheel glide 也受总开关控制，保持“一处关闭、全局一致”。
- 运行时切换：
  - 从开启切到关闭：清除 `e.wheels`，正在移动的 `propScroll` motion track 直接跳到目标；后续滚轮/FollowEnd/ScrollTo 立即生效；
  - 从关闭切到开启：仅影响后续交互，不重放历史滚动；
  - 不因切换触发全量布局或重建列表。

#### 4.4.3 Cove 配置、状态与设置 UI

- `internal/ui/app.go`：
  - `App` 增加 `SmoothScrolling bool`，`NewApp` 初始化为 `true`；
  - `ApplyPreferences` 读取 `p.SmoothScrollOn()`；
  - `savePreferences` 写回 `SmoothScrolling: boolPtr(a.SmoothScrolling)`；
  - 在窗口创建/设置变更时调用 `a.Win.SetSmoothScrolling(a.SmoothScrolling)`（`main.go` 的 `mygo.NewWindow` 之后或 `WhenReady` 首帧前；确保启动即生效）。
- `internal/ui/signals.go`：增加 `smoothScrolling *ui.Signal[bool]`，初始化、同步、持久化复用现有 `TUIEnabled`/`BackgroundRuns` 模式。
- `internal/ui/settings.go`：
  - 放在 **Settings → Appearance**（与视觉/动效设置同组），使用现有 `components.Switch`；
  - 标题/描述示例（同步 8 个 locale）：
    - `settings.appearance.smoothScrolling`: `"Smooth scrolling"`
    - `settings.appearance.smoothScrollingDesc`: `"Animate wheel scrolling and jump-to-bottom/follow transitions. System Reduce Motion still takes priority."`
    - 中文：`"平滑滚动"` / `"为滚轮滚动、回到底部和自动跟随启用动画；系统“减少动态效果”开启时仍立即滚动。"`
  - 搜索关键词：`scroll`、`smooth`、`平滑`、`滚动`、`动效`；
  - 切换回调：更新 `a.SmoothScrolling`、调用 `a.Win.SetSmoothScrolling(on)`、`a.savePreferences()`、`a.markSettings()`/`a.markChat()`；
  - 不新增其他开关或子菜单。
- 兼容性：普通 `ScrollView`（Settings/命令面板等）也受总开关影响；关闭后恢复当前“直接滚动”体验，保持与系统 `ReduceMotion` 一致的行为。

#### 4.4.4 开关验收

- 默认开启时，虚拟列表滚轮/FollowEnd/跳转平滑；关闭后三者在同一帧直接到达目标，不残留进行中的 glide。
- 系统 `ReduceMotion` 为 true 时，无论用户开关状态都立即滚动。
- 开关状态写入 `preferences.json`，重启后保持；旧配置缺字段按默认值处理。
- 多窗口/分裂面板共享同一 app 级设置；窗口创建时首帧前已应用。
- 运行时快速切换不崩溃、不泄漏 wheel/motion 帧循环；设置页文案 8 个 locale 全部同步。

---

## 5. 兼容性与风险

### 5.1 API 兼容

- `ScrollTo`、`FollowEnd`、`FollowAnimation`、`ScrollIntoView` 保持签名；
- `ScrollToEnd` 采用 variadic `a ...Animation`，旧调用保持行为不变；
- `wheelGlide`、`virtual` 的改动限制在 `third_party/mygo/ui` 内部，不改变 `ui.List` 对外契约；
- 不改变普通 `ScrollView` 在非精确滚轮下的 150ms 默认行为，也不改变触摸板精确事件；总开关关闭时统一回归立即滚动。
- 新配置字段 `smooth_scrolling` 使用 `omitempty` 三态指针；旧 JSON 缺省按默认值 `true` 处理。

### 5.2 关键风险

| 风险 | 说明 | 缓解 |
| --- | --- | --- |
| 虚拟 anchor/off 与 glide 脱节 | `wheelGlide` 若继续读写 `xe.scrollY`，列表不会移动或落点错误 | 使用逻辑 offset/step 抽象，统一走 `virtual.bar()` 和 `v.scrollBy` |
| 行高动态测量导致落点漂移 | 滚动到未测量行时 `bar()` 变化 | 每帧按 `wheelGlide.shifted` 重算目标；新增长短行测试 |
| 与 FollowEnd 冲突 | 流式输出时用户滚轮上翻，被自动跟随拉回底部 | `v.userMoved`/`noteUser` 在开始时标记；沿用并加强 `bots_scroll_test.go`/`stream_test.go` |
| 触摸板出现拖尾 | 对 `Precise` 事件再做 150ms glide 会与 OS momentum 叠加 | 仅 `!precise && !reduceMotion` 进入 glide，精确事件保持直接 |
| Snap/横向行为回归 | 新路径可能绕过 `ScrollSnap` 或影响 `sideScroll` | 一期虚拟列表仅垂直非 snap 路径启用 glide；横向保持旧路径 |
| 测试大面积失效 | 现有 `tester.Scroll/Wheel` 断言多数按立即偏移检查 | 测试区分“立即断言”和“推进帧断言”；无关测试可用 `ReduceMotion` 或推进帧 |
| 性能下降 | 每帧虚拟列表重新布局/重绘 | glide 仅 150ms，复用现有 `wheelGlide` 帧循环；不在滚动中新增全量布局；补长列表基准 |

### 5.3 测试范围

Cove 现有测试中约 **13 个文件**包含滚动相关用例，共有 **20 处** `tester.Scroll` / `tester.Wheel` 及约 **35 处**滚动相关调用/断言会受影响：

- `internal/ui/app_test.go`、`stream_test.go`、`bots_scroll_test.go`、`bots_test.go`、`sidebar_test.go`、`modelpicker_test.go`、`diffpanel_test.go`、`onboarding_test.go`、`compact_window_test.go`、`quota_test.go`、`images_test.go`、`question_history_test.go`、`remote_bots_test.go`。

测试策略：

1. 不相关测试：在测试 setup 使用 `ReduceMotion`（或 Tester 的 instant 模式）保持立即断言，或滚动后推进若干帧至稳定；
2. 新增专项测试：
   - 虚拟列表非精确滚轮产生中间帧，约 150ms 后落到目标；
   - 连续滚轮叠加、反向滚动取消旧 glide；
   - 到达列表首尾时停止并正确向父容器传递；
   - 滚动中行高变化（长 Markdown/展开的工作日志）落点不漂移；
   - 流式更新 + 用户上滚不被 `FollowEnd` 拉回；
   - `ReduceMotion`、精确触摸板事件、`ScrollSnap`、横向 side scroll 保持原行为；
   - 聊天/Bots/问题卡片的 `ScrollTo`/`FollowAnimation` 平滑动画；
   - 开关默认开启/关闭立即滚动、持久化往返、旧配置缺省值、运行时切换清理 glide、`ReduceMotion` 覆盖用户开关。
3. 不相关旧测试可使用 `SmoothScrolling` 关闭模式或推进帧保持稳定；涉及开关的测试必须覆盖 8 个 locale 文案同步。
4. `CGO_ENABLED=0 go build ./...`、`go vet ./...`、`go test ./...` 全量通过；MyGo 改动优先补独立 `third_party/mygo/ui` 测试（若当前 vendored 目录无测试文件，则在 Cove 侧加 `ui.NewTester` 合成测试并保留最小框架测试入口）。

---

## 6. 实施拆分与工作量

| 阶段 | 工作包 | 内容 | 估算（单人） |
| --- | --- | --- | --- |
| 一期 | MyGo 虚拟滚轮 glide | `input.go`、`wheel.go`、`virtual.go` 逻辑 offset/step 抽象；边界/反向/行高修正 | 2–4 人日 |
| 一期 | MyGo API 兼容扩展 | `ScrollToEnd(a ...Animation)`（可选）；保持旧调用无动画 | 0.5 人日 |
| 一期 | Cove 程序化平滑 | `chat.go`、`bots.go`、`remote_bots.go`、`remote_view.go`、`questions.go` | 1–2 人日 |
| 一期 | 平滑滚动总开关 | MyGo 偏好/setter、`internal/config/prefs.go`、`app.go`、`signals.go`、`settings.go`、8 locale 文案、运行中切换清理 | 1.5–3 人日 |
| 一期 | 测试适配与新增 | 13 个测试文件中的滚动断言迁移；虚拟 glide/Follow/触摸板/ReduceMotion/开关专项测试 | 2–3 人日 |
| 二期 | 滚动条/键盘惯性 | `scrollbar.go`、`scrollkeys.go`、平台输入速度模型 | 3–5 人日 |

**一期总计约 7–12 人日**（基础平滑 5–9 人日 + 开关增量 1.5–3 人日）；二期按产品体验要求单独排期。若一期只做 Cove 调用点（不改 MyGo），约 1–2 人日，但主聊天区/侧边栏滚轮仍会跳，不建议作为最终方案。

---

## 7. 验收标准

1. 鼠标滚轮在聊天记录、侧边栏、Diff 文件列表、Bots 列表上产生可见缓动帧，约 150ms 内精确落到目标；连续滚动叠加稳定。
2. 聊天/Bots 流式跟随、回到底部、问题跳转平滑；用户滚轮向上后读取位置保持，不被流式更新拉回。
3. 触摸板精确滚动、`ReduceMotion`、`ScrollSnap`、横向滚动、子容器到父容器的滚动链行为不回归。
4. 长消息、动态行高、展开/折叠内容滚动过程中不出现 anchor 跳变或落点偏移。
5. 现有 `internal/ui` headless 测试完成迁移后全部通过；新增滚动专项测试覆盖上述场景。
6. 平滑滚动开关默认开启且可持久化关闭；关闭后滚轮/跟随/跳转立即生效，运行时切换清理进行中的 glide，`ReduceMotion` 始终优先。
7. `CGO_ENABLED=0 go build ./...`、`go vet ./...`、`go test ./...` 通过；无后台 goroutine 泄漏和帧率明显回退。

---

## 8. 关键文件清单

### MyGo

- `third_party/mygo/ui/input.go`：`engine.scroll` 虚拟列表分发顺序
- `third_party/mygo/ui/wheel.go`：`wheelGlide` 逻辑 offset/step、虚拟列表支持
- `third_party/mygo/ui/virtual.go`：`virtual.scroll`/`scrollBy`/`wheelCanScroll`/`noteUser`/`userMoved` 交互
- `third_party/mygo/ui/list.go`：`ScrollToEnd` 可选动画参数
- `third_party/mygo/ui/scrollto.go`、`scrollstate.go`：确认 `ScrollTo`/motion 对虚拟列表的既有行为
- 开关：`third_party/mygo/ui/material.go`（`Preferences.NoSmoothScrolling`）、`third_party/mygo/ui/engine.go`/`window.go`（运行时偏好与窗口 setter）、`third_party/mygo/window.go`（`SetSmoothScrolling` 对接）
- 二期：`third_party/mygo/ui/scrollbar.go`、`scrollkeys.go`

### Cove

- 一期：`internal/ui/chat.go`、`bots.go`、`remote_bots.go`、`remote_view.go`、`questions.go`
- 开关：`internal/config/prefs.go`、`internal/ui/app.go`、`signals.go`、`settings.go`、`main.go`、`internal/i18n/locales/*.json`
- 测试：上述 13 个 `internal/ui/*_test.go` 文件及新增滚动/开关专项测试
- 不修改：`sidebar.go`（自动受益）、`diffpanel.go` 文件列表（自动受益）、普通 `ScrollView` 页面（保持现状）
