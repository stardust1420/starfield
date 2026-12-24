package src

import (
	"errors"
	"os/exec"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/stardust1420/starfield/internal/grid"
	"github.com/stardust1420/starfield/internal/sessions"
)

// The session grid ("mission control", internal/grid) takes the terminal
// like an attach does. ctrl+a opens it from either view of the home screen
// or from an attached session, and it goes back there:
//
//	ctrl+a -> gridReadyMsg -> (the grid) -> gridExitMsg -> gridDoneMsg

// gridHandle is an open grid. *grid.Grid satisfies it; tests use a fake.
type gridHandle interface {
	AttachCmd() *exec.Cmd
	Close()
}

// from, in these messages, is the tmux session the grid was opened from; ""
// is the home screen.
type (
	// gridReadyMsg means the grid can be shown, or couldn't be opened.
	gridReadyMsg struct {
		g    gridHandle
		from string
		err  error
	}
	// gridExitMsg means the user left the grid; it still has to be closed.
	gridExitMsg struct {
		g    gridHandle
		from string
		err  error
	}
	// gridDoneMsg means the grid is gone. home asks for the projects
	// screen; alive is whether from still exists.
	gridDoneMsg struct {
		from        string
		home, alive bool
		err         error
	}
)

// openGrid starts a grid with the session from selected. Tests replace it.
var openGrid = func(d Deps, from string, w, h int) (gridHandle, error) {
	g, err := grid.Open(grid.Options{
		Bin: d.Tmux.Bin, StateDir: d.Cfg.StateDir,
		GridKey: d.Cfg.GridKey, ZoomKey: d.Cfg.ZoomKey, DetachKey: d.Cfg.DetachKey,
		Width: w, Height: h, Select: from, Sessions: d.Tmux,
		Discover: func() ([]sessions.Session, error) {
			discoverMu.Lock()
			defer discoverMu.Unlock()
			return d.Disc.DiscoverWithin(d.Cfg.HistoryDays)
		},
	})
	if err != nil {
		return nil, err // not g: a nil *Grid in the interface isn't nil
	}
	return g, nil
}

// teaKey turns a tmux key into Bubble Tea's name for it: C-a is ctrl+a.
func teaKey(k string) string {
	if strings.Contains(k, "C-") || len(k) > 1 && k[0] == 'F' {
		k = strings.ReplaceAll(strings.ToLower(k), "c-", "C-")
	}
	return strings.NewReplacer("C-", "ctrl+", "M-", "alt+", "m-", "alt+", "S-", "shift+", "s-", "shift+").Replace(k)
}

// viewKeys is the bindings of one of the home screen's views, with the
// configured grid key.
func (m homeModel) viewKeys(inProject bool) homeKeyMap {
	k := projectKeys
	if inProject {
		k = sessionKeys
	}
	name := teaKey(m.deps.Cfg.GridKey)
	k.Grid = key.NewBinding(key.WithKeys(name), key.WithHelp(name, "grid"))
	k.Grid.SetEnabled(name != "")
	return k
}

// openGridFrom opens the grid. Until it is done, gridBusy keeps other keys
// from starting something that would fight it for the terminal, or from
// quitting while its server has no client yet to take it down.
func (m homeModel) openGridFrom(from string) (homeModel, tea.Cmd) {
	if m.ops == nil {
		return m, m.setStatus(statusError, "tmux unavailable")
	}
	m.gridBusy = true
	deps := m.deps
	w, h := m.windowSize()
	return m, func() tea.Msg {
		g, err := openGrid(deps, from, w, h)
		return gridReadyMsg{g: g, from: from, err: err}
	}
}

func (m homeModel) gridReady(msg gridReadyMsg) (homeModel, tea.Cmd) {
	switch {
	case errors.Is(msg.err, grid.ErrNoSessions):
		m.gridBusy = false
		return m, m.setStatus(statusError, msg.err.Error())
	case msg.err != nil:
		m.gridBusy = false
		return m, m.setStatus(statusError, "grid: "+msg.err.Error())
	}
	return m, tea.ExecProcess(msg.g.AttachCmd(), func(err error) tea.Msg {
		return gridExitMsg{g: msg.g, from: msg.from, err: err}
	})
}

// closeGridCmd takes the grid down and works out where to go next. The
// client's exit code says which key left it; other codes mean its server
// ended, which is how it goes when the last session does.
func closeGridCmd(ops sessionOps, msg gridExitMsg) tea.Cmd {
	return func() tea.Msg {
		msg.g.Close()
		done := gridDoneMsg{from: msg.from, err: msg.err}
		var ee *exec.ExitError
		if errors.As(msg.err, &ee) {
			done.err = nil
			done.home = ee.ExitCode() == grid.ExitHome
		}
		done.alive = msg.from != "" && ops.Alive(msg.from)
		return done
	}
}

func (m homeModel) gridDone(msg gridDoneMsg) (homeModel, tea.Cmd) {
	m.gridBusy = false
	var status tea.Cmd
	switch {
	case msg.err != nil:
		status = m.setStatus(statusError, "grid: "+msg.err.Error())
	case msg.home:
		if m.project != "" {
			m = m.closeProject()
		}
	case msg.alive:
		return m, attachCmd(m.ops, msg.from)
	}
	refresh := m.refreshCmd()
	return m, tea.Batch(status, refresh)
}
