package grid

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stardust1420/starfield/internal/sessions"
)

// fakeServer answers the grid's tmux commands from a model of its panes, and
// records the ones that change something.
type fakeServer struct {
	panes  []*fakePane
	active int
	zoomed bool
	scroll int
	next   int
	killed bool
	calls  []string
	boxes  bool // floating panes can be moved (tmux 3.8)
	w, h   int  // window size
}

type fakePane struct {
	id, shows, label string
	dead, base       bool // base is the backdrop behind the boxes
	x, y, w, h       int  // a box, borders included
	next             map[string]string
}

func (f *fakeServer) find(args []string) (int, *fakePane) {
	id := args[slices.Index(args, "-t")+1]
	for i, p := range f.panes {
		if p.id == id {
			return i, p
		}
	}
	return -1, &fakePane{}
}

func (f *fakeServer) add(argv string) {
	f.panes = append(f.panes, &fakePane{id: fmt.Sprintf("%%%d", f.next), shows: argv, next: map[string]string{}})
	f.next++
}

func (f *fakeServer) run(args ...string) (string, error) {
	last := args[len(args)-1]
	switch args[0] {
	case "list-commands":
		if f.boxes {
			return "move-pane (movep) [-bdfhMv] [-X x-position] [-Y y-position]", nil
		}
		return "move-pane (movep) [-bdfhv]", nil
	case "list-panes":
		var out []string
		for i, p := range f.panes {
			b := map[bool]int{true: 1}
			out = append(out, fmt.Sprintf("%s %d %d %d %d %d %d %d", p.id, b[i == f.active], b[p.dead], b[f.zoomed], f.scroll,
				120/min(len(f.panes), 2), f.w, f.h))
		}
		return strings.Join(out, "\n"), nil
	case "display-message":
		return f.panes[0].id, nil
	case "list-clients":
		return "120 40", nil
	case "new-session":
		f.add(last)
		f.panes[0].base = f.boxes
	case "split-window":
		f.add(last)
	case "new-pane":
		f.add(last)
		f.box(f.panes[len(f.panes)-1], args)
	case "resize-pane":
		if args[1] == "-Z" {
			f.zoomed = !f.zoomed
			break
		}
		_, p := f.find(args)
		f.box(p, args)
	case "move-pane":
		_, p := f.find(args)
		f.box(p, args)
	case "respawn-pane":
		_, p := f.find(args)
		p.shows, p.dead = last, false
	case "kill-pane":
		i, _ := f.find(args)
		f.panes = slices.Delete(f.panes, i, i+1)
	case "select-pane":
		f.active, _ = f.find(args)
	case "kill-server":
		f.killed = true
	case "set-option":
		switch opt := args[len(args)-2]; opt {
		case "@sf_label":
			_, p := f.find(args)
			p.label = last
		case "@sf_left", "@sf_right", "@sf_up", "@sf_down":
			_, p := f.find(args)
			p.next[opt] = last
		}
		return "", nil // not a tile change
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	return "", nil
}

// box applies a command's -x -y -X -Y to a pane.
func (f *fakeServer) box(p *fakePane, args []string) {
	for flag, v := range map[string]*int{"-x": &p.w, "-y": &p.h, "-X": &p.x, "-Y": &p.y} {
		if i := slices.Index(args, flag); i >= 0 {
			*v, _ = strconv.Atoi(args[i+1])
		}
	}
}

// boxesAt is the boxes as "x,y wxh".
func (f *fakeServer) boxesAt() []string {
	var out []string
	for _, p := range f.panes {
		if !p.base {
			out = append(out, fmt.Sprintf("%d,%d %dx%d", p.x, p.y, p.w, p.h))
		}
	}
	return out
}

// shows is the session letters on screen, in pane order.
func (f *fakeServer) shows() string {
	var out string
	for _, p := range f.panes {
		if p.base {
			continue
		}
		out += strings.TrimPrefix(p.shows, "attach sf-")
	}
	return out
}

func (f *fakeServer) called(cmd string) bool {
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, cmd) })
}

type fakeSessions struct{ bar map[string]bool }

func (f *fakeSessions) TileArgv(name string) []string { return []string{"attach " + name} }
func (f *fakeSessions) SetStatusBar(name string, on bool) error {
	f.bar[name] = on
	return nil
}

type world struct {
	*Grid
	srv *fakeServer
	ses *fakeSessions
	// what the next discovery returns
	found []sessions.Session
	err   error
}

func start(t *testing.T, letters, sel string) *world {
	t.Helper()
	return startOn(t, &fakeServer{w: 120, h: 36}, letters, sel)
}

// startBoxes is start on a tmux that can draw boxes. The backdrop is pane 0,
// so the first tile is pane 1.
func startBoxes(t *testing.T, letters, sel string) *world {
	t.Helper()
	return startOn(t, &fakeServer{w: 121, h: 36, boxes: true}, letters, sel)
}

