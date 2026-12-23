# RouterVPN UI 设计规范

本文件记录当前管理面板的视觉与交互约定，供后续改动保持一致；实现位于 `web/assets/css/*.css`（按 tokens / layout / components / responsive / ui-enhancements 拆分）与 `web/assets/js/*.js`。

## 1. 布局与断点

- 桌面：左侧 220px 导航 + 顶栏 + 主内容区；`.content` 最大宽度 1180px。
- 顶栏：标题/副标题在左，右侧分为“全局工具组”（搜索 / 主题 / 刷新）和账号菜单。
- 移动端（≤900px）：底部导航栏（高度 56px），主内容底部预留空间避免被遮挡。
- 抽屉：桌面宽 560–640px；移动端全屏；用户详情和新建用户均有吸底操作区。
- 断点：1100px（设置网格 3→2 列）、900px（移动导航）、760px（表格转卡片/单列表单）、560px（进一步压缩信息）。

## 2. 颜色与主题

三套主题通过 `:root`、`:root[data-theme="dark"]`、`:root[data-theme="ultra"]` 定义，所有组件只使用 CSS 变量：

- 背景/表面：`--bg`、`--surface`、`--surface-2`、`--card`
- 文字：`--ink`、`--muted`、`--text`
- 分隔线：`--line`、`--line-strong`
- 主色：`--accent`、`--accent-fill`、`--accent-fill-hover`、`--accent-soft`、`--accent-border`
- 语义：`--green`、`--amber`、`--red` 及对应 `-soft` / `-border`

状态同时使用文字 + 颜色，不允许仅靠颜色区分。全站 7 个页面 × 3 个主题的对比度不得低于 WCAG AA（正文 4.5:1、大字 3:1）。

## 3. 字体层级

- 页面标题 `.topbar h1`：22px（移动 19px）
- 分区标题 `.section-head h2`：16px，不换行（移动端窄屏由父级换行，标题保持单行）
- 卡片/抽屉小标题 `h3`：13px，650 字重
- 正文：默认 13px；辅助文字 `.subtle` / `.muted` / `.page-sub`：12.5px，行高 1.55
- 表头：12px，550 字重；表格正文 12.5–13px

## 4. 控件

- 普通按钮/输入框：最小高度 44px，圆角 8px；表格行内操作按钮桌面 32px、移动 38px。
- 主操作：每屏最多一个 `.primary`；表格行内不放蓝色 `.primary` 按钮。
- 危险操作：`.danger` 只在确认弹窗、危险区或明确破坏性动作中使用，不与普通导航并列。
- 焦点：全局 `:focus-visible` 使用 2px `var(--accent)` 外环；抽屉/弹窗需焦点陷阱、Esc 关闭、关闭后焦点归还。
- 图标按钮必须有 `aria-label` / `title`；输入控件必须有 `label[for]`、包裹 label 或 `aria-label`。

## 5. 保存与反馈

- 配置表单（用户详情、服务配置、设置、计费规则）统一“保存更改 / 放弃”，有未保存修改时才显示吸底/提示条。
- 即时控制（服务启停/重启、断开在线会话、充值、重置密码/PSK）明确标为立即生效，独立于表单保存。
- 轮询刷新遇到未保存表单（`form[data-dirty="1"]`、`S.drawerDirty`、服务设置 `data-dirty`）时不得重绘编辑区。
- 确认框按钮写具体动作（“重启 OpenVPN”“删除用户”），不使用模糊“确定”。

## 6. 页面与组件约定

- 概览：资源监控 + 实时监控 + 主机与面板 + 接口状态始终直接展示；系统监控是概览核心，不做默认折叠。
- 用户列表：状态筛选 chips、搜索、批量操作栏；移动端转卡片（含状态/隧道 IP/流量/操作）。
- 计费：规则模板表 + 用户计费概览表；移动端两张表都转卡片。
- 日志：概览条 + 级别 chips 计数 + 分类/搜索；列表最多显示最近 1000 条事件。
- 服务：每张卡片分“运行控制（立即生效）”与“接入配置（保存后生效）”；端口/开机自启/LZO 共用页面唯一“保存服务设置”吸底栏。
- 抽屉：用户详情三个标签（接入与权限 / 计费与配额 / 凭据与配置）；顶部显示在线状态与隧道摘要；凭据默认遮罩、按需显示/复制。
- 常用组件类：`summary-strip`、`filter-chips`、`badge`、`panel`、`table-wrap`、`drawer-tabs`、`drawer-save-bar`、`drawer-user-summary`、`user-session-list`、`service-config-block`、`notice`、`empty`、`form-error`。

