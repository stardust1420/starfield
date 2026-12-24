package grid

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stardust1420/starfield/internal/sessions"
	"github.com/stardust1420/starfield/internal/tmux"
)

// eventually waits for ok, for up to 5 s.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

// TestGridLifecycle runs a real grid over real sessions. A third tmux server
// plays the user's terminal, since a test has no TTY.
func TestGridLifecycle(t *testing.T) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not installed")
	}
	tmp, err := os.MkdirTemp("/tmp", "sfg") // short: socket paths are limited
	if err != nil {
		t.Skipf("no short temp dir: %v", err)
	}
	t.Setenv("TMUX_TMPDIR", tmp)
	t.Setenv("TMUX", "")
	// tmux picks its copy-mode keys from these; emacs ones bind C-a.
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "")
	server := func(name, conf string) *tmux.Client {
		c := &tmux.Client{Bin: bin, Socket: name, ConfPath: tmp + "/" + name + ".conf"}
		if err := os.WriteFile(c.ConfPath, []byte(conf), 0o644); err != nil {
			t.Fatal(err)
		}
		return c
	}
	ses := server("ses", tmux.RenderConf("C-]", "C-a"))
	term := server("term", "set -g prefix None\nset -s extended-keys always\nset -g default-terminal tmux-256color\nset -g status off\nset -as terminal-features \",*:RGB\"\n")
	t.Cleanup(func() {
		_, _ = term.Run("kill-server")
		_, _ = ses.Run("kill-server")
		os.RemoveAll(tmp)
	})

	for _, r := range "abcde" {
		if err := ses.NewSession("sf-"+string(r), tmp, string(r), []string{"cat"}, 80, 24); err != nil {
			if strings.Contains(err.Error(), "Operation not permitted") {
				t.Skipf("sandbox forbids creating the tmux socket: %v", err)
			}
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	discover := func() ([]sessions.Session, error) {
		mu.Lock()
		defer mu.Unlock()
		panes, err := ses.List()
		var out []sessions.Session
		for _, p := range panes {
			out = append(out, sessions.Session{ID: p.ClaudeID, Title: "title-" + p.ClaudeID,
				Dir: "/x/api", TmuxName: p.Session, State: sessions.Running})
		}
		return out, err
	}
	open := func() *Grid {
		g, err := Open(Options{Bin: bin, StateDir: tmp, GridKey: "C-a", ZoomKey: "C-Enter", DetachKey: "C-]",
			Width: 140, Height: 40, Sessions: ses, Discover: discover})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(g.Close)
		quoted := make([]string, 0, 12)
		for _, a := range g.AttachCmd().Args {
			quoted = append(quoted, "'"+a+"'")
		}
		if _, err := term.Run("new-session", "-d", "-s", "t", "-x", "140", "-y", "40", "--",
			"sh", "-c", "env -u TMUX "+strings.Join(quoted, " ")+"; echo EXIT-$?; exec cat"); err != nil {
			t.Fatal(err)
		}
		return g
	}
	screen := func() string { s, _ := term.Run("capture-pane", "-p", "-t", "=t:"); return s }
	press := func(keys ...string) {
		t.Helper()
		if _, err := term.Run(append([]string{"send-keys", "-t", "=t:"}, keys...)...); err != nil {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	shows := func(letters string) func() bool {
		return func() bool {
			s := screen()
			for _, r := range "abcde" {
				if strings.Contains(s, "title-"+string(r)) != strings.ContainsRune(letters, r) {
					return false
				}
			}
			return true
		}
	}
	text := func(name string) string { s, _ := ses.Capture(name, 20); return s }

	g := open()
	eventually(t, "four tiles under the art", func() bool {
		return shows("abcd")() && strings.Contains(screen(), artStarfield[0]) && strings.Contains(screen(), "1–4 of 5")
	})
	if msgs, _ := g.run("show-messages"); regexp.MustCompile(`\.conf:\d+:`).MatchString(msgs) {
		t.Errorf("conf errors: %s", msgs)
	}

	if s := screen(); !strings.Contains(s, "▸ api │ title-a") || strings.Count(s, "▸ ") != 1 || strings.Count(s, "○ IDLE") != 4 {
		t.Errorf("headers don't mark one active tile and four states:\n%s", s)
	}

	if v, _ := g.run("display-message", "-p", "#{pane-scrollbars}"); v == "on" { // tmux 3.6
		if left, _ := g.run("display-message", "-p", "-t", target+".0", "#{pane_left}"); left != "2" {
			t.Errorf("tile starts at column %s; want a gap of 2", left)
		}
	}

	press("hello", "Enter")
	eventually(t, "typing reaches the selected session", func() bool { return strings.Contains(text("sf-a"), "hello") })
	for _, other := range []string{"sf-b", "sf-c", "sf-d"} {
		if strings.Contains(text(other), "hello") {
			t.Errorf("typing also reached %s", other)
		}
	}
	if out, _ := term.Run("capture-pane", "-p", "-e", "-t", "=t:"); regexp.MustCompile(`139;144;168m *hello`).MatchString(out) {
		t.Error("the active tile's text is faded")
	}
	press("S-Left") // already leftmost: must not wrap round
	press("S-Right")
	press("to-b", "Enter") // not "right": send-keys would press that key
	eventually(t, "shift+right selects the next tile", func() bool { return strings.Contains(text("sf-b"), "to-b") })

	press("S-Down") // bottom row
	press("S-Down") // scrolls
	eventually(t, "scrolled to c d e", shows("cde"))
	press("S-Up")
	press("S-Up")
	eventually(t, "scrolled back", shows("abcd"))

	zoomed := func() string { s, _ := g.run("display-message", "-p", "-t", target, "#{window_zoomed_flag}"); return s }
	press("C-Enter")
	eventually(t, "full screen, without the art", func() bool {
		return zoomed() == "1" && !strings.Contains(screen(), artStarfield[0])
	})
	press("C-Enter")
	eventually(t, "back to four tiles", func() bool {
		return zoomed() == "0" && shows("abcd")() && strings.Contains(screen(), artStarfield[0])
	})

	if err := ses.Kill("sf-c"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the ended session's tile goes", shows("abde"))

	socket, err := g.run("display-message", "-p", "#{socket_path}")
	if err != nil {
		t.Fatal(err)
	}
	press("C-a")
	eventually(t, "the grid key exits 0", func() bool { return strings.Contains(screen(), "EXIT-0") })
	g.Close()
	if _, err := os.Stat(g.client.ConfPath); !os.IsNotExist(err) {
		t.Errorf("conf left behind: %v", err)
	}
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Errorf("socket left behind: %v", err)
	}
	if _, err := g.run("list-sessions"); err == nil {
		t.Error("grid server still running")
	}
	for _, r := range "abde" {
		name := "=sf-" + string(r) + ":"
		if got, err := ses.Run("show-options", "-v", "-t", name, "status"); err != nil || got != "on" {
			t.Errorf("%s status bar = %q, %v", name, got, err)
		}
	}

	_, _ = term.Run("kill-server")
	time.Sleep(200 * time.Millisecond)
	g = open()
	eventually(t, "reopened", shows("abde"))
	press("C-]")
	eventually(t, "the detach key exits 10", func() bool { return strings.Contains(screen(), fmt.Sprintf("EXIT-%d", ExitHome)) })
	g.Close()

	// The grid key also works in a session that is scrolled back.
	_, _ = term.Run("kill-server")
	time.Sleep(200 * time.Millisecond)
	if _, err := term.Run("new-session", "-d", "-s", "t", "-x", "80", "-y", "24", "--",
		"sh", "-c", strings.Join(ses.TileArgv("sf-a"), " ")+"; echo EXIT-$?; exec cat"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "attached", func() bool { return strings.Contains(screen(), "hello") })
	if _, err := ses.Run("copy-mode", "-t", "=sf-a:"); err != nil {
		t.Fatal(err)
	}
	press("C-a")
	eventually(t, "the grid key leaves a scrolled-back session", func() bool { return strings.Contains(screen(), "EXIT-0") })
	if !ses.TakeGrid("sf-a") {
		t.Error("no marker from a scrolled-back session")
	}

	_, _ = term.Run("kill-server")
	time.Sleep(200 * time.Millisecond)
	g = open()
	eventually(t, "reopened again", shows("abde"))
	if _, err := term.Run("resize-window", "-t", "=t:", "-x", "80", "-y", "24"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the whole info row fits 80 columns", func() bool {
		row := strings.Split(screen(), "\n")[0]
		return strings.Contains(row, "1–4 of 4") && strings.Contains(row, "shift+arrows") && strings.Contains(row, "C-] projects")
	})
	for _, r := range "abde" {
		_ = ses.Kill("sf-" + string(r))
	}
	eventually(t, "the grid closes with its last session", func() bool { return strings.Contains(screen(), "EXIT-") })
	g.Close()
}
