# RouterVPN UI 审查记录（2026-12-23）

本目录保留 UI 评审时选出的对照截图；完整的逐页临时截图（63 张、约 15MB）保留在本地 `docs/ui-review-2026-12-23/`，不纳入 Git。

## 截图索引

- `before-contact-sheet.png`：评审前 9 个页面/抽屉总览
- `after-layout-fixes.png`：修复概览监控、服务表单、用户列表、设置网格、新建用户底部栏后的总览
- `after-billing-logs-detail.png`：计费页用户概览、日志概览条、用户详情在线会话
- `dark-theme-pages.png`：深色主题 7 个页面
- `ultra-theme-pages.png`：纯黑主题 7 个页面
- `dark-ultra-drawers-mobile.png`：深色/纯黑抽屉与移动端深色页面
- `mobile-add-user.png`：新建用户移动端吸底操作栏最终效果

## 已修复问题摘要

- 恢复概览页资源监控、实时监控、主机与面板、接口状态默认展示
- 服务页端口/随机/自启/LZO 布局统一，保存按钮改为吸底
- 新建用户抽屉底部操作栏吸底，L2TP PSK 默认遮罩
- 用户表行高压缩，行内按钮降噪；移动端用户/计费/规则表转卡片
- 设置页三列表单；计费页增加用户计费概览；日志页增加概览条与级别计数
- 用户详情增加状态摘要和当前在线会话，凭据重置增加确认弹窗
- 修复 `--card` / `--text` 未定义变量导致吸底栏透明的问题
- 浅色/深色/纯黑桌面与移动端对比度检查 0 违规，无横向溢出
- 自动化视觉回归脚本 `dev/ui-regression.mjs`，50 张基线见 `docs/ui-baseline/`
