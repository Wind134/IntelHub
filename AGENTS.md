# IntelHub 项目开发规范

所有新增模块、重构页面与日常迭代必须严格遵守以下规范（详见 [docs/UI_AND_COPY_STANDARD.md](docs/UI_AND_COPY_STANDARD.md)）：

1. **用户可读文案（严禁工程黑话）**
   - 界面面向终端用户，所有标题、状态标签、按钮、提示语和弹窗文案必须使用直白中文，让用户一眼看懂“在做什么、当前什么状态、点下去会发生什么”。
   - 禁止在 UI 中直接暴露内部实现名词，如：`独立侧车 / Sidecar`、`影子账本`、`风控护栏`、`门控与安全底座`、`审计链`、`Kill-Switch`、`Dry-Run / Paper`、`交易意图 / Intent / TTL`、`拟买提案`、`多周期共振扫描`、`Forward 胜率榜`、`零 Token 日终结算`、`EV / SG / MM / ST-TP`、`HA-SafeMode`。

2. **设置与控件风格全局统一**
   - 所有新模块的设置项统一收口至主设置页 `SettingsView`，禁止在业务 Tab 内自建独立风格的设置面板或弹窗。
   - **桌面端（Windows）**：设置行与表单必须复用 `WinSettingsRowCard`、`WinToggleSwitch`、`WinTextBox`、`WinButton`、`WinSegmentedBar`、`showWinContentDialog`；禁止在桌面端混用裸 Material `SwitchListTile`、`Switch`、`TextField(OutlineInputBorder)` 或 `AlertDialog`。
   - **移动端（Android）**：统一使用圆角卡片（`borderRadius: 16`）、`Switch.adaptive`、`OutlinedButton` / `FilledButton`、`showIntelBottomSheet`（带顶部 36×4 拖拽指示条）及圆角输入框（`borderRadius: 12`）。
   - 色彩、间距与字体变量轴统一通过 `context.intelTokens` 读取。

3. **动效与交互全局统一**
   - 所有弹窗、确认框、底部抽屉必须通过 `showIntelDialog` / `showWinContentDialog` / `showIntelBottomSheet` 打开，禁止裸调 `showDialog` 或 `showModalBottomSheet`。
   - 所有过渡动画（`AnimatedSwitcher`、`AnimatedContainer` 等）必须使用 `MotionPhysics` 令牌（桌面端 `fluentStandard` / `fluentDecel` + `winui*` 时长，移动端 `m3Emphasized` + `m3*` 时长），并严格响应 `reducedMotion`。
   - 移动端关键点击、切换与危险操作统一调用 `IntelHaptics`。

4. **Git 与代码约定**
   - Git Commit 信息使用简洁中文（如 `优化：量化页与设置文案去黑话、控件动效全局统一`）。
   - 代码注释精简克制，优先复用现有公共组件与工具函数。
