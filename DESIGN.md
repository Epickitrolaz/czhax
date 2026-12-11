# CZHax Design Language

CZHax is a **small-screen field tool**: one hand, one axis at a time, high
contrast, no decoration that does not carry information. Every tab uses the same
tokens and the same navigation grammar so the user can move between radios,
network tools and files without relearning the interface.

Implementation primitives live in [`internal/ui/design.go`](internal/ui/design.go).
Use those helpers instead of constructing colours or header/selection styles
locally.

---

## 1. Canvas & density

- Target grid: **53×14**, **45×10**, **40×10** cells; the KMS terminal runs
  53×14 with 6×12 px cells (318×168 px).
- Every view must fit all three sizes with exact row counts (`len(lines) == h`)
  and no wrapping. Route every line through `SplitLinesPadded` / `FitLine`.
- **One primary fact per line.** Do not build tables with more than two columns
  on a 40-column pane.
- Do **not** duplicate key hints inside the pane bottom row; the shared footer bar
  renders `currentHints()` for the active focus and modal state.
- Prefer progress/peek rows over explanatory paragraphs.
- Keep `showDivider := h >= 12 && cfg.Border != config.BorderMinimal` so 10-row
  screens and `minimal` border mode preserve vertical content space.

## 2. Colour roles (the only palette a view may use)

| Role | Palette | Use |
| --- | --- | --- |
| Accent | `pal.Accent` | pane title, brand, active marker, cursor |
| Selection | `pal.SelectFg` on `pal.SelectBg` | the focused row, active tab, active sidebar item |
| Secondary | `pal.Secondary` | field labels, keycaps |
| Text | `pal.Text` | primary values and row text |
| Muted | `pal.Muted` | hints, units, passive metadata |
| Border | `pal.Border` | dividers and calm separators |
| Success | `pal.Success` | `RDY`, `ON`, UP, healthy |
| Warning | `pal.Warning` | `RUN`, caution, pending |
| Danger | `pal.Danger` | `ERR`, alert, destructive |

Use `styleAccent`, `styleSecondary`, `styleText`, `styleMuted`, `styleSelected`,
`styleSuccess(Bold)`, `styleWarning(Bold)`, `styleDanger(Bold)`, `styleBorder`
from `design.go`. Never hardcode ANSI colours. Never introduce a new hue.

**Never** use colour as the only signal: pair it with a word (`RDY`, `ERR`,
`UP`) or a shape (`▸`, `▲`, `[ON]`).

## 3. Shell

Every screen is composed of:

```
┌ sidebar ┬ top tabs + live status ─────────────┐
│ Status  │ [Active tab] Other tabs      Bat W  │
│ WiFi    ├─────────────────────────────────────┤
│ Local   │ pane header                  badge  │
│ ...     │ content rows                        │
│         │                                     │
├─────────┴─────────────────────────────────────┤
│ ↑↓:view ←→:tab Ent:enter r:ref ?:help q:quit     │
└───────────────────────────────────────────────┘
```

- Sidebar order is pinned by `TopViews`; labels are truncated to 6 cells
  (`Short3` when narrow).
- Top bar always shows the active view's horizontal tabs, with battery/network
  status right-aligned.
- Footer hints come from `currentHints()`; modal/confirm states replace them,
  and active confirm prompts stay visible even when `show_key_hints` is disabled.
- Runtime UI settings live in **System → Config** (`viewport`, `sidebar`,
  `borders`, `nav_mode`, `show_key_hints`, `refresh_seconds`, `confirm_quit`,
  `wifi_color`, `subghz_band`, `work_dir`, and confirmation-gated defaults reset)
  and persist immediately to `~/.config/czhax/config.json`.
  - `borders=minimal` hides the horizontal chrome divider; `borders=ascii`
    replaces Unicode glyphs (`▸`, `◂ `, `│`, `─`) with ASCII (`>`, `< `, `|`, `-`)
    across shell chrome, rows, and overlays.
  - `nav_mode=fn_soft` binds `Alt+F/X/Z/C` everywhere (and `f/x/z/c` inside
    `FocusTabs`) alongside arrow keys for keyboards without dedicated arrows.
  - `nav_mode=wasd` enables `W/S/A/D` everywhere alongside arrows (`W/S/A/D`
    also work in `FocusTabs` and `SubGHz Spec` under default settings).
