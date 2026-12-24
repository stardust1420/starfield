# Session grid

Status: approved 2026-12-25

## Intent

One key shows every active Claude session side by side, live, so the user can
see each one's project and state and type into any of them without leaving and
re-entering sessions one by one.

## Behaviour (asked for)

- `ctrl+a` opens the grid from anywhere: projects, a project's sessions, or an
  attached session. `ctrl+a` again returns to exactly that place.
- At most 4 tiles, equal split; more sessions scroll.
- Every tile is labelled with its project and state.
- The selected tile takes the keyboard.
- `ctrl+enter` makes the selected tile full screen.
- A small "STARFIELD MISSION CONTROL" ASCII header, smaller than the home banner.

## Behaviour (our calls)

- Active = Running, Starting and External, across all projects, ignoring the
  home screen's filter and history window. With none, `ctrl+a` shows a status
  message and stays put.
- Layout: 1 tile fills the screen; 2 side by side; 3 is two above one
  full-width; 4 is 2x2. Scrolling moves one row (two sessions).
- Select with a click or `shift+arrows`; moving past the top or bottom row
  scrolls. The mouse wheel scrolls the session under it.
- Label: glyph, project, title, state. Registry status `busy` reads "running",
  `idle` reads "idle", Starting reads "starting", any other status is shown as
  reported. External adds "external".
- External sessions get an information tile (project, state, pid, last
  prompt); they can't be typed into.
- `ctrl+enter` again returns from full screen to the grid. `ctrl+a` leaves the
  grid from full screen too. `C-]` in the grid (full screen or not) always goes
  to the projects screen, wherever the grid was opened from. It only closes
  this terminal's view: sessions and other attached terminals are untouched.
- Opened from an attached session, that session is selected at first. If it
  has ended by the time the grid closes, the user lands on the home screen.
- Order is fixed while the grid is open: new sessions are added at the end,
  ended ones drop out and the rest close up. When the last ends, it closes.
- Header: three rows of art, then one row with the position ("1-4 of 7") and
  the keys. The home banner is six rows. Below 74 columns or 36 rows, and in
  full screen, only the one row shows, so tiles keep the space.
- `ctrl+a` does nothing special in the new-session picker, which is a text
  field, or while a confirmation is open.
- Keys are configurable: `STARFIELD_GRID_KEY` (`C-a`), `STARFIELD_ZOOM_KEY`
  (`C-Enter`), checked like the detach key.

- Tiles (2026-12-25, after first use): a solid header bar per tile with the
  project in bold, the title, and the state as a badge at the right; coral on
  the active tile, slate on the others, whose plain text is also faded. Text
  keeps a two-column gap from the divider on its left (tmux 3.6 or newer).

- Boxes (2026-12-25): on tmux 3.8 every tile is a closed box with a blank
  column between boxes, coral all round when active. Older versions keep
  shared dividers. In full screen the box goes and the top row shows the
  session's project, title and state.

## Non-goals

Grids of stopped sessions, custom layouts or tile sizes, starting or stopping
sessions from the grid, typing into several sessions at once.

## Approaches

1. **tmux draws the grid (picked).** A separate tmux server holds one window;
   each tile runs `tmux attach` to a real session. Real terminals, so keys,
   paste, colour and mouse are tmux's job. Costs: a short redraw on scroll,
   and styling limited to tmux borders.
2. **starfield draws it** from `capture-pane` and forwards keys. Free styling,
   but input lag, and paste, mouse and special keys rebuilt by hand.
3. Moving the real panes into one window: ruled out. A crash leaves sessions
   scrambled and it breaks one session per pane, which discovery relies on.

## How

- The grid server has its own socket (one per starfield process) and config,
  and is killed when the grid closes. It never touches the user's default
  server, and discovery, which lists `-L starfield`, never sees its panes.
- starfield runs it with `tea.ExecProcess`, as attach does. A goroutine
  refreshes sessions every 2 s through the existing serialised discovery and
  updates tiles and labels.
- In an attached session the key sets a marker on the server and detaches;
  starfield reads and clears the marker and opens the grid instead of home.
- The new binding is also applied to an already running starfield server at
  startup, so existing sessions needn't be restarted.
- Sessions' own status bars are hidden while tiled and restored on close and
  before every normal attach, so a crash can't leave one hidden.

Checked with throwaway prototypes on tmux 3.8: edge scrolling, the header,
exit codes that tell `ctrl+a` from `C-]`, typing into the selected tile,
labels, `ctrl+enter` in and out of full screen (the session resizes),
swapping a tile's session, and the marker on `ctrl+a`.

## Constraints and risks

- `ctrl+a` no longer reaches Claude (start of line); `Home` still does.
- `ctrl+enter` needs a terminal that reports it apart from `enter`, and that
  doesn't use it itself. Elsewhere, set `STARFIELD_ZOOM_KEY`. Not yet tried in
  the user's terminal.
- Claude reflows to tile size, and back when attached normally.

## Testing

Unit tests for layout, scrolling, ordering, labels and origin handling with a
fake; an integration test on real tmux for tiles, full screen and cleanup;
then a run by the user in a real terminal.
