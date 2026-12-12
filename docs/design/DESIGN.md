# Console design system

How the Console looks and moves. The layout, navigation and gestures are fixed by `docs/prototypes/phone-layout.md`; this file only governs look and feel. Evidence for the rules is in `docs/design/research-2026-12-07.md`. Terms follow `GLOSSARY.md`.

## Principles

1. **Colour means something, or it is not there.** The interface is neutral grey. Colour appears only for status (green, amber, red) and for what the owner can act on (one blue accent). If everything is coloured, a crashed Service does not stand out.
2. **Status never depends on colour.** Every status has its own shape and a word. A green-weak owner, a phone in sunlight or a greyscale screenshot all read the same.
3. **Calm instrument.** Generous spacing, plain sans-serif for people, monospace only for what the machine says: paths, ports, commands, logs, hashes.
4. **Motion only explains a change.** Nothing moves for decoration. When something moves, it is because the owner did something or the Host changed state.
5. **Thumb first.** The main action of a screen sits in the bottom bar; every target is at least 48px.

## Identity

- **Name:** Console. **Wordmark:** `console`, lowercase, IBM Plex Mono 600, preceded by the pilot light. Used in the Laptop sidebar header, the PWA name and the splash. Never in the Phone's app bars (they show the screen title).
- **Pilot light:** a small, steady green light that means *the Host is alive*. It is the app icon, the mark in the wordmark and the dot in Home's Host pill. It is a brand mark, not a status system: statuses use the shapes below.
- **Voice:** short, plain, specific. "backend-scheduler crashed 4 min ago" rather than "An error occurred".

## Colour

Dark is the default; light follows the phone's system setting (the owner can override). Values below are the tokens; the prototype's `index.html` is their reference implementation.

| Token | Dark | Light | Role |
|---|---|---|---|
| `--bg` | `#0e0f12` | `#f4f5f8` | page background (never pure black) |
| `--surface` | `#16181d` | `#ffffff` | cards, lists, tab bar, sheets |
| `--surface-2` | `#1f2229` | `#eceef2` | pressed rows, segmented control, secondary buttons |
| `--line` | `#2a2d35` | `#e1e4ea` | dividers only; never the only edge of a control |
| `--text` | `#eceef2` | `#14161a` | titles, body, **status words** |
| `--text-2` | `#aab0bc` | `#4c5361` | secondary text |
| `--text-3` | `#858c9b` | `#646b78` | meta, section headings, placeholder |
| `--ctl-off` | `#6b7280` | `#7d8492` | track of a switch that is off, borders of controls |
| `--accent` | `#7aa2ff` | `#2f5bea` | what you can act on: primary buttons, switches that are on, links, active tab, focus ring |
| `--accent-ink` | `#0b1430` | `#ffffff` | text on accent |
| `--ok` | `#4cc38a` | `#1a8a56` | running shape, pilot light |
| `--warn` | `#e8b14c` | `#a86b12` | needs-attention shape |
| `--bad` | `#f06a6a` | `#cf3b3b` | failed shape, destructive confirm buttons |
| `--*-soft` | 14 to 16% of the colour | 10 to 12% | tinted backgrounds for icons on Home cards and diff lines |

**Rules**

- **Green, amber and red are only for status.** A switch that is on is blue, not green: Pin on a stopped Project must not look healthy.
- **Status colours colour shapes, not words.** Status words and error messages are `--text`; only the shape or icon beside them is coloured. (Light-mode green and amber are below 4.5:1 on white, so they never carry text.)
- **Contrast floor (measured):** text 4.5:1 on every surface it sits on; status shapes, icons and control edges 3:1 against every adjacent colour, including the `*-soft` tints. All tokens above pass on `--bg`, `--surface` and `--surface-2`. `--line` is 1.3:1 and is therefore decorative only.
- Destructive actions use a red button only inside a confirmation sheet, never as the first tap.

## Status

Four statuses, each a shape, a colour and a word. Shapes are a small **custom SVG set** (not text glyphs, which would fall back to a different font on each device, and not Lucide, which is outline-only), drawn at 14px and never smaller than 12px.

