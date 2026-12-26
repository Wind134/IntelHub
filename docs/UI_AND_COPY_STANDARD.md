# UI 文案、设置控件与动效统一规范

本规范适用于 `client/` 下的所有现有模块重构及未来新增功能模块。每次提交前请逐项自查。

---

## 一、用户可读文案规范（严禁工程黑话）

所有界面文案以“非技术背景的普通投资/资讯用户一眼看懂”为第一准则，禁止将架构名词、英文缩写或内部表结构名直接呈现给用户。

### 禁用词 → 标准替代词对照表

| 禁用内部词 / 黑话 | 标准直白中文 |
|---|---|
| 独立侧车 / Sidecar | 自动交易引擎 |
| 影子账本 / SHADOW | 模拟账户 |
| 风控护栏 / 硬护栏 | 风险限制 / 规则限制 |
| 通道配置 | 券商与交易所连接 |
| 门控与安全底座 | 行情与交易状态 |
| 审计链 | 记录校验 |
| Kill-Switch / 紧急熔断 Kill-Switch | 一键暂停全部交易 |
| Dry-Run / Paper（单独使用） | 仅模拟交易 |
| HA-SafeMode | 安全保护（暂停新买入） |
| 拟买提案 | 模拟买入 |
| 交易意图 / OrderIntent / Intent | 待确认交易单 / 交易单 |
| TTL / 5m TTL | 有效期（5 分钟内有效） |
| 多周期共振扫描 | 检测行情信号 |
| Forward 胜率榜 / Forward 样本 | 历史信号准确度统计 |
| 零 Token 日终结算 | 每日收益小结 |
| EV / SG / MM / ST-TP | 大盘环境过滤 / 买入条件 / 仓位控制 / 止损止盈规则 |
| 5分钟对账 | 核对账户余额 |
| FRESH / STALE / CLOSED | 行情正常 / 行情延迟 / 休市中 |
| ONLINE / OFFLINE | 已连接 / 未连接 |

---

## 二、设置项与控件风格统一规范

1. **统一入口**：所有新模块的配置项均接入主设置页 `SettingsView`，业务 Tab 内按钮只负责跳转至对应设置分区（特殊高频操作如“一键暂停全部交易”除外）。
2. **Windows 桌面端控件标准**（`client/lib/desktop/winui_controls.dart`）：
   - 设置项行：`WinSettingsRowCard` + `WinToggleSwitch(reducedMotion: store.reducedMotion)`
   - 文本/数字输入框：`WinTextBox`（上方配简短清晰标签文字）
   - 操作按钮：`WinButton`（`accent` / `standard` / `subtle` / `danger`）
   - 分段切换：`WinSegmentedBar` 或 `CapitalSegmentedToggle`
   - 弹窗：`showWinContentDialog` 或 `showIntelDialog(isDesktop: true)`
   - **禁止**：在桌面端设置或业务弹窗中使用裸 `SwitchListTile`、`Switch`、`TextField(OutlineInputBorder)`、`AlertDialog`。
3. **Android 移动端控件标准**：
   - 设置卡片：圆角 `16`，内边距 `14`，背景 `t.cardBg`，边框 `t.borderSubtle`
   - 开关：`Switch.adaptive`
   - 输入框：`TextField` + `OutlineInputBorder(borderRadius: BorderRadius.circular(12))`
   - 按钮：`FilledButton` / `OutlinedButton` / `TextButton`
   - 抽屉：`showIntelBottomSheet`（顶部居中 `36×4` 圆角拖拽指示条，适配键盘与底部安全区）
4. **主题与字体令牌**：
   - 颜色、圆角、字重与可变字体轴（`wRegular` / `wSemiBold` / `varRegular` / `varSemiBold`）统一来自 `context.intelTokens`。

---

## 三、动效与触感反馈统一规范

1. **统一转场入口**（`client/lib/design/motion_physics.dart`）：
   - 桌面弹窗：`showIntelDialog(isDesktop: true)` / `showWinContentDialog`
   - 移动抽屉：`showIntelBottomSheet`
   - 禁止裸调 `showDialog` 或 `showModalBottomSheet`。
2. **统一曲线与时长**：
   - 桌面端：`MotionPhysics.fluentStandard` / `MotionPhysics.fluentDecel`，搭配 `winuiNavIndicator` / `winuiSelectorSlide` / `winuiAiDrawer` / `winuiExpander` / `winuiDrillIn`。
   - 移动端：`MotionPhysics.m3Emphasized` / `MotionPhysics.m3Spring`，搭配 `m3CategorySlide` / `m3SheetMorph` / `m3DetailOpen`。
   - **禁止**在业务组件中写死 `Curves.easeOut` 等与主框架不一致的曲线（尤其是 `AnimatedSwitcher` 的 `switchInCurve` / `switchOutCurve`）。
3. **无障碍降级**：所有动画时长必须经过 `MotionPhysics.resolve(...)` 或 `MotionPhysics.resolveWithContext(...)`，严格遵守用户的 `reducedMotion`（精简动效）设置。
4. **触感反馈**：移动端标签切换、开关、确认与危险操作统一调用 `IntelHaptics`。

---

## 四、新模块 PR 自查清单

- [ ] 全文检索确认无工程黑话残留。
- [ ] 设置项已接入 `SettingsView`，桌面/移动分别使用对应标准控件。
- [ ] 所有弹窗/抽屉走 `MotionPhysics` 封装入口并响应 `reducedMotion`。
- [ ] 新增/修改文案已同步更新 Flutter Widget 测试并全部通过。
