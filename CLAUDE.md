## Design Context

- **Tone**: Restrained, high-density coding tool inspired by Linear, Raycast and Synara's material (ADR 0025, 0026) — near-white primary light mode, first-class dark mode and Solarized Light+, hairline borders, subtle alpha surfaces, single blue state tint. Avoid decorative chrome, illustrations or spacious marketing layouts.
- **Principles**:
  1. **Density over whitespace**: maximize scannable context without clutter.
  2. **Quiet until needed**: secondary controls stay inline or recessed until hovered or invoked.
  3. **Instant & accessible**: 150–250ms functional motion (`ui.Animate` / `ui.AnimateTo` on MyGo 1.0, `react-native-reanimated` on mobile) honouring reduced-motion (`p.ReduceMotion()` / OS settings); explicit accessible role, state and label on every interactive control (`Role` / `Label` / `Expanded` / `Checked` in MyGo, `role` / `accessibilityLabel` / `aria-*` in React Native) with full keyboard support.

## Trackers & Domain

- **Issues & specs**: GitHub Issues on `kkkk2323/droi` via `gh` (`docs/agents/issue-tracker.md`); labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`.
- **Vocabulary, decisions & formal specs**: `CONTEXT.md`, `docs/adr/` and `docs/tla/`.
