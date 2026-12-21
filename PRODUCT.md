# Product

## Register

product

## Users

Self-hosted network administrators and small internet-cafe / venue operators. They manage a small number of routers (iKuai, RouterOS, generic WireGuard clients) and a handful to a few dozen VPN users. They open the panel from a desktop browser during setup or troubleshooting, often while a router or a customer is waiting.

## Product Purpose

RouterVPN is a single-server VPN control panel for routers. It exists to make three jobs reliable and quick:

1. See whether OpenVPN, L2TP/IPsec, and WireGuard are actually healthy.
2. Create or repair a user and hand out the right credentials/configuration.
3. Start, stop, or restart a protocol without remembering systemd and Linux config paths.

Success means the administrator does not need SSH or the companion documentation for routine work.

## Brand Personality

Calm, exact, operational. The interface should feel like a trustworthy infrastructure tool: quiet surfaces, clear status, no sales language, no decoration that competes with the current task.

## Anti-references

- Marketing landing pages, oversized hero metrics, gradient headline text
- Consumer VPN dashboards that emphasize subscriptions and theatrical visuals
- Dense legacy router WebFig clones full of unrelated navigation
- Nested cards, glassmorphism, oversized radii, or ornamental motion

## Design Principles

- **State before action.** Show whether the tunnel is alive before offering buttons that change it.
- **One screen, one job.** Overview answers “is it healthy?”, Users answers “who is connected/configurable?”, Services answers “which daemon needs attention?”.
- **Make failure specific.** An error must name the protocol, the operation, and what to check next.
- **Router reality over generic VPN assumptions.** Keep iKuai’s route/tls-crypt constraints and the WireGuard client limitation visible at the point of use.
- **Quiet repetition.** The same button, badge, table row, and drawer behavior everywhere; surprise is a bug.

## Accessibility & Inclusion

Target WCAG 2.2 AA. Keyboard reachable controls with visible focus, 44px minimum touch targets, adequate contrast for body and muted text, reduced-motion support, and responsive layouts that do not rely on hover.
