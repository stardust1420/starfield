package grid

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stardust1420/starfield/internal/sessions"
	"github.com/stardust1420/starfield/internal/tmux"
)

// ExitHome is the grid client's exit code when it was left with the detach
// key, for the projects screen rather than where it was opened from.
const ExitHome = 10

// ErrNoSessions means there is nothing to show.
var ErrNoSessions = errors.New("no active sessions")

const (
	syncInterval = 2 * time.Second
	target       = "=grid:" // the grid session's window
	signal       = "sf-grid"
)

// Sessions is what the grid needs from the server the sessions run on.
// *tmux.Client satisfies it.
type Sessions interface {
	TileArgv(name string) []string
	SetStatusBar(name string, on bool) error
}

// Options configures a grid.
type Options struct {
	Bin, StateDir               string // the tmux binary; where the config goes
	GridKey, ZoomKey, DetachKey string // tmux syntax; grid and zoom may be ""
	Width, Height               int
	Select                      string // Key of the session to select, or ""
	Sessions                    Sessions
	Discover                    func() ([]sessions.Session, error)
}

// Grid is an open grid. After Open its refresh goroutine is the only one
// that touches its state, until Close has stopped it.
type Grid struct {
	o      Options
	run    func(args ...string) (string, error) // runs tmux on the grid's server
	client *tmux.Client

	board  Board
	slots  []string          // Key of the session each pane shows
	labels map[string]string // label last set, by pane id
	hidden map[string]bool   // sessions whose status bar is off
	socket string            // the server's socket file, which tmux leaves behind
	scroll int               // @sf_scroll when last read
	rows   int               // header rows last set

	done    chan struct{}
	wake    chan struct{}
	wg      sync.WaitGroup
	closing sync.Once
}

func newGrid(o Options) *Grid {
	return &Grid{o: o, labels: map[string]string{}, hidden: map[string]bool{},
		done: make(chan struct{}), wake: make(chan struct{}, 1)}
}

var opened atomic.Int64

// Open starts a grid server with a tile per active session and keeps it up
// to date until Close.
func Open(o Options) (*Grid, error) {
	g := newGrid(o)
	// Its own socket each time, so a second starfield, or a grid still
	// shutting down, is never in the way.
	id := fmt.Sprintf("%d-%d", os.Getpid(), opened.Add(1))
	g.client = &tmux.Client{Bin: o.Bin, Socket: "starfield-grid-" + id,
		ConfPath: filepath.Join(o.StateDir, "grid-"+id+".conf")}
	g.run = g.client.Run
	if err := os.WriteFile(g.client.ConfPath, []byte(RenderConf(o.GridKey, o.ZoomKey, o.DetachKey)), 0o644); err != nil {
		return nil, err
	}
	if err := g.start(); err != nil {
		g.Close()
		return nil, err
	}
	g.wg.Add(2)
	go g.listen()
	go g.refresh()
	return g, nil
}

// start finds the sessions and creates the server with its tiles.
func (g *Grid) start() error {
	found, err := g.o.Discover()
	active := Active(found)
	if len(active) == 0 {
		if err != nil {
			return err
		}
		return ErrNoSessions
	}
	g.board.Update(active)
	index := g.board.Reveal(g.o.Select)
	visible := g.board.Visible()

	first := visible[0]
	g.hideBar(first)
	args := []string{"new-session", "-d", "-s", "grid",
		"-x", strconv.Itoa(g.o.Width), "-y", strconv.Itoa(g.o.Height), "--"}
	if _, err := g.run(append(args, g.argv(first)...)...); err != nil {
		return err
	}
	g.slots = []string{Key(first)}
	g.socket, _ = g.run("display-message", "-p", "#{socket_path}")
	g.setRows(Header(g.o.Width, g.o.Height), false)
	panes, err := g.panes()
	if err != nil {
		return err
	}
	return g.show(panes, index, false)
}

// AttachCmd hands the terminal to the grid. The server goes away with its
// client, so a starfield that dies leaves nothing running.
func (g *Grid) AttachCmd() *exec.Cmd {
	cmd := exec.Command(g.client.Bin, "-L", g.client.Socket, "-f", g.client.ConfPath,
		"attach-session", "-t", "=grid", ";", "set-option", "-t", target, "destroy-unattached", "on")
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	return cmd
}