| Status | Shape | Colour | Words used |
|---|---|---|---|
| Running | filled circle | `--ok` | Running, up 3 days, Host OK; Claude sessions: Working, Done |
| Needs attention | filled triangle | `--warn` | Unhealthy, Disk 91%, Signed out, Needs you |
| Failed | filled octagon with a cut-out × | `--bad` | Crashed, Exited (1), Unreachable, Failed |
| Stopped | hollow ring | `--text-3` | Stopped, Off, Ended |

- The word is always visible next to the shape in rows and headers. Only the tab-bar badge may be a bare count.
- Busy (an action in progress) is a spinner in the action's own button, not a status.
- **Icons follow the same shapes.** A failure (Home's crash card, an inline error) uses `octagon-x`; `triangle-alert` is only ever "needs attention". Other Home cards show their topic icon (disk, Quick command, Tailscale) tinted by status, and their title and body say the outcome in words ("41 passed, 1 failed").
- When a status changes while on screen, its shape **pulses once** (scale 1 → 1.6 → 1, 600ms) and holds steady.

## A row that asks

A Claude session waiting to run a command shows it under its row, in line with the row's text, on the board and on its Project's screen.

- "Asks to run in `<folder>`:" (the folder in monospace, as paths are), then the **whole command** in a monospace block on `--surface-2`: wrapped, never cut, and drawn strictly left to right so right-to-left letters cannot reorder it. Claude's description of it is not shown.
- **What is drawn is what runs.** Every space takes room, in the command and the folder, so a long run of spaces cannot push the rest out of sight as if it were another line. Each line of the command starts at the block's edge, with a small space above it; where a line is too long and wraps, it continues directly below, indented by two characters. It wraps as in a terminal, only when the line is full and in the middle of a word if need be, so a space shows even where the line breaks (`--message` and `-- message` never look alike). The space is what still tells the two apart when a line itself starts with spaces or a tab.
- **Deny** and **Allow**, right-aligned, both secondary buttons. Deny is one tap; Allow opens a sheet ("Allow this command?") that shows the folder and command again above one primary **Allow**.
- Both are disabled for half a second after they appear or may have moved (a running session came or went, the rows under Needs you changed, or the unreachable banner left), and while the Host is unreachable. The sheet's Allow waits the same half second when it opens. The tapped one shows a spinner.
- A refused answer says why under the row. A session that needs you but cannot be answered here (and has no Terminal screen) says "Answer in the terminal on the Host." A session the Console did not start that cannot open says the Host's reason instead while it runs, not once Ended (such as "Started outside tmux. Start it with the cc alias to open it here."). One that can open has a chevron where a Console session has End, and its Terminal screen has no Scrollback and no Attach a file. After `/clear` there, an open screen becomes the new session's, and the ended row offers no Resume while the new one runs.

## Type

IBM Plex Sans and IBM Plex Mono, bundled with the executable (Latin subset, woff2). Plex's digits are tabular by default, so ports, percentages and sizes line up in columns without any feature switch.

| Use | Family | Size / line | Weight |
|---|---|---|---|
| Page title (root screens) | Sans | 28 / 34 | 600 |
| Pushed screen title | Sans | 18 / 24 | 600 |
| Row title | Sans | 16 / 22 | 600 |
| Body, buttons | Sans | 15 / 22 | 400, buttons 600 |
| Meta, section headings | Sans | 13 / 18 | 400; headings 600 uppercase +0.06em |
| Tab labels | Sans | 12 / 16 | 600 |
| Paths, ports, commands, hashes | Mono | 13 / 20 | 400 |
| Logs | Mono | 12 / 19 | 400 |
| Wordmark | Mono | as needed | 600 |

Files shipped: Sans 400, Sans 600, Mono 400, Mono 600 (about 77 KB together). The system font stack is the fallback.

## Space, shape, elevation

- Spacing scale: 4, 8, 12, 16, 20, 24, 32. Screen gutters 16; list rows 64 high, 20 left padding.
- Radius: 12 (buttons, inputs, small cards), 16 (lists, cards), 22 (sheet top corners), 999 (pills, chips).
- Elevation is by surface colour, not shadow: `--bg` < `--surface` < `--surface-2`. Shadows only on things that float over content (FAB, toast, jump-to-latest).
- Tap targets: at least 48×48; switches are 52×32 visually with a 76×56 hit area.

## Icons

**Lucide** (ISC), 1.75 stroke, round caps and joins. 22px in the tab bar, app bars and the FAB; 18px in rows, chips and buttons. Outline only; the active tab shows its icon inside an accent-tinted pill rather than filling it. Canonical icons:

| Concept | Lucide |
|---|---|
| Home | `house` |
| Projects | `folder-git-2` |
| Services | `boxes` (a Compose group), `container` (one container) |
| Files | `folder`, `file-code` |
| Host health | `server`, `cpu`, `memory-stick`, `hard-drive` |
| Sessions tab / Claude session | `square-terminal` |
| Pin | `pin` / `pin-off` |
| Quick command | `zap` |
| Preview | `globe`, `external-link` |
| Logs | `scroll-text` |
| Restart | `rotate-cw` |
| git | `git-branch`, `git-commit-horizontal` |
| Trash / undo | `trash-2` / `undo-2` |
| Host unreachable / Tailscale | `wifi-off` / `network` |

## Motion

| Token | Value | Use |
|---|---|---|
| `--dur-press` | 150ms | button press, switch thumb, tab indicator |
| `--dur-move` | 220ms | sheet open/close, screen push/pop, toast |
| `--ease-enter` | `cubic-bezier(0.05, 0.7, 0.1, 1)` | anything arriving |
| `--ease-exit` | `cubic-bezier(0.3, 0, 0.8, 0.15)` | anything leaving |

- Gestures track the finger 1:1 (no easing while dragging); on release they settle with `--ease-enter` or leave with `--ease-exit`.
- Skeleton shimmer and spinners are the only looping motion.
- Under `prefers-reduced-motion: reduce`: no slides or scaling, no status pulse, no shimmer (skeletons are static); state changes are instant. Spinners stay, since they are the only sign that something is happening.

## App icon and install

- **Icon:** the pilot light: a green light with a faint halo inside a thin dark bezel, centred on `--bg` dark.
  - `icon-maskable.png` (512 and 192): full-bleed square background, all artwork inside the central circle of 80% diameter, `purpose: "maskable"`.
  - `icon-any.png` (512 and 192): the same art on a rounded square with transparent corners, `purpose: "any"`; used by older Android for the splash.
  - No `monochrome` icon: Android does not use it for themed home-screen icons today.
  - Check both in Chrome DevTools (Application → Manifest) and on maskable.app before shipping.
- **Manifest:** `name` "Console", `short_name` "Console", `display: standalone`, `background_color` `#0e0f12`, `theme_color` `#0e0f12`.
- **Address-bar colour per theme:** two `<meta name="theme-color">` tags with `media="(prefers-color-scheme: dark)"` (`#0e0f12`) and `media="(prefers-color-scheme: light)"` (`#f4f5f8`); the manifest holds only one value.

## Menu bar item (Host)

- **Icon:** the pilot light as a macOS **template image** (black on transparent; macOS tints it for light and dark menu bars). **On** = ring with a filled centre; **Off** = ring with a hollow centre, the same idea as the Stopped status shape. 18pt, with @2x. Sources and PNGs live in `docs/design/assets/` (`menubar-on`, `menubar-off`).
- **Menu, top to bottom:** a header "Console" with "On" or "Off" under it; one line of what it is using (memory, number of Claude sessions, dev servers, Previews); "Turn Console Off" or "Turn Console On"; "Open Console"; "Start at login" (checkmark); "Quit menu bar item" (leaves the Console as it is).
- **Turning off asks once** when something is running ("Ends 2 Claude sessions and stops 1 dev server"), because the Claude sessions the Console started end with it.
- Native macOS menu styling; no custom colours.

## For the build (spec notes)

- The SPA owns these tokens as CSS custom properties; components never use raw hex values.
- The executable must ship the OFL licences (IBM Plex, Noto Sans Symbols 2), the ISC licence (Lucide) and the MIT licence (xterm.js) with the bundled files.
- Verify on the Phone: on the **Services tab** (the first screen shows all four statuses), the owner names the status of five Services in under 5 seconds, in dark, in light and with Android's "Simulate colour space: Deuteranomaly" on (see the research doc).
