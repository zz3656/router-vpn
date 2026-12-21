# Design System

## Direction

Light operations console. The physical scene: a network administrator at a desk in daylight, switching between a router tab and this panel, with a task to finish. The panel is a work surface, not an immersive product.

Color strategy: restrained. Neutral surfaces, one blue action/selection accent, and semantic status colors only where state exists.

## Color

- App background: `#f4f6f9`
- Surface: `#ffffff`
- Secondary surface: `#f8fafc`
- Ink: `#1d2939`
- Muted text: `#586174`
- Border: `#e4e7ec`
- Accent: `#2563eb` (hover `#1d4ed8`)
- Success: `#15803d`
- Warning: `#b45309`
- Danger: `#b42318`

Status is never conveyed by color alone; every state carries a text label or icon.

## Typography

One system sans stack for interface and prose. Monospace (`ui-monospace`) for IPs, keys, PSKs, paths, ports, and bytes. Fixed rem scale; compact hierarchy: page title 22px, section title 16px, body 14px, labels/badges 12px. Body line length stays below 75ch.

## Layout

- Desktop ≥ 901px: 220–236px left sidebar, rest is content; max content width 1180px.
- Mobile ≤ 900px: sidebar becomes a bottom navigation bar, content gets a single column, tables scroll inside their own wrapper.
- Sidebar is navigation only; page-local filters and actions belong in the page header.
- Use tables and lists rather than grids of rounded cards. Cards only for self-contained service status rows if needed.
- Spacing scale: 4, 8, 12, 16, 24, 32px. Avoid nested panels.

## Components

- Buttons: 44px minimum height, 8px radius, one solid primary action per view; destructive actions use red text or a red-tinted surface.
- Inputs/selects: 44px height, persistent label, inline validation.
- Status badge: dot + text; states `运行中`, `已停止`, `异常`, `在线`, `离线`, `已停用`.
- Tables: sticky header not required; row hover; compact line height; actions aligned right.
- Drawer: right-side sheet for user detail/edit; native `<dialog>` only for confirmation and the small password dialog.
- Toasts: bottom-right, auto-dismiss after 4s, errors stay until dismissed.
- Skeletons for initial loading; empty states teach the next action.

## Motion

150–200ms ease-out for drawer/dialog/toast and hover transitions only. No page-load choreography. Respect `prefers-reduced-motion: reduce`.

## Accessibility

WCAG AA, visible `:focus-visible`, 44px targets, semantic table headers, labels linked to inputs, ESC closes drawers/dialogs, and aria-live regions for toast/error feedback.
