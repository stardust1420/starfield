# Session Grid (Mission Control) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `ctrl+a` shows every active Claude session as live, typeable tiles (4 at a time, scrolling), and `ctrl+a` again returns to where it was pressed.

**Architecture:** A new package `internal/grid` runs a second, short-lived tmux server whose panes each run `tmux attach` to a real session on the `starfield` server. The home screen opens it with `tea.ExecProcess`, as it does an attach; a goroutine keeps tiles and labels current meanwhile. The way out is told apart by the client's exit code.

**Tech Stack:** Go 1.24, Bubble Tea, Lip Gloss, tmux.

**Spec:** `docs/superpowers/specs/2026-12-25-session-grid-design.md`

## Global Constraints

- No new dependencies. darwin and linux.
- Never touch the user's default tmux server: every call uses `-L` and `-f`. Sessions stay on `-L starfield`; the grid uses `-L starfield-grid-<pid>`.
- Defaults: `STARFIELD_GRID_KEY` = `C-a`, `STARFIELD_ZOOM_KEY` = `C-Enter`.
- At most 4 tiles. Refresh every 2 s. Active = Running, Starting, External, across all projects.
- Glyphs are single-width. Titles, prompts and paths go through `sessions.Sanitize` before drawing.
- Anything that touches tmux or disk runs in a `tea.Cmd` or the grid goroutine, never in `Update` or `View`.
- Discovery is serialised by `discoverMu` (`src/home.go`).
- Commit messages end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`. Git writes and tmux tests need the sandbox disabled.

## Review Focus

1. A title or prompt containing `#[fg=red]`, `#(cmd)` or ending in `;`: shown literally, never styled, run or parsed as a tmux command. (Tasks 2, 3)
2. A session ending while tiled, including the selected or last one: its tile goes and the rest close up; after the last, the grid closes. (Tasks 2, 4)
3. The grid key set to something that breaks typing (`C-m` is Enter, `a` is a letter) or equal to the detach key: refused. (Task 1)
4. The session `ctrl+a` was pressed in ends before the grid closes: home screen, no error. (Task 5)
5. A failed discovery while the grid is open: tiles stay as they are. (Task 4)

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/config/config.go` | `GridKey`, `ZoomKey` and their checks |
| `internal/tmux/conf.go`, `tmux.go` | grid key in sessions, marker, status bar on/off, tile command |
| `internal/grid/board.go` | which sessions are tiled, order, scrolling (pure) |
| `internal/grid/conf.go` | the grid server's config, header art, label text (pure) |
| `internal/grid/grid.go` | the grid server: open, sync, close |
| `src/grid.go` | opening from a screen and returning to it |

---

### Task 1: Keys in the config

**Files:** Modify `internal/config/config.go`, `main.go` (usage text). Test `internal/config/config_test.go`.

**Interfaces:** Produces `Config.GridKey, Config.ZoomKey string` (tmux syntax; `""` means off).

- [ ] **Step 1: Write the failing test**

```go
func TestGridKeys(t *testing.T) {
	for _, tc := range []struct{ detach, grid, zoom, wantGrid, wantZoom string }{
		{"", "", "", "C-a", "C-Enter"},
		{"", "M-m", "F5", "M-m", "F5"},
		{"", "C-m", "C-i", "C-a", "C-Enter"},     // Enter and Tab
		{"", "C-[", "C-j", "C-a", "C-Enter"},     // Escape and newline
		{"", "a", "Enter", "C-a", "C-Enter"},     // would swallow typing
		{"", "S-a", "S-b", "C-a", "C-Enter"},     // still typing
		{"", "C-]", "C-]", "C-a", "C-Enter"},     // the detach key
		{"", "C-g", "C-g", "C-g", "C-Enter"},     // grid wins over zoom
		{"C-a", "", "", "", "C-Enter"},           // detach took the default
		{"", "C-Enter", "", "C-Enter", ""},       // grid took zoom's default
	} {
		c := Load(env(map[string]string{"STARFIELD_DETACH_KEY": tc.detach,
			"STARFIELD_GRID_KEY": tc.grid, "STARFIELD_ZOOM_KEY": tc.zoom}), "/home/u")
		if c.GridKey != tc.wantGrid || c.ZoomKey != tc.wantZoom {
			t.Errorf("%+v: got grid %q zoom %q", tc, c.GridKey, c.ZoomKey)
		}
	}
}
```

- [ ] **Step 2:** `go test ./internal/config/ -run TestGridKeys` fails to compile (`GridKey` undefined).
- [ ] **Step 3:** Add the fields and `func pickKey(v, def string, taken ...string) string`: `v` if it passes `validActionKey` and isn't taken, else `def` if not taken, else `""`. `validActionKey(k string) bool` is `validKey`, plus a `C-` or `M-` modifier or a bare `F1`-`F12`, minus `C-m C-i C-j C-[` (any letter case). Resolve detach, then grid, then zoom. Add both variables to `usage`.
- [ ] **Step 4:** `go test ./internal/config/` passes.
- [ ] **Step 5:** Commit `feat: grid and zoom keys in the config`.

### Task 2: Board and labels (pure)

**Files:** Create `internal/grid/board.go`, `internal/grid/conf.go`. Test `internal/grid/board_test.go`, `internal/grid/conf_test.go`.

**Interfaces:** Produces, in package `grid`:

```go
const MaxTiles = 4
func Active(ss []sessions.Session) []sessions.Session // drops Stopped, keeps order
func Key(s sessions.Session) string                   // TmuxName, or "ext:"+ID for External (/clear changes a managed ID)
type Board struct{ /* order, top row */ }
func (b *Board) Update(active []sessions.Session)     // known keys keep their place, new ones go last, missing ones drop; clamps the scroll
func (b *Board) Visible() []sessions.Session          // up to 4, from the top row
func (b *Board) Scroll(rows int) bool                 // clamped; reports whether it moved
func (b *Board) Reveal(key string) int                // scrolls the least needed; index in Visible, 0 if unknown
func (b *Board) Position() string
func Label(s sessions.Session) string                 // tmux format text
func ExternalText(s sessions.Session) string
func Header(w, h int) int                             // status rows: 4 with art, else 1
func RenderConf(gridKey, zoomKey, detachKey string) string
```

- [ ] **Step 1: Write the failing board tests** (`ids` maps Visible to IDs; sessions are Running with `TmuxName: "sf-"+id`)

```go
// TestBoardScrollsByRow: a..g (7 sessions)
Visible = a b c d;  Position "1–4 of 7 ↓"
Scroll(1) true  -> c d e f;  "3–6 of 7 ↑↓"
Scroll(1) true  -> e f g;    "5–7 of 7 ↑"
Scroll(1) false -> e f g
Scroll(-9) true -> a b c d
// TestBoardKeepsOrder: Update(a b c), Update(c a d) -> a c d
// TestBoardClampsWhenSessionsEnd: 7 sessions scrolled to e f g, Update(a b c) -> a b c, "1–3 of 3"
// TestBoardReveal: 7 sessions, Reveal("sf-f") == 3 with Visible c d e f; Reveal("nope") == 0
// TestActive: Running, Starting, External kept; Stopped dropped
// TestBoardSurvivesClear: same TmuxName with a new ID keeps its place
```

- [ ] **Step 2: Write the failing text tests**

```go
// TestLabel (styles removed with regexp `#\[[^]]*\]`)
Running busy,  Dir /x/api, Title "Fix sync" -> "● api · Fix sync · running"
Running idle   -> "○ api · Fix sync · idle"
Running "waiting" -> "● api · Fix sync · waiting"
Running ""     -> "○ api · Fix sync · idle"
Starting       -> "◔ api · Fix sync · starting"
External busy  -> "◌ api · Fix sync · external · running"
Dir ""         -> project is "(unknown directory)"
no Title       -> "● api · running"
// TestLabelEscapesFormats
Title "#[fg=red]x #(id)" -> Label contains "##[fg=red]x ##(id)"
Title of 200 runes       -> title part cut to 40 cells, ending "…"
// TestExternalText: contains project, "pid 42", "running in another terminal" and the prompt;
//   ends "\n", so a prompt ending ";" is never the end of a tmux argument; has no \x1b
// TestHeader: (120,40) 4; (73,40) 1; (120,35) 1; (74,36) 4
// TestArt: every row of artStarfield is 25 cells, of artMission 40
// TestRenderConf: contains each line in Step 4; with zoomKey "" there is no resize-pane binding
```

- [ ] **Step 3:** `go test ./internal/grid/` fails to compile.
- [ ] **Step 4: Implement.** Colours: running `#5fd787`, external `#7aa2f7`, starting and brand `#d97757`, idle and separators `#565f89`, text `#a9b1d6`. `RenderConf` starts from the same terminal lines as `tmux.RenderConf` (terminal, extended keys, mouse, clipboard, passthrough, focus events, no prefix), then these, all checked on tmux 3.8:

```tmux
set -g pane-border-status top
set -g pane-border-format " #{@sf_label} "
set -g pane-border-style "fg=#3b4261"
set -g pane-active-border-style "fg=#d97757"
set -g remain-on-exit on
set -g @sf_scroll 0
set -g status-position top
set -g status 1
set-hook -g pane-died "wait-for -S sf-grid"
bind -n GRIDKEY detach-client
bind -n DETACHKEY detach-client -E "exit 10"
bind -n ZOOMKEY { resize-pane -Z ; if -F "#{window_zoomed_flag}" { set -g status on } { set -gF status "#{@sf_rows}" } }
bind -n S-Down { if -F "#{window_zoomed_flag}" { send-keys S-Down } { if -F "#{pane_at_bottom}" { set -gF @sf_scroll "#{e|+:#{@sf_scroll},1}" ; wait-for -S sf-grid } { select-pane -D } } }
bind -n S-Up { if -F "#{window_zoomed_flag}" { send-keys S-Up } { if -F "#{pane_at_top}" { set -gF @sf_scroll "#{e|-:#{@sf_scroll},1}" ; wait-for -S sf-grid } { select-pane -U } } }
bind -n S-Left { if -F "#{window_zoomed_flag}" { send-keys S-Left } { if -F "#{pane_at_left}" { } { select-pane -L } } }
bind -n S-Right { if -F "#{window_zoomed_flag}" { send-keys S-Right } { if -F "#{pane_at_right}" { } { select-pane -R } } }
```

If tmux rejects an empty `{ }`, swap the condition with `#{?pane_at_left,0,1}`. `@sf_rows` is 1 or 4. The info row is `✦ mission control  #{@sf_pos}`, then right-aligned `shift+arrows move · C-Enter full screen · C-a back · C-] projects` with the configured keys. With `status` 4, `status-format[0..2]` are centred art rows (coral shades `#f0ab88`, `#d97757`, `#c4643f`) and `[3]` is the info row; `[0]` must show the info row when `status` is one row, so make it `#{?#{||:#{window_zoomed_flag},#{==:#{@sf_rows},1}},INFO,ART}` with commas inside styles written as separate `#[...]` blocks. The art, joined by three spaces:

```
╔═╗╔╦╗╔═╗╦═╗╔═╗╦╔═╗╦  ╔╦╗   ╔╦╗╦╔═╗╔═╗╦╔═╗╔╗╔  ╔═╗╔═╗╔╗╔╔╦╗╦═╗╔═╗╦  
╚═╗ ║ ╠═╣╠╦╝╠╣ ║║╣ ║   ║║   ║║║║╚═╗╚═╗║║ ║║║║  ║  ║ ║║║║ ║ ╠╦╝║ ║║  
╚═╝ ╩ ╩ ╩╩╚═╚  ╩╚═╝╩═╝═╩╝   ╩ ╩╩╚═╝╚═╝╩╚═╝╝╚╝  ╚═╝╚═╝╝╚╝ ╩ ╩╚═╚═╝╩═╝
```

- [ ] **Step 5:** `go test ./internal/grid/` passes.
- [ ] **Step 6:** Commit `feat: grid board, labels and config`.

### Task 3: Session server support

**Files:** Modify `internal/tmux/conf.go`, `internal/tmux/tmux.go`, `main.go`. Test `internal/tmux/tmux_test.go`, `integration_test.go`.

**Interfaces:** Changes `RenderConf(detachKey, gridKey string) string`. Produces on `*tmux.Client`:

```go
func (c *Client) Run(args ...string) (string, error) // trimmed output; error includes stderr
func (c *Client) ApplyKeys(detachKey, gridKey string) error // binds on a running server; nil if none runs or gridKey is ""
func (c *Client) TakeGrid(name string) bool          // reads and clears @sf_next on the session
func (c *Client) Alive(name string) bool             // has-session -t =name
func (c *Client) SetStatusBar(name string, on bool) error
func (c *Client) TileArgv(name string) []string      // env -u TMUX <bin> -L starfield -f <conf> attach-session -t =name
```

- [ ] **Step 1: Write the failing tests**

```go
// TestRenderConfBindsGridKey: RenderConf("C-]", "C-a") contains
//   `bind -n C-a set-option @sf_next grid \; detach-client` and "C-a grid";
//   RenderConf("C-]", "") contains no "@sf_next"
// TestApplyKeysNoServer: run returns "no server running" + error -> nil
// TestApplyKeysArgs: calls bind-key -n C-a ... and set-option -g status-right ...
// TestTakeGrid: show-options -qv -t =sf-1: @sf_next prints "grid" -> true, then set-option -u -t =sf-1: @sf_next;
//   prints "" -> false and no second call
// TestTileArgv: exact argv
// TestAttachCmdDropsTMUXEnv: args now end
//   "set-option", "-t", "=sf-1:", "status", "on", ";", "attach-session", "-t", "=sf-1"
```

- [ ] **Step 2:** `go test ./internal/tmux/` fails.
- [ ] **Step 3:** Implement. `set-option` without `-g` keeps the marker on the session it was pressed in. Turning `status` on in `AttachCmd` repairs a bar left hidden by a crash. Share the `status-right` string between `RenderConf` and `ApplyKeys`. `main.go` calls `ApplyKeys` after `tmux.New` and ignores its error: the key is a convenience, not a reason to refuse to start.
- [ ] **Step 4:** Extend `TestTmuxLifecycle`: `ApplyKeys` before any session is nil, and after one `list-keys -T root` contains `@sf_next`; `Alive` is true then false after `Kill`.
- [ ] **Step 5:** `go test ./internal/tmux/ -v -count=1` passes with the sandbox disabled; `TestTmuxLifecycle` says PASS, not SKIP.
- [ ] **Step 6:** Commit `feat: grid key inside sessions`.

### Task 4: The grid server

**Files:** Create `internal/grid/grid.go`. Test `internal/grid/grid_test.go`, `internal/grid/integration_test.go`.

**Interfaces:** Consumes Tasks 2 and 3. Produces:

```go
type Sessions interface { // *tmux.Client
	TileArgv(name string) []string
	SetStatusBar(name string, on bool) error
}
type Options struct {
	Bin, StateDir                string
	GridKey, ZoomKey, DetachKey  string
	Width, Height                int
	Select                       string // Key to select first, or ""
	Sessions                     Sessions
	Discover                     func() ([]sessions.Session, error)
}
var ErrNoSessions = errors.New("no active sessions")
const ExitHome = 10 // the client's exit code for the detach key
func Open(o Options) (*Grid, error)  // discovers, starts the server with its tiles, starts the refresh goroutines
func (g *Grid) AttachCmd() *exec.Cmd // no TMUX in env; attach-session -t =grid ; set-option destroy-unattached on
func (g *Grid) Close()               // stops the goroutines, kills the server, shows status bars, removes the conf; safe twice
```

- [ ] **Step 1: Write the failing unit tests.** `sync()` does one refresh; `Grid.run func(args ...string) (string, error)` is replaced by a recorder.

```go
// TestSyncOnlyRespawnsChangedTiles: same sessions twice -> second sync issues no respawn-pane, split-window or kill-pane
// TestSyncSessionEnds: a b c -> a c: slot 1 respawned with c, slot 2 killed, layout reapplied
// TestSyncRespawnsDeadTile: pane_dead=1 for a session still active -> respawned
// TestSyncAllEnd: discover returns none, nil -> kill-server
// TestSyncDiscoveryFails: discover returns none, err -> no kill-server, no tile changes
// TestSyncScroll: @sf_scroll goes 0 -> 1 -> tiles c d e f, selection stays in the same column
// TestLayout: 2 tiles -> even-horizontal; 1, 3, 4 -> tiled
// TestStatusBars: tiled sessions get SetStatusBar(false); scrolled off or closed ones get true
```

- [ ] **Step 2:** `go test ./internal/grid/` fails to compile.
- [ ] **Step 3: Implement.**
  - Socket `starfield-grid-<pid>`, conf `StateDir/grid-<pid>.conf`, session `grid`. Tiles are identified by `#{pane_id}` in `list-panes` order, and `g.slots []string` holds the Key each shows.
  - Reuse panes: `respawn-pane -k` a slot whose Key changed, `split-window` or `kill-pane` for the count, `select-layout` after every split so there is room for the next.
  - Managed tile: `Sessions.TileArgv`. External tile: `sh -c 'printf "%s" "$1"; stty raw -echo; exec sleep 2147483647' sh <ExternalText>`.
  - `sync` also sets each pane's `@sf_label`, `@sf_pos`, `@sf_rows` from `Header` of the client's size (skip `status` while zoomed). It compares `@sf_scroll` with the last value seen and never resets it, so quick presses aren't lost.
  - One goroutine syncs on a 2 s ticker or a signal; another loops on `wait-for sf-grid`, sends the signal, and ends when that command fails. Scrolling reuses the last sessions, without a new discovery, so it is immediate.
  - tmux errors in `sync` are dropped; the next tick retries.
- [ ] **Step 4: Write the integration test** `TestGridLifecycle`, set up like `TestTmuxLifecycle` (short `/tmp` dir, `TMUX_TMPDIR`, skip in the sandbox). Start 5 sessions running `cat`, and drive the grid's client from a third tmux server (`extended-keys always`), since there is no TTY:

```go
// 4 panes; typing "hello" reaches only the first session (Capture)
// S-Down twice -> labels show sessions 3, 4, 5
// C-Enter -> window_zoomed_flag 1; again -> 0
// kill a session -> its tile is gone within 3 s
// C-a -> client exits 0; reopened, C-] -> client exits 10
// after Close: grid server gone, conf file gone, `status` on for every session
```

- [ ] **Step 5:** `go test -race ./internal/grid/ -v -count=1` passes with the sandbox disabled, `TestGridLifecycle` PASS, not SKIP.
- [ ] **Step 6:** Commit `feat: grid tmux server`.

### Task 5: Open it and come back

**Files:** Create `src/grid.go`, `src/grid_test.go`. Modify `src/home.go`, `src/actions.go`, `src/help.go`, `src/actions_test.go` (fake).

**Interfaces:** Consumes `grid.Open`, `Grid`, `ErrNoSessions`, `ExitHome`. Adds `TakeGrid(name string) bool` and `Alive(name string) bool` to `sessionOps`, and `grid bool` to `attachDoneMsg`. Produces:

```go
func teaKey(k string) string // tmux to Bubble Tea: "C-a" "ctrl+a", "M-m" "alt+m", "F5" "f5"
type gridHandle interface{ AttachCmd() *exec.Cmd; Close() } // gridView is taken by cards.go
type gridReadyMsg struct{ g gridHandle; from string; err error }
type gridDoneMsg struct{ from string; home, alive bool; err error }
var openGrid func(d Deps, from string, w, h int) (gridHandle, error) // tests replace it
func (m homeModel) openGridFrom(from string) (homeModel, tea.Cmd)    // from "" is the current screen
```

- [ ] **Step 1: Write the failing tests**

```go
// TestTeaKey: the three above
// TestGridKeyOpensFromBothViews: ctrl+a on projects and in a project -> openGrid called with from ""
// TestGridKeyWhileFiltering: opens; the filter text is unchanged afterwards
// TestGridKeyIgnoredDuringConfirm
// TestGridKeyPressedTwiceOpensOnce: second press before gridReadyMsg does nothing
// TestGridNoSessions: ErrNoSessions -> status "no active sessions", same view
// TestAttachDoneWithMarkerOpensGrid: attachDoneMsg{name: "sf-1", grid: true} -> openGrid from "sf-1"
// TestGridDoneReturnsToScreen: {from: ""} in a project -> same project, cursor and filter; refresh started
// TestGridDoneReattaches: {from: "sf-1", alive: true} -> attach command for sf-1
// TestGridDoneSessionGone: {from: "sf-1", alive: false} -> home, no error status
// TestGridDoneHome: {home: true} from inside a project -> projects view
```

- [ ] **Step 2:** `go test ./src/ -run Grid` fails to compile.
- [ ] **Step 3:** Implement. The default `openGrid` calls `grid.Open` with a `Discover` that takes `discoverMu` around `d.Disc.DiscoverWithin(d.Cfg.HistoryDays)`. The `ExecProcess` callback calls `Close()`, then `Alive(from)`; exit code `ExitHome` sets `home`, any other `*exec.ExitError` is a normal close (the server ends when the last session does). `attachCmd`'s callback calls `TakeGrid`. Check the key in `handleKey` before the filter and after the `confirm` check. Add `Grid` to `homeKeyMap` with help `ctrl+a` / `grid`, in the short help of both views.
- [ ] **Step 4:** `go test ./...` passes inside and outside the sandbox; `go vet ./...` and `gofmt -l .` print nothing.
- [ ] **Step 5:** Commit `feat: ctrl+a opens the session grid`.

### Task 6: Docs and a real terminal

**Files:** Modify `README.md` (feature list, a "Grid" key table, "Inside a session", both variables), `CLAUDE.md` (architecture entry for `internal/grid` and `src/grid.go`; the `-L starfield` rule now also allows the grid's own socket).

- [ ] **Step 1:** Write both. The README says `C-a` no longer reaches Claude (`Home` does the same), `ctrl+enter` needs a terminal that reports it, and that a changed key applies to a running server only for the new binding; the old one stays until the server restarts.
- [ ] **Step 2:** `go build . && go vet ./... && go test ./...` passes.
- [ ] **Step 3:** The user runs `! go run .` and checks: `ctrl+a` from projects, a project and a session, and back to each; typing, paste and `shift+enter` in a tile; `ctrl+enter` in Rex; scrolling with 5 or more sessions; the header; `C-]` to projects.
- [ ] **Step 4:** Commit `docs: session grid`.