## 6.1 前端组件辅助模块

`web/assets/js/components.js` 提供无构建依赖的 HTML 渲染辅助函数，供各页面复用：

- `uiSummaryStrip(items, className, ariaLabel)`：顶部统计摘要条（概览、计费、日志、连接等）
- `uiFilterChips(items, active, dataAttr, ariaLabel)`：带计数与 `aria-pressed` 的筛选 chips（用户、连接、日志）
- `uiStatusBadge(text, cls, title)`：语义状态徽标
- `uiEmptyState(title, body)`：统一空状态

按钮、输入框、表格、抽屉等复杂控件样式位于 `web/assets/css/components.css`（响应式覆盖在 `responsive.css`，后续增强在 `ui-enhancements.css`），语义约定见第 4、6 节。

## 7. 视觉回归

仓库提供无额外依赖的 Chrome CDP 截图回归脚本：

```bash
node dev/ui-regression.mjs                        # 与本地 docs/ui-baseline 对比（基线不入库）
UPDATE_UI_BASELINE=1 node dev/ui-regression.mjs   # 有意的 UI 改动后更新基线
UI_BASE_URL=http://127.0.0.1:8080/ node dev/ui-regression.mjs
```

- 使用固定时间与 `dev/ui-fixture.js` 模拟数据，覆盖：
  - 桌面端 7 个页面 × 浅色 / 深色 / 纯黑（21 张）
  - 移动端 7 个页面浅色（7 张）
  - 用户详情抽屉、新建用户抽屉 × 三套主题（6 张）
  - 快捷搜索、确认、历史趋势、新建计费规则弹窗 × 三套主题（12 张）
  - 移动端抽屉（用户详情 / 新建用户）与快捷搜索、确认弹窗（4 张）
  - 用户详情计费 / 凭据标签 × 三套主题（6 张）、快捷搜索筛选结果 × 三套主题（3 张）
  - 合计 59 张基线
- 依赖：本机 `google-chrome`（或设置 `CHROME_BIN`）及正在运行的面板（默认 `http://127.0.0.1:8080/`）。
- 截图变化时输出到 `dev/ui-actual/` 并返回非零退出码；确认为有意改动后更新基线。
- 除截图对比外，发布前仍需人工抽查：移动端无横向溢出、三主题对比度、表单 label/aria、抽屉键盘操作。

### 7.1 真实后端 UI 冒烟

`dev/ui-live-smoke.mjs` 连接真实面板：通过 API 登录后，在桌面 1440px 与移动 390px 下逐页检查标题、关键元素、JS 错误和横向溢出；等待真实数据加载完成后，还会检查用户详情标签页、新建用户抽屉、快捷搜索、历史趋势弹窗、新建计费规则抽屉与确认弹窗的打开/关闭交互。

```bash
UI_BASE_URL=http://127.0.0.1:8080/ UI_ADMIN_USER=admin UI_ADMIN_PASSWORD=... node dev/ui-live-smoke.mjs
```

凭据仅从环境变量读取，不写入任何文件。

## 8. 当前限制

- 按钮、输入框、表格、抽屉等复杂控件样式已按 CSS 文件拆分维护，`components.js` 负责摘要条、筛选 chips、状态徽标与空状态等共享渲染函数。
- 视觉回归默认容忍每通道 ≤3 色阶、最多 0.1% 像素差异（可用 `UI_PIXEL_TOLERANCE` / `UI_MAX_DIFF_RATIO` 调整）；跨 Chrome 版本或字体环境仍建议重新生成基线。
