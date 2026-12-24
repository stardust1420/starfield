package src

import (
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/stardust1420/starfield/internal/grid"
)

type fakeGrid struct{ closed bool }

func (g *fakeGrid) AttachCmd() *exec.Cmd { return exec.Command("true") }
func (g *fakeGrid) Close()               { g.closed = true }

var ctrlA = tea.KeyMsg{Type: tea.KeyCtrlA}

// fakeOpen replaces openGrid and records where it was opened from.
func fakeOpen(t *testing.T, err error) (*fakeGrid, *[]string) {
	t.Helper()
	g, froms := &fakeGrid{}, &[]string{}
	old := openGrid
	openGrid = func(d Deps, from string, w, h int) (gridHandle, error) {
		*froms = append(*froms, from)
		if err != nil {
			return nil, err
		}
		return g, nil
	}
	t.Cleanup(func() { openGrid = old })
	return g, froms
}

func gridHome(t *testing.T, ops sessionOps) homeModel {
	t.Helper()
	m := InitHomeModel(Deps{Cfg: testCfg()}, 100, 40)
	m.deps.Cfg.GridKey = "C-a"
	m.keys = m.viewKeys(false)
	m.ops, m.historyDays = ops, 0
	return update(t, m, discoveredMsg{id: m.tickID, sessions: twoProjects(time.Now())})
}

func update(t *testing.T, m homeModel, msg tea.Msg) homeModel {
	t.Helper()
	next, _ := m.Update(msg)
	return next.(homeModel)
}

func TestTeaKey(t *testing.T) {
	for in, want := range map[string]string{"C-a": "ctrl+a", "C-A": "ctrl+a", "M-m": "alt+m", "F5": "f5", "": ""} {
		if got := teaKey(in); got != want {
			t.Errorf("teaKey(%q) = %q; want %q", in, got, want)
		}
	}
}

func TestGridKeyOpensFromBothViews(t *testing.T) {
	_, froms := fakeOpen(t, nil)
	projects := gridHome(t, &fakeOps{})
	for _, m := range []homeModel{projects, send(t, projects, "enter")} {
		_, cmd := m.Update(ctrlA)
		msgs := runAll(cmd)
		if len(msgs) != 1 || msgs[0].(gridReadyMsg).g == nil {
			t.Fatalf("msgs = %#v", msgs)
		}
	}
	if !reflect.DeepEqual(*froms, []string{"", ""}) {
		t.Errorf("opened from %q", *froms)
	}
}

func TestGridKeyWhileFiltering(t *testing.T) {
	_, froms := fakeOpen(t, nil)
	m := send(t, gridHome(t, &fakeOps{}), "/", "a")
	next, cmd := m.Update(ctrlA)
	runAll(cmd)
	if len(*froms) != 1 || next.(homeModel).filter.query() != "a" {
		t.Errorf("opened %d, filter %q", len(*froms), next.(homeModel).filter.query())
	}
}

func TestGridKeyIgnoredDuringConfirm(t *testing.T) {
	_, froms := fakeOpen(t, nil)
	m := gridHome(t, &fakeOps{})
	m.confirm = &confirmPrompt{title: "stop?", yes: "stop", run: func() tea.Msg { return nil }}
	_, cmd := m.Update(ctrlA)
	runAll(cmd)
	if len(*froms) != 0 {
		t.Error("grid opened over a confirmation")
	}
}