- The **pane** owns its own header; do not repeat the view name in the header
  unless it adds context (`2.4G Full`, `Sub-GHz 433`).

## 4. Pane header

Canonical form:

```
<Title>                                <BADGE>
```

- Title: `PaneHeader(title, badge, w, pal)` or `PaneHeaderMarquee(title, badge, w, pal, mq)`
  — accent + bold, left. `PaneHeaderMarquee` always reserves space for the right
  badge before truncating/marqueeing the title so status badges never clip.
- Drill-down subviews prefix titles with `DrillTitle(title, ascii)` (`◂ Title`
  or `< Title`).
- Badge: `RenderBadge` (`RUN`, `RDY`, `ERR`, `IDLE`, `ON`, `OFF`) or
  `RenderInfoBadge` for concise muted metadata (`5/12`, `hw`, security mode).
- One header line, always full width. No second title row.
- Include the active preset/range in the title (`2.4G WiFi 2412-2484 MHz`,
  `Sub-GHz 433 cycle 2`) instead of adding another line.

## 5. Rows, menus, forms & modals

- Field rows: `PaneRow(label, value, labelW, w, pal)` or `PaneRowStyled` (`Secondary`
  label + `Text`/semantic value rhythm).
- Menu rows: `MenuRow(label, detail, selected, focused, ascii, detailStyle, w, pal)`
  for actionable command lists (`▸ Action           Detail`).
- Form rows: `FormRow(label, value, labelW, selected, focused, ascii, valStyle, w, pal)`
  for editable configuration and setup fields (`▸ Label    Value`).
- Text input & confirm modals: `RenderPrompt(PromptOpts, w, h, pal, mq)` +
  `RenderInputBox` for single-line text prompts, and `RenderConfirm(ConfirmOpts, w, h, pal, mq)`
  for destructive/transmit confirmations.
- Labels are short nouns (`Preset`, `Range`, `Mode`, `Power`, `Callsign`), not
  sentences.
- Values may include units (`2412 MHz`, `-18 dBm`, `2.4 s`).
- Empty/loading states are one muted sentence plus the next action:
  `Space: sweep full range`, `Waiting for HID frames...`.
- Errors are one danger line, never a stack trace. `Truncate` long errors.

## 6. Selection & focus

There is exactly **one** selection treatment:

| State | Treatment |
| --- | --- |
| Selected + `FocusContent` | inverse video (`styleSelected`) across the full row |
| Selected + `FocusTabs` | accent text (`styleAccent`), no inverse block |
| Not selected | text (`styleText`) |
| Disabled | muted text |

Use `SelectableRow(text, selected, focused, w, pal)` (or `MenuRow` / `FormRow`);
these helpers are the only places that should apply selection styling. Start
selectable text with `SelectionMarker(selected, ascii)` (`"▸ "` / `"> "`, `"  "`).

Focus rules:

- `FocusTabs` (default): `↑↓` views, `←→` tabs, `Enter` content.
- `FocusContent`: **all four arrows belong to the content**; `Esc` is the only
  way back to tabs. Never use `←` to leave content.
- `Esc` inside content closes the inner modal/editor/preview first, then leaves
  content.
- Active controls (run/stop, confirm) use inverse video plus a verb:
  `[Enter] Start`, `[y/Enter] Start`.

## 7. Navigation & key grammar

| Key | Meaning everywhere |
| --- | --- |
| `↑`/`↓` | move selection / scroll the focused list |
| `←`/`→` | change the focused value, cursor or preset |
| `Enter` | primary action (open/start/confirm) |
| `Esc` | back one level; stop an inner modal; return to tabs |
| `Space` | run/pause the current scanner or listener |
| `p` | cycle preset |
| `m` | cycle mode / view |
| `a` | toggle auto-repeat |
| `c` | cycle chart contrast (Off / Auto / High) |
| `r` | probe / refresh / rescan |
| `?` | help |
| `q` / `Ctrl+C` | quit; if a run is active, the first press stops it |