// Close ends the grid and gives the sessions their status bars back. The
// sessions themselves keep running.
func (g *Grid) Close() {
	g.closing.Do(func() {
		close(g.done)
		_, _ = g.run("kill-server") // also ends listen's wait-for
		g.wg.Wait()
		for name := range g.hidden {
			_ = g.o.Sessions.SetStatusBar(name, true)
		}
		if g.socket != "" {
			_ = os.Remove(g.socket)
		}
		if g.client != nil {
			_ = os.Remove(g.client.ConfPath)
		}
	})
}

// listen turns the server's signals (a scroll key, a tile that ended) into
// wake-ups. tmux keeps a signal sent while nobody waits, so none is lost.
func (g *Grid) listen() {
	defer g.wg.Done()
	for {
		if _, err := g.run("wait-for", signal); err != nil {
			return // the server is gone
		}
		select {
		case g.wake <- struct{}{}:
		default:
		}
	}
}

func (g *Grid) refresh() {
	defer g.wg.Done()
	tick := time.NewTicker(syncInterval)
	defer tick.Stop()
	for {
		select {
		case <-g.done:
			return
		case <-tick.C:
			g.sync(true)
		case <-g.wake:
			g.sync(false)
		}
	}
}

type pane struct {
	id           string
	width        int
	active, dead bool
}

// view is the server's state as tmux reports it.
type view struct {
	panes  []pane
	zoomed bool
	scroll int
}

func (v view) active() int {
	for i, p := range v.panes {
		if p.active {
			return i
		}
	}
	return 0
}

func (g *Grid) panes() (view, error) {
	out, err := g.run("list-panes", "-t", target, "-F",
		"#{pane_id} #{pane_active} #{pane_dead} #{window_zoomed_flag} #{@sf_scroll} #{pane_width}")
	if err != nil {
		return view{}, err
	}
	var v view
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		width, _ := strconv.Atoi(f[5])
		v.panes = append(v.panes, pane{id: f[0], width: width, active: f[1] == "1", dead: f[2] == "1"})
		v.zoomed = f[3] == "1"
		v.scroll, _ = strconv.Atoi(f[4])
	}
	if len(v.panes) == 0 {
		return v, errors.New("no panes")
	}
	return v, nil
}

// sync brings the tiles up to date: scrolling first, so it feels immediate,
// then whatever a discovery finds. tick is false for a wake-up. tmux errors
// are dropped; the next tick tries again.
func (g *Grid) sync(tick bool) {
	v, err := g.panes()
	if err != nil {
		return
	}
	g.resize(v.zoomed)

	if moved := v.scroll - g.scroll; moved != 0 {
		g.scroll = v.scroll
		if g.board.Scroll(moved) {
			_ = g.show(v, v.active(), false)
		}
		return
	}

	found, err := g.o.Discover()
	if err != nil {
		return // a partial answer could drop or mislabel live sessions
	}
	active := Active(found)
	if len(active) == 0 {
		_, _ = g.run("kill-server")
		return
	}
	// The user may have moved while the discovery ran.
	if v, err = g.panes(); err != nil {
		return
	}
	selected := v.active()
	key := ""
	if selected < len(g.slots) {
		key = g.slots[selected]
	}
	g.board.Update(active)
	if v.zoomed {
		if has(active, key) && !v.panes[selected].dead {
			g.setLabels(v)
			return // don't disturb a full-screen session
		}
		_, _ = g.run("resize-pane", "-Z", "-t", target)
		g.setRows(g.rows, false)
	}
	for i, s := range g.board.Visible() {
		if Key(s) == key {
			selected = i
		}
	}
	_ = g.show(v, selected, tick)
}

func has(ss []sessions.Session, key string) bool {
	for _, s := range ss {
		if Key(s) == key {
			return true
		}
	}
	return false
}

