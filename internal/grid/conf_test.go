package grid

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/stardust1420/starfield/internal/sessions"
)

var styles = regexp.MustCompile(`#\[[^]]*\]`)

func TestLabel(t *testing.T) {
	s := func(st sessions.State, status string) sessions.Session {
		return sessions.Session{Dir: "/x/api", Title: "Fix sync", State: st, Status: status}
	}
	noDir, noTitle := s(sessions.Running, "busy"), s(sessions.Running, "busy")
	noDir.Dir, noTitle.Title = "", ""
	for _, tc := range []struct {
		s    sessions.Session
		want string
	}{
		{s(sessions.Running, "busy"), "● api · Fix sync · running"},
		{s(sessions.Running, "idle"), "○ api · Fix sync · idle"},
		{s(sessions.Running, "waiting"), "● api · Fix sync · waiting"},
		{s(sessions.Running, ""), "○ api · Fix sync · idle"},
		{s(sessions.Starting, ""), "◔ api · Fix sync · starting"},
		{s(sessions.External, "busy"), "◌ api · Fix sync · external · running"},
		{noDir, "● (unknown directory) · Fix sync · running"},
		{noTitle, "● api · running"},
	} {
		if got := styles.ReplaceAllString(Label(tc.s), ""); got != tc.want {
			t.Errorf("Label = %q; want %q", got, tc.want)
		}
	}
}

func TestLabelEscapesFormats(t *testing.T) {
	got := Label(sessions.Session{Dir: "/x/a#b", Title: "#[fg=red]x #(id)", State: sessions.Running})
	for _, want := range []string{"##[fg=red]x ##(id)", "a##b"} {
		if !strings.Contains(got, want) {
			t.Errorf("Label = %q; missing %q", got, want)
		}
	}
}

func TestLabelCutsLongTitle(t *testing.T) {
	got := styles.ReplaceAllString(Label(sessions.Session{Dir: "/x/api", Title: strings.Repeat("t", 200), State: sessions.Running}), "")
	title := strings.Split(got, " · ")[1]
	if lipgloss.Width(title) != 40 || !strings.HasSuffix(title, "…") {
		t.Errorf("title = %q", title)
	}
}

func TestExternalText(t *testing.T) {
	got := ExternalText(sessions.Session{Dir: "/x/api", PID: 42, LastPrompt: "do \x1b[31mit;", State: sessions.External})
	for _, want := range []string{"api", "pid 42", "running in another terminal", "it;"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	// tmux reads an argument ending in ";" as the end of a command.
	if !strings.HasSuffix(got, "\n") || strings.Contains(got, "\x1b") {
		t.Errorf("text = %q", got)
	}
}

func TestHeader(t *testing.T) {
	for _, tc := range []struct{ w, h, want int }{
		{120, 40, 4}, {73, 40, 1}, {120, 35, 1}, {74, 36, 4},
	} {
		if got := Header(tc.w, tc.h); got != tc.want {
			t.Errorf("Header(%d, %d) = %d; want %d", tc.w, tc.h, got, tc.want)
		}
	}
}

func TestArt(t *testing.T) {
	for i := range artStarfield {
		if w := lipgloss.Width(artStarfield[i]); w != 25 {
			t.Errorf("starfield row %d is %d wide", i, w)
		}
		if w := lipgloss.Width(artMission[i]); w != 40 {
			t.Errorf("mission row %d is %d wide", i, w)
		}
	}
}

func TestRenderConf(t *testing.T) {
	conf := RenderConf("C-a", "C-Enter", "C-]")
	for _, want := range []string{
		"set -s extended-keys on", "set -g prefix None", "set -g mouse on",
		"set -g pane-border-status top", `set -g pane-border-format " #{@sf_label} "`,
		"set -g remain-on-exit on", `set-hook -g pane-died "wait-for -S sf-grid"`,
		"bind -n C-a detach-client\n", `bind -n C-] detach-client -E "exit 10"`,
		"bind -n C-Enter { resize-pane -Z", "bind -n S-Up {", "bind -n S-Down {",
		"bind -n S-Left {", "bind -n S-Right {",
		"C-Enter full screen", "C-a back", "C-] projects", artMission[0],
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf missing %q", want)
		}
	}
	for _, table := range []string{"copy-mode", "copy-mode-vi"} { // scrolled back
		for _, key := range []string{"C-a", "C-]", "C-Enter", "S-Up"} {
			if !strings.Contains(conf, "bind -T "+table+" "+key+" ") {
				t.Errorf("%s not bound in %s", key, table)
			}
		}
	}
	if conf := RenderConf("C-a", "", "C-]"); strings.Contains(conf, "resize-pane") || strings.Contains(conf, "full screen") {
		t.Error("conf binds full screen without a key")
	}
}
