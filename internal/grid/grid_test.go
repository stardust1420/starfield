package grid

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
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
}

type fakePane struct {
	id, shows, label string
	dead             bool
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
	f.panes = append(f.panes, &fakePane{id: fmt.Sprintf("%%%d", f.next), shows: argv})
	f.next++
}

func (f *fakeServer) run(args ...string) (string, error) {
	last := args[len(args)-1]
	switch args[0] {
	case "list-panes":
		var out []string
		for i, p := range f.panes {
			b := map[bool]int{true: 1}
			out = append(out, fmt.Sprintf("%s %d %d %d %d %d", p.id, b[i == f.active], b[p.dead], b[f.zoomed], f.scroll, 120/min(len(f.panes), 2)))
		}
		return strings.Join(out, "\n"), nil
	case "list-clients":
		return "120 40", nil
	case "new-session", "split-window":
		f.add(last)
	case "respawn-pane":
		_, p := f.find(args)
		p.shows, p.dead = last, false
	case "kill-pane":
		i, _ := f.find(args)
		f.panes = slices.Delete(f.panes, i, i+1)
	case "select-pane":
		f.active, _ = f.find(args)
	case "resize-pane":
		f.zoomed = !f.zoomed
	case "kill-server":
		f.killed = true
	case "set-option":
		if args[len(args)-2] == "@sf_label" {
			_, p := f.find(args)
			p.label = last
		}
		return "", nil // not a tile change
	}
	f.calls = append(f.calls, strings.Join(args, " "))
	return "", nil
}

// shows is the session letters on screen, in pane order.
func (f *fakeServer) shows() string {
	var out string
	for _, p := range f.panes {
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
	w := &world{srv: &fakeServer{}, ses: &fakeSessions{bar: map[string]bool{}}, found: running(letters)}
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
	w := &world{srv: &fakeServer{}, ses: &fakeSessions{bar: map[string]bool{}}}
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