// show makes the panes match the board, changing only those that differ,
// and selects the tile at index (the last one if there are fewer). A tile
// whose client died is reconnected only when revive is set: on a tick, so
// one that keeps failing can't spin.
func (g *Grid) show(v view, index int, revive bool) error {
	visible := g.board.Visible()
	shown := map[string]bool{}
	for _, s := range visible {
		shown[Key(s)] = true
	}
	for name := range g.hidden {
		if !shown[name] {
			_ = g.o.Sessions.SetStatusBar(name, true)
			delete(g.hidden, name)
		}
	}

	changed := false
	for i, s := range visible {
		key := Key(s)
		if i < len(v.panes) {
			same := i < len(g.slots) && g.slots[i] == key
			if same && !(revive && v.panes[i].dead) {
				continue
			}
			g.hideBar(s)
			args := []string{"respawn-pane", "-k", "-t", v.panes[i].id, "--"}
			if _, err := g.run(append(args, g.argv(s)...)...); err != nil {
				return err
			}
			g.setSlot(i, key)
			continue
		}
		g.hideBar(s)
		args := []string{"split-window", "-d", "-t", v.panes[i-1].id, "--"}
		if _, err := g.run(append(args, g.argv(s)...)...); err != nil {
			return err
		}
		g.setSlot(i, key)
		// Even out now, or the next split may not fit.
		g.layout(i + 1)
		changed = true
		next, err := g.panes()
		if err != nil {
			return err
		}
		if len(next.panes) != i+1 {
			return errors.New("tile ended as it opened")
		}
		v.panes = next.panes
	}
	for len(v.panes) > len(visible) {
		last := len(v.panes) - 1
		if _, err := g.run("kill-pane", "-t", v.panes[last].id); err != nil {
			return err
		}
		v.panes = v.panes[:last]
		changed = true
	}
	if len(g.slots) > len(visible) {
		g.slots = g.slots[:len(visible)]
	}
	if changed {
		g.layout(len(visible))
		// The labels are cut to the new widths.
		if next, err := g.panes(); err == nil && len(next.panes) == len(visible) {
			v.panes = next.panes
		}
	}

	g.setLabels(v)
	_, _ = g.run("set-option", "-g", "@sf_pos", g.board.Position())
	if want := v.panes[min(index, len(visible)-1)]; !want.active {
		_, _ = g.run("select-pane", "-t", want.id)
	}
	return nil
}

// setLabels writes the labels that changed.
func (g *Grid) setLabels(v view) {
	for i, p := range v.panes {
		for _, s := range g.board.list {
			if i >= len(g.slots) || g.slots[i] != Key(s) {
				continue
			}
			if label := Label(s, p.width); g.labels[p.id] != label {
				if _, err := g.run("set-option", "-p", "-t", p.id, "@sf_label", label); err == nil {
					g.labels[p.id] = label
				}
			}
		}
	}
}

func (g *Grid) setSlot(i int, key string) {
	for len(g.slots) <= i {
		g.slots = append(g.slots, "")
	}
	g.slots[i] = key
}

// layout splits the window evenly. tiled puts three as two over one wide,
// but two one above the other, where side by side suits a terminal better.
func (g *Grid) layout(n int) {
	name := "tiled"
	if n == 2 {
		name = "even-horizontal"
	}
	_, _ = g.run("select-layout", "-t", target, name)
}

// hideBar turns off a managed session's own status bar, which would repeat
// the tile's label and advertise keys that act on the grid here.
func (g *Grid) hideBar(s sessions.Session) {
	if s.TmuxName == "" || g.hidden[s.TmuxName] {
		return
	}
	g.hidden[s.TmuxName] = true
	_ = g.o.Sessions.SetStatusBar(s.TmuxName, false)
}

// argv is what a session's tile runs. A session in another terminal gets a
// still page that ignores the keyboard.
func (g *Grid) argv(s sessions.Session) []string {
	if s.TmuxName != "" {
		return g.o.Sessions.TileArgv(s.TmuxName)
	}
	return []string{"sh", "-c", `printf '%s' "$1"; stty raw -echo; exec sleep 2147483647`, "sh", ExternalText(s)}
}

// resize shows or hides the header art to suit the terminal's size now.
func (g *Grid) resize(zoomed bool) {
	out, err := g.run("list-clients", "-t", "=grid", "-F", "#{client_width} #{client_height}")
	if err != nil {
		return
	}
	var w, h int
	if n, _ := fmt.Sscan(out, &w, &h); n != 2 {
		return // not attached yet
	}
	if rows := Header(w, h); rows != g.rows {
		g.setRows(rows, zoomed)
	}
}

// setRows sets the header's height. While zoomed only the info row shows;
// the zoom key puts the rest back.
func (g *Grid) setRows(rows int, zoomed bool) {
	g.rows = rows
	_, _ = g.run("set-option", "-g", "@sf_rows", strconv.Itoa(rows))
	status := "on"
	if rows > 1 && !zoomed {
		status = strconv.Itoa(rows)
	}
	_, _ = g.run("set-option", "-g", "status", status)
}
