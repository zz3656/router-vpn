# Design System

## Direction

**Signal Desk / 信号台** — 高对比、扁平线条式的浅色运维控制台。物理场景：网络管理员在白天办公桌前，屏幕旁开着路由器管理页或客户在等，需要快速判断协议健康并完成一个操作。面板是工作台面，不是沉浸式产品。

Color strategy: Restrained，高对比。冷白画布、白色 surface、墨黑文字；主操作是墨黑实心按钮，蓝色只用于链接、选中和焦点。状态色只在存在状态时出现，并且状态永远有文字标签。

## Color

Light (default)

- App background: `#f2f4f5`
- Surface: `#ffffff`
- Secondary surface: `#f7f8fa`
- Ink: `#10161c`
- Muted text: `#58636f`
- Border: `#dce2e7` (strong: `#b9c2cb`)
- Accent (links/selection/focus): `#1d4ed8` (hover `#1a44bf`)
- Primary action: `#111820` surface with `#ffffff` text (hover `#080d12`)
- Success: `#15803d`
- Warning: `#b45309`
- Danger: `#b42318`

Dark and Ultra mirror the same token names: dark uses `#0d1218` canvas, `#131a22` surface, `#e9eef3` ink, and a light `#eef3f7` primary button; Ultra uses pure black `#000000` canvas and a white primary button. Every shadow/overlay uses theme tokens (no hard-coded rgba).

## Typography

One system sans stack (`-apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif`) + monospace for IPs, keys, PSKs, paths, ports, and numeric data. Fixed scale: page title 24px, section/verdict 20px, panel heading 15–16px, body 14px, labels/body-small 12.5px, minimum readable metadata 12px. `tabular-nums` on numbers; numeric table columns right-aligned. Avoid 10–11px interactive text.

## Layout

- Desktop ≥ 901px: 232px left sidebar with grouped navigation — 「运行」概览 / 在线会话 / 日志, 「管理」用户 / 计费 / 服务; 「设置」lives in the sidebar footer along with management address and version. Max content width 1180px.
- Mobile ≤ 900px: bottom navigation 4 items (概览 / 用户 / 服务 / 更多); 更多 opens a dialog listing 计费 / 在线会话 / 日志 / 设置. Single column content; tables collapse into labelled cards; tables scroll in their wrapper.
- Topbar 72px desktop, 64px mobile: page title + one-line subtitle; global search (Ctrl/⌘+K), theme button showing current value (主题：浅色), refresh, account menu.
- No decorative shadows: sections use hairline rules, flat metric bands, and typographic hierarchy instead of card grids. Cards only where an enclosure is functional (tables, panels, drawers). Radius scale: 4 / 6 / 8 / 10px.
- Overview has one health rail (verdict + 3 protocol pills + host/user/session meta) followed by a flat resource band, real-time monitor, online sessions, a collapsed 主机与接口 fold, and recent events. No duplicate summary strip.
- Spacing scale: 4, 8, 12, 16, 24, 32px.

## Components

- Buttons/inputs: 44px minimum height, 6px radius, one primary action per view (ink-filled); destructive actions use danger text + confirm dialog; stop/restart services require confirmation.
- Inputs/selects: 44px height, persistent label, inline validation.
- Status: dot + text (`运行中`, `已停止`, `异常`, `在线`, `离线`, `已停用`, `配额耗尽`).
- Tables: compact rows, row hover, numeric columns right-aligned/tabular, actions right (row action buttons ≥40px on desktop, ≥44px on mobile).
- Drawer: right-side sheet, sticky tabs (状态 / 接入 / 计费 / 凭据), sticky save bar with safe bottom padding.
- Dialogs: native `<dialog>` for confirm, password, command palette, history, mobile more sheet.
- Toasts: bottom-right, auto-dismiss 4s; errors stay 7s; aria-live.
- Empty/loading/error states: skeletons; empty states teach next action; errors name protocol + operation + check point.
- Info/help text longer than two lines lives in `<details class="section-fold">` instead of cluttering the main view.

## Motion

150–180ms ease-out for drawer/dialog/toast and hover transitions only. No page-load choreography. Respect `prefers-reduced-motion: reduce`.

## Accessibility

WCAG AA: contrast tested (light muted 5.74–6.22, dark 7.66–8.33, placeholder 4.59–4.97), visible `:focus-visible`, 44px touch targets, semantic table headers, labels linked to inputs, ESC closes drawers/dialogs, aria-live regions for toast/error feedback, charts never rely on color alone for critical meaning (labels + values present).