func startOn(t *testing.T, srv *fakeServer, letters, sel string) *world {
	t.Helper()
	w := &world{srv: srv, ses: &fakeSessions{bar: map[string]bool{}}, found: running(letters)}
	w.Grid = newGrid(Options{Width: 120, Height: 40, Select: sel, Sessions: w.ses,
		Discover: func() ([]sessions.Session, error) { return w.found, w.err }})
	w.Grid.run = w.srv.run
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) check(t *testing.T, shows string, active int) {
	t.Helper()
	if got := w.srv.shows(); got != shows || w.srv.active != active {
		t.Errorf("tiles = %q, active %d; want %q, active %d", got, w.srv.active, shows, active)
	}
}

func TestStartShowsFourWithSelection(t *testing.T) {
	start(t, "abcdefg", "").check(t, "abcd", 0)
	start(t, "abcdefg", "sf-f").check(t, "cdef", 3)
}

func TestStartWithNothingActive(t *testing.T) {
	g := newGrid(Options{Discover: func() ([]sessions.Session, error) { return nil, nil }})
	if err := g.start(); !errors.Is(err, ErrNoSessions) {
		t.Errorf("err = %v; want ErrNoSessions", err)
	}
}

func TestLayout(t *testing.T) {
	for letters, want := range map[string]string{"ab": "even-horizontal", "abc": "tiled", "abcd": "tiled"} {
		w := start(t, letters, "")
		var last string
		for _, c := range w.srv.calls {
			if strings.HasPrefix(c, "select-layout") {
				last = c
			}
		}
		if !strings.HasSuffix(last, " "+want) {
			t.Errorf("%s: last layout %q; want %s", letters, last, want)
		}
	}
}

func TestSyncOnlyRespawnsChangedTiles(t *testing.T) {
	w := start(t, "abc", "")
	w.srv.calls = nil
	w.sync(true)
	if len(w.srv.calls) != 0 {
		t.Errorf("unchanged sessions caused %q", w.srv.calls)
	}
}

func TestSyncUpdatesLabels(t *testing.T) {
	w := start(t, "ab", "")
	w.found = running("ab")
	w.found[1].Status = "busy"
	w.sync(true)
	if got := w.srv.panes[1].label; !strings.Contains(got, "RUNNING") {
		t.Errorf("label = %q", got)
	}
}

func TestSyncSessionEnds(t *testing.T) {
	w := start(t, "abc", "sf-c")
	w.srv.calls = nil
	w.found = running("ac")
	w.sync(false)
	w.check(t, "ac", 1) // c stays selected in its new place
	if !w.srv.called("select-layout") {
		t.Error("layout not reapplied")
	}
}

func TestSyncRefitsLabelsToNewLayout(t *testing.T) {
	w := start(t, "ab", "")
	w.found = running("a")
	w.found[0].Title = strings.Repeat("t", 200)
	w.sync(false)
	if got, want := w.srv.panes[0].label, Label(w.found[0], 120); got != want {
		t.Errorf("label = %q; want it cut for the full width", got)
	}
}

func TestSyncSelectedSessionEnds(t *testing.T) {
	w := start(t, "abc", "sf-c")
	w.found = running("ab")
	w.sync(false)
	w.check(t, "ab", 1)
}

func TestSyncRespawnsDeadTileOnTickOnly(t *testing.T) {
	w := start(t, "ab", "")
	w.srv.panes[1].dead = true
	// pane-died signals a sync: respawning there would spin if the attach
	// keeps failing.
	w.sync(false)
	if !w.srv.panes[1].dead {
		t.Error("respawned on a signal")
	}
	w.sync(true)
	if w.srv.panes[1].dead {
		t.Error("not respawned on a tick")
	}
}

func TestSyncAllEnd(t *testing.T) {
	w := start(t, "ab", "")
	w.found = nil
	w.sync(true)
	if !w.srv.killed {
		t.Error("grid still open with no sessions")
	}
}

func TestSyncDiscoveryFails(t *testing.T) {
	w := start(t, "abc", "")
	w.srv.calls = nil
	for _, found := range [][]sessions.Session{nil, running("a")} {
		w.found, w.err = found, errors.New("ps failed")
		w.sync(true)
		if len(w.srv.calls) != 0 {
			t.Errorf("found %d: a failed discovery caused %q", len(found), w.srv.calls)
		}
	}
}

func TestSyncScroll(t *testing.T) {
	w := start(t, "abcdefg", "sf-d")
	w.srv.scroll = 1
	w.sync(false)
	w.check(t, "cdef", 3) // same column, on the row that came in
	w.srv.scroll = 2
	w.sync(false)
	w.check(t, "efg", 2)
	w.srv.scroll = 1 // counts are compared, not absolute
	w.sync(false)
	w.check(t, "cdef", 2)
}

func TestSyncLeavesFullScreenAlone(t *testing.T) {
	w := start(t, "abc", "sf-a")
	w.srv.zoomed = true
	w.found = running("ab")
	w.srv.calls = nil
	w.sync(true)
	if len(w.srv.calls) != 0 || !w.srv.zoomed {
		t.Errorf("another session ending disturbed full screen: %q", w.srv.calls)
	}
	w.found = running("b") // the full-screen one ends
	w.sync(true)
	w.check(t, "b", 0)
	if w.srv.zoomed {
		t.Error("still zoomed on an ended session")
	}
}

