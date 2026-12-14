export const css: string = `:root {
  color-scheme: light dark; interpolate-size: allow-keywords;
  --frame-margin-x: clamp(20px, 16vw, 260px); --frame-margin-y: clamp(28px, 5svh, 64px); --section-gap: clamp(28px, 4svh, 44px);
  --paper: #fbfbfa; --canvas-bg: linear-gradient(180deg, #fbfbfa 0%, #fbfbfa 100%); --paper-card: #ffffff; --paper-card-subtle: #f4f4f1; --paper-card-secondary: #ecece7;
  --ink: #111315; --ink-muted: #525866; --ink-subtle: #596273;
  --navy: #111827; --navy-hover: #000000; --navy-soft: rgba(17, 24, 39, 0.06);
  --btn-primary-bg: var(--navy); --btn-primary-hover: var(--navy-hover); --accent-fg: #ffffff;
  --line: #e4e4df; --line-light: #ededeb; --line-input: #8b93a1;
  --green: #166534; --amber: #92400e; --red: #b91c1c; --ok: var(--green); --warn: var(--amber); --bad: var(--red);
  --shadow-popover: 0 8px 28px rgba(15, 23, 42, 0.12), 0 1px 3px rgba(15, 23, 42, 0.06);
  --font: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
  --mono: ui-monospace, SFMono-Regular, "SF Mono", Menlo, Monaco, Consolas, "Liberation Mono", monospace;
  --ease-standard: cubic-bezier(0.22, 1, 0.36, 1); --ease-swift: cubic-bezier(0.16, 1, 0.3, 1);
  --ease-spring: linear(0, .2459, .6526, .9468, 1.0764, 1.0915, 1.0585, 1.0219, .9993, .9914, .9921, .9957, .9988, 1.0004, 1);
  --dur-fast: 60ms; --dur-snap: 120ms; --dur-micro: 140ms; --dur-base: 200ms; --dur-panel: 220ms; --dur-slow: 450ms;
  --ring-hairline: 1px; --pct: 0; accent-color: var(--navy);
}
@media (prefers-color-scheme: dark) {
  :root {
    --paper: #0b0d10; --canvas-bg: linear-gradient(180deg, #0b0d10 0%, #0b0d10 100%); --paper-card: #12161d; --paper-card-subtle: #161b24; --paper-card-secondary: #1c2330;
    --ink: #f1f3f5; --ink-muted: #98a2b3; --ink-subtle: #8b9bb4;
    --navy: #60a5fa; --navy-hover: #84bbff; --navy-soft: rgba(96, 165, 250, 0.14);
    --btn-primary-bg: #2563eb; --btn-primary-hover: #1d4ed8;
    --line: #202734; --line-light: #181e28; --line-input: #4f627d;
    --green: #4ade80; --amber: #fbbf24; --red: #f87171;
    --shadow-popover: inset 0 0 0 1px rgba(255, 255, 255, 0.10), 0 12px 32px rgba(0, 0, 0, 0.58), 0 2px 8px rgba(0, 0, 0, 0.42);
  }
}
@media (min-resolution: 2dppx), (-webkit-min-device-pixel-ratio: 2) { :root { --ring-hairline: 0.5px; } }
@media (min-resolution: 3dppx), (-webkit-min-device-pixel-ratio: 3) { :root { --ring-hairline: calc(1px / 3); } }
@media (max-width: 640px) { :root { --frame-margin-x: 20px; --frame-margin-y: 20px; --section-gap: 24px; } }
@media (forced-colors: active) { :root { --shadow-popover: none; } body { background-image: none; } }
@media (prefers-reduced-motion: reduce) {
  :root { --dur-fast: 0ms; --dur-snap: 0ms; --dur-micro: 0ms; --dur-base: 0ms; --dur-panel: 0ms; --dur-slow: 0ms; --ease-spring: var(--ease-swift); }
  ::view-transition-group(root) { animation: none !important; }
  *, *::before, *::after { scroll-behavior: auto !important; }
}
@media (prefers-reduced-motion: no-preference) {
  ::view-transition-group(root), ::view-transition-old(root), ::view-transition-new(root) { animation-duration: var(--dur-panel); animation-timing-function: var(--ease-standard); }
  html:active-view-transition-type(forward)::view-transition-old(root) { animation-name: vt-slide-out-left; }
  html:active-view-transition-type(forward)::view-transition-new(root) { animation-name: vt-slide-in-right; }
  html:active-view-transition-type(backward)::view-transition-old(root) { animation-name: vt-slide-out-right; }
  html:active-view-transition-type(backward)::view-transition-new(root) { animation-name: vt-slide-in-left; }
}
@keyframes vt-slide-out-left { to { opacity: 0; transform: translateX(-12px); } }
@keyframes vt-slide-in-right { from { opacity: 0; transform: translateX(12px); } }
@keyframes vt-slide-out-right { to { opacity: 0; transform: translateX(12px); } }
@keyframes vt-slide-in-left { from { opacity: 0; transform: translateX(-12px); } }
* { box-sizing: border-box; }
[hidden] { display: none !important; }
html { background: var(--paper); color: var(--ink); font: 400 15.5px/1.6 var(--font); scrollbar-gutter: stable; -webkit-font-smoothing: antialiased; }
body { margin: 0; padding-block: var(--frame-margin-y); padding-inline: var(--frame-margin-x); background-color: var(--paper); background-image: var(--canvas-bg); background-repeat: no-repeat; background-size: 100% 720px; color: var(--ink); min-height: 100vh; min-block-size: 100svh; overflow-x: clip; }
`;
