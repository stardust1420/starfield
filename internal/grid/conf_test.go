package grid

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/stardust1420/starfield/internal/sessions"
)

var styles = regexp.MustCompile(`#\[[^]]*\]`)

func plainLabel(s sessions.Session, width int) string {
	return styles.ReplaceAllString(Label(s, width), "")
}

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
		{s(sessions.Running, "busy"), "api │ Fix sync  ● RUNNING "},
		{s(sessions.Running, "idle"), "api │ Fix sync  ○ IDLE "},
		{s(sessions.Running, "waiting"), "api │ Fix sync  ● WAITING "},
		{s(sessions.Running, ""), "api │ Fix sync  ○ IDLE "},
		{s(sessions.Starting, ""), "api │ Fix sync  ◔ STARTING "},
		{s(sessions.External, "busy"), "api │ Fix sync  ◌ EXTERNAL · RUNNING "},
		{noDir, "(unknown directory) │ Fix sync  ● RUNNING "},
		{noTitle, "api  ● RUNNING "},
	} {
		if got := plainLabel(tc.s, 100); got != tc.want {
			t.Errorf("Label = %q; want %q", got, tc.want)
		}
	}
}

func TestLabelEscapesFormats(t *testing.T) {
	got := Label(sessions.Session{Dir: "/x/a#b", Title: "#[fg=red]x #(id)", State: sessions.Running}, 100)
	for _, want := range []string{"##[fg=red]x ##(id)", "a##b"} {
		if !strings.Contains(got, want) {
			t.Errorf("Label = %q; missing %q", got, want)
		}
	}
}

// tmux cuts the right-hand side first, so a label that is too long would
// lose the state.
func TestLabelFitsItsTile(t *testing.T) {
	long := sessions.Session{Dir: "/x/" + strings.Repeat("p", 60), Title: strings.Repeat("t", 200), State: sessions.Running}
	short := long
	short.Dir = "/x/api"
	for _, width := range []int{30, 40, 66, 120} {
		for _, s := range []sessions.Session{long, short} {
			got := plainLabel(s, width)
			if w := lipgloss.Width(got); w > width-labelInset {
				t.Errorf("width %d: label is %d cells", width, w)
			}
			if !strings.HasSuffix(got, "○ IDLE ") {
				t.Errorf("width %d: state lost in %q", width, got)
			}
		}
		if got := plainLabel(short, width); !strings.HasPrefix(got, "api │ t") {
			t.Errorf("width %d: %q", width, got)
		}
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
		"set -g pane-border-status top", "#{?pane_active,", "#{@sf_label}",
		"set -gq pane-scrollbars on", // -q: tmux before 3.6 has none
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