Use these letters consistently in new tabs and update `currentHints()` so the
footer and the on-screen hints agree. Never bind `FocusContent` action shortcuts
to **`w`/`a`/`s`/`d`** (`NavWASD`), **`h`/`j`/`k`/`l`** (`NavArrowsVim`), or
global **`q`/`r`/`?`**—always verify every shortcut against all `NavMode`s.

## 8. Presets

- Presets are named, human targets: `WiFi`, `BLE`, `Zigbee`, `HID`, `Full`,
  `433`, `868`.
- `p` cycles presets and the header title reflects the current one.
- Changing a preset clears stale scan results and restarts a running sweep.
- Show the range in human units (`2412-2484 MHz`) next to the name; do not make
  the user remember channel numbers.
- Transmit presets always state the safe power (`PA_MIN`, `-30 dBm`) in the
  confirm screen and in the idle pane.

## 9. Destructive & transmitting actions

- Transmit starts on the primary action (`Enter`/`Space`) without a second
  confirmation step. Show target/preset, range/channel and safe power on the
  form or running pane before and during transmission.
- Never auto-transmit on focus or navigation.
- Delete still requires the confirm rhythm; the footer switches to
  `[y] delete [n] cancel`.
- While a run is active, the header badge is `RUN` and the footer exposes the
  stop key.

## 10. Pixel / KMS layer (Sixel, waterfall, images)

- Pixel art is an **enhancement**, never the only way to read a value. Keep a
  cell-based fallback (half-block, shaded blocks, ASCII).
- Detect capabilities once via `TermCaps` (`Sixel`, `TrueColor`, `CellW`,
  `CellH`); respect `CZHAX_SIXEL=0`.
- A pixel canvas gets the pane's full pixel area. Fullscreen waterfall keeps one
  text header row and gives the rest to the canvas (`318×156` on 53×14).
- Emit one Sixel DCS per frame, positioned with `WrapSixelAt`; never paint over
  the sidebar or header.
- Whenever switching tabs/views away from Sixel, toggling fullscreen, or
  showing Help/OSD over Sixel, issue `tea.ClearScreen` so no stale Sixel pixels
  remain in the terminal framebuffer.
- The cursor is part of the image (crosshair); do not add a duplicate marker
  row.
- Suppress Sixel while an OSD/help overlay is visible.

## 11. Naming & copy

- View names: nouns (`Status`, `WiFi`, `SubGHz`, `2.4GHz`, `SDR`).
- Tabs: 3–6 characters (`Scan`, `Jam`, `Spec`, `Saved`, `Freq`).
- Actions: imperative verbs (`Start`, `Play`, `Stop`, `Save`, `Delete`).
- Units always present (`MHz`, `dBm`, `ms`, `pulses`, `frames`).
- No emoji in operational rows. Use ASCII/Unicode arrows and `▸`/`▲` markers.

## 12. Tab checklist

Before shipping a new view/tab:

- [ ] Header is a single `PaneHeader` / `PaneHeaderMarquee` with a semantic badge.
- [ ] Fits 53×14, 45×10 and 40×10 with exact row counts across `compact`/`minimal`/`ascii`.
- [ ] One fact per line; no duplicate bottom hint rows inside the content pane.
- [ ] Selected rows use `SelectableRow` / `MenuRow` / `FormRow` + `SelectionMarker`.
- [ ] Modals use `RenderPrompt` or `RenderConfirm` and pass `v.ASCII` cleanly.
- [ ] `Esc` returns to tabs; arrows stay in the content; `q` stops an active run first.
- [ ] No action shortcut conflicts with `w/a/s/d` (`NavWASD`), `h/j/k/l` (`NavArrowsVim`), or `q`/`r`/`?`, verified by tests in both `NavWASD` and `NavArrowsVim`.
- [ ] Footer hints come from `currentHints()` and match the keys.
- [ ] Presets use `p`, modes use `m`, auto uses `a`, run/pause uses `Space`.
- [ ] Transmit starts on `Enter`/`Space` and the safe power is visible.
- [ ] No new colours outside the palette roles.
- [ ] Tests cover bounds, navigation and the new message paths.