func TestGridKeysIgnoredWhileOpening(t *testing.T) {
	_, froms := fakeOpen(t, nil)
	m := update(t, gridHome(t, &fakeOps{}), ctrlA)
	for _, k := range []tea.KeyMsg{ctrlA, keyMsg("n"), keyMsg("enter"), keyMsg("q")} {
		next, cmd := m.Update(k)
		if _, ok := next.(homeModel); !ok || cmd != nil || next.(homeModel).project != "" {
			t.Errorf("%q acted while the grid was opening", k)
		}
	}
	if len(*froms) != 0 { // the first command was never run
		t.Errorf("opened %d times", len(*froms))
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd == nil {
		t.Error("ctrl+c can't quit")
	}
}

func TestGridNoSessions(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{{grid.ErrNoSessions, "no active sessions"}, {errors.New("boom"), "grid: boom"}} {
		fakeOpen(t, tc.err)
		m := send(t, gridHome(t, &fakeOps{}), "enter")
		next, cmd := m.Update(ctrlA)
		m = update(t, next.(homeModel), runAll(cmd)[0])
		if m.status.text != tc.want || m.project == "" || m.gridBusy {
			t.Errorf("status %q, project %q, busy %v", m.status.text, m.project, m.gridBusy)
		}
	}
}

func TestAttachDoneWithMarkerOpensGrid(t *testing.T) {
	_, froms := fakeOpen(t, nil)
	_, cmd := gridHome(t, &fakeOps{}).Update(attachDoneMsg{name: "sf-1", grid: true})
	runAll(cmd)
	if !reflect.DeepEqual(*froms, []string{"sf-1"}) {
		t.Errorf("opened from %q", *froms)
	}
}

func TestGridExitClosesIt(t *testing.T) {
	for _, tc := range []struct {
		err      error
		wantHome bool
		wantErr  bool
	}{
		{nil, false, false},
		{exec.Command("sh", "-c", "exit 10").Run(), true, false},
		{exec.Command("sh", "-c", "exit 1").Run(), false, false}, // its last session ended
		{errors.New("no tty"), false, true},
	} {
		g := &fakeGrid{}
		_, cmd := gridHome(t, &fakeOps{alive: true}).Update(gridExitMsg{g: g, from: "sf-1", err: tc.err})
		done := runAll(cmd)[0].(gridDoneMsg)
		if !g.closed || done.home != tc.wantHome || (done.err != nil) != tc.wantErr || !done.alive || done.from != "sf-1" {
			t.Errorf("%v: closed %v, %+v", tc.err, g.closed, done)
		}
	}
}

func TestGridDoneReturnsToScreen(t *testing.T) {
	m := send(t, gridHome(t, &fakeOps{}), "enter")
	m.gridBusy = true
	project, cursor := m.project, m.grid.cursor
	next, cmd := m.Update(gridDoneMsg{})
	m = next.(homeModel)
	if m.project != project || m.grid.cursor != cursor || m.gridBusy || !m.inFlight || cmd == nil {
		t.Errorf("project %q, cursor %d, busy %v, refreshing %v", m.project, m.grid.cursor, m.gridBusy, m.inFlight)
	}
}

func TestGridDoneReattaches(t *testing.T) {
	f := &fakeOps{}
	m := gridHome(t, f)
	m.Update(gridDoneMsg{from: "sf-1", alive: true})
	if !reflect.DeepEqual(f.attached, []string{"sf-1"}) {
		t.Errorf("attached %q", f.attached)
	}
}

func TestGridDoneSessionGone(t *testing.T) {
	f := &fakeOps{}
	m := update(t, gridHome(t, f), gridDoneMsg{from: "sf-1"})
	if len(f.attached) != 0 || m.status.text != "" {
		t.Errorf("attached %q, status %q", f.attached, m.status.text)
	}
}

func TestGridDoneHome(t *testing.T) {
	f := &fakeOps{}
	m := send(t, gridHome(t, f), "enter")
	m = update(t, m, gridDoneMsg{home: true, from: "sf-1", alive: true})
	if m.project != "" || len(f.attached) != 0 {
		t.Errorf("project %q, attached %q", m.project, f.attached)
	}
}

func TestGridKeyInHelp(t *testing.T) {
	m := gridHome(t, &fakeOps{})
	for _, m := range []homeModel{m, send(t, m, "enter"), send(t, m, "enter", "esc")} {
		if w := lipgloss.Width(m.help.View(m.keys)); w > 76 {
			t.Errorf("short help is %d wide; it has to fit 80 columns", w)
		}
		if v := m.View(); !strings.Contains(v, "ctrl+a grid") {
			t.Errorf("no grid key in the help:\n%s", v)
		}
	}
	m.deps.Cfg.GridKey = ""
	m.keys = m.viewKeys(false)
	if strings.Contains(m.View(), "grid") {
		t.Error("help shows a key that is off")
	}
}
