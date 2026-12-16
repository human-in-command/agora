# Accessibility

Odea aims to be usable by everyone, whether you pilot agent fleets from a terminal, a desktop browser, or a mobile device.

## Our Commitments

### CLI & Host Connector (`odea`)
- **Screen-reader and script friendly**: Every `odea` CLI command produces clean plain-text output and supports structured `--json` output, avoiding cursor-trapping TUI layouts.
- **No color-only meaning**: Status indicators, warnings, and errors are always communicated with explicit text labels and exit codes rather than terminal color alone.

### Web UI & Public Showcase (`site/`)
- **Keyboard navigation**: Core workflows — including **For You** decision cards, threads, review decks, menus, and dialogs — are designed to be operated with a keyboard, with semantic HTML controls and ARIA attributes (`aria-label`, `aria-expanded`, `role="menu"`, etc.).
- **Reduced motion**: Both the Web UI and the `site/` showcase respect the `prefers-reduced-motion: reduce` media query to disable or tone down non-essential transitions and animations.
- **Color contrast & non-color cues**: Both light and dark themes are automatically tested against WCAG AA contrast ratios (`>= 4.5:1`) in `tests/front/theme.test.mjs`. Status badges, unread indicators, and action states pair color with text, icons, or structural cues.
- **Responsive layout**: The Web UI and PWA are designed for both desktop and mobile viewports, supporting browser zoom and system font scaling.

## Known Limitations

- **Optional 3D Network view**: The interactive 3D Network visualization renders on a WebGL canvas and is not directly navigable with a screen reader. It is strictly optional — every machine, session, quota, and thread represented in 3D is fully accessible in the standard 2D list views (**For You**, **Threads**, **Machines**, **Usage**) and through the `odea` CLI (`--json`).
- **User-uploaded attachments**: Inline viewers for PDFs, images, audio, and video depend on the accessibility of the underlying files (such as tagged PDFs, alt text, or captions).

## Reporting Accessibility Barriers

If you encounter an accessibility barrier in the Go server, `odea` CLI, Web UI, or `site/` showcase, please let us know:

1. Open an issue using the [Bug Report](https://github.com/human-in-command/odea/issues) template (or start a [Discussion](https://github.com/human-in-command/odea/discussions)).
2. Mention the affected view or CLI command, your operating system, browser or terminal, and any assistive technology you use (e.g., NVDA, VoiceOver, Orca, keyboard-only navigation).

Accessibility issues are treated as real bugs and prioritized accordingly.