func TestSyncUpdatesLabelInFullScreen(t *testing.T) {
	w := start(t, "ab", "sf-a")
	w.srv.zoomed = true
	w.found = running("ab")
	w.found[0].Status = "busy"
	w.sync(true)
	if got := w.srv.panes[0].label; !strings.Contains(got, "RUNNING") {
		t.Errorf("label = %q", got)
	}
}

func TestStatusBars(t *testing.T) {
	w := start(t, "abcdef", "")
	w.srv.scroll = 1
	w.sync(false)
	want := map[string]bool{"sf-a": true, "sf-b": true, "sf-c": false, "sf-d": false, "sf-e": false, "sf-f": false}
	if !reflect.DeepEqual(w.ses.bar, want) {
		t.Errorf("after scrolling: %v", w.ses.bar)
	}
	w.Close()
	w.Close() // safe twice
	for name, on := range w.ses.bar {
		if !on {
			t.Errorf("%s left without its status bar", name)
		}
	}
}

func TestExternalTileIsNotAttached(t *testing.T) {
	w := &world{srv: &fakeServer{w: 120, h: 36}, ses: &fakeSessions{bar: map[string]bool{}}}
	w.Grid = newGrid(Options{Width: 120, Height: 40, Sessions: w.ses, Discover: func() ([]sessions.Session, error) {
		return []sessions.Session{{ID: "x", PID: 42, State: sessions.External}}, nil
	}})
	w.Grid.run = w.srv.run
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	if got := w.srv.panes[0].shows; !strings.Contains(got, "pid 42") || len(w.ses.bar) != 0 {
		t.Errorf("tile = %q, bars %v", got, w.ses.bar)
	}
}

func TestBoxes(t *testing.T) {
	for letters, want := range map[string][]string{
		"a":    {"0,0 121x36"},
		"ab":   {"0,0 60x36", "61,0 60x36"},
		"abc":  {"0,0 60x18", "61,0 60x18", "0,18 121x18"},
		"abcd": {"0,0 60x18", "61,0 60x18", "0,18 60x18", "61,18 60x18"},
	} {
		w := startBoxes(t, letters, "")
		w.check(t, letters, 1)
		if got := w.srv.boxesAt(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: boxes %q; want %q", letters, got, want)
		}
	}
}

func TestBoxesFollowTheWindow(t *testing.T) {
	w := startBoxes(t, "abcd", "")
	w.srv.w, w.srv.h = 80, 23
	w.sync(false)
	want := []string{"0,0 39x11", "40,0 40x11", "0,11 39x12", "40,11 40x12"}
	if got := w.srv.boxesAt(); !reflect.DeepEqual(got, want) {
		t.Errorf("boxes %q; want %q", got, want)
	}
	w.srv.calls = nil
	w.sync(true)
	if len(w.srv.calls) != 0 {
		t.Errorf("nothing changed, but %q", w.srv.calls)
	}
}

func TestBoxesScrollAndClose(t *testing.T) {
	w := startBoxes(t, "abcde", "sf-d")
	w.srv.scroll = 1
	w.sync(false)
	w.check(t, "cde", 3)
	w.found = running("ab")
	w.sync(false)
	w.check(t, "ab", 2)
	if got, want := w.srv.boxesAt(), []string{"0,0 60x36", "61,0 60x36"}; !reflect.DeepEqual(got, want) {
		t.Errorf("boxes %q; want %q", got, want)
	}
}

func TestBackdropIsNeverLeftSelected(t *testing.T) {
	w := startBoxes(t, "ab", "")
	w.srv.active = 0
	w.sync(true)
	w.check(t, "ab", 1)
}

// The shift+arrow keys go to the pane named here; "" is the edge.
func TestNeighbours(t *testing.T) {
	for _, tc := range []struct {
		letters string
		want    []string // left right up down, per tile
	}{
		{"a", []string{"    "}},
		{"ab", []string{" b  ", "a   "}},
		{"abc", []string{" b c", "a  c", "  a "}},
		{"abcd", []string{" b c", "a  d", " da ", "c b "}},
	} {
		for _, w := range []*world{start(t, tc.letters, ""), startBoxes(t, tc.letters, "")} {
			name := map[string]string{"": " "}
			for _, p := range w.srv.panes {
				name[p.id] = strings.TrimPrefix(p.shows, "attach sf-")
			}
			var got []string
			for _, p := range w.srv.panes {
				if !p.base {
					got = append(got, name[p.next["@sf_left"]]+name[p.next["@sf_right"]]+name[p.next["@sf_up"]]+name[p.next["@sf_down"]])
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s (boxes %v): %q; want %q", tc.letters, w.srv.boxes, got, tc.want)
			}
		}
	}
}
