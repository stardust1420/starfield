package grid

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/stardust1420/starfield/internal/sessions"
	"github.com/stardust1420/starfield/internal/tmux"
)

// Colours, as on the home screen and the session status bar.
const (
	coral  = "#d97757"
	green  = "#5fd787"
	steel  = "#7aa2f7"
	dim    = "#565f89"
	text   = "#a9b1d6"
	border = "#3b4261"
)

// The header art, half the height of the home screen's banner.
var (
	artStarfield = [3]string{
		"╔═╗╔╦╗╔═╗╦═╗╔═╗╦╔═╗╦  ╔╦╗",
		"╚═╗ ║ ╠═╣╠╦╝╠╣ ║║╣ ║   ║║",
		"╚═╝ ╩ ╩ ╩╩╚═╚  ╩╚═╝╩═╝═╩╝",
	}
	artMission = [3]string{
		"╔╦╗╦╔═╗╔═╗╦╔═╗╔╗╔  ╔═╗╔═╗╔╗╔╔╦╗╦═╗╔═╗╦  ",
		"║║║║╚═╗╚═╗║║ ║║║║  ║  ║ ║║║║ ║ ╠╦╝║ ║║  ",
		"╩ ╩╩╚═╝╚═╝╩╚═╝╝╚╝  ╚═╝╚═╝╝╚╝ ╩ ╩╚═╚═╝╩═╝",
	}
	artShades = [3]string{"#f0ab88", coral, "#c4643f"}
)

// The smallest window that shows the art, and the whole info row.
const (
	artMinWidth  = 74
	artMinHeight = 36
	infoWidth    = 100 // narrower than this, the info row is abbreviated
)

// Header is the rows the header takes in a window of this size: the art and
// the info row, or the info row alone.
func Header(w, h int) int {
	if w >= artMinWidth && h >= artMinHeight {
		return len(artStarfield) + 1
	}
	return 1
}

// escape makes s literal in a tmux format, where # starts a style.
func escape(s string) string { return strings.ReplaceAll(s, "#", "##") }

// clean is s on one line, without control characters.
func clean(s string) string { return strings.Join(strings.Fields(sessions.Sanitize(s)), " ") }

func fg(colour, s string) string { return "#[fg=" + colour + "]" + s }

func projectOf(s sessions.Session) string {
	if s.Dir == "" {
		return "(unknown directory)"
	}
	return clean(filepath.Base(s.Dir))
}

// activity words the registry status.
func activity(status string) string {
	switch status {
	case "busy":
		return "running"
	case "", "idle":
		return "idle"
	}
	return clean(status)
}

// Label is a tile's border title, in tmux format syntax:
// "● project · title · state".
func Label(s sessions.Session) string {
	state := activity(s.Status)
	glyph, colour := "●", green
	switch {
	case s.State == sessions.Starting:
		glyph, colour, state = "◔", coral, "starting"
	case s.State == sessions.External:
		glyph, colour, state = "◌", steel, "external · "+state
	case state == "idle":
		glyph, colour = "○", dim
	case state != "running": // e.g. waiting for the user
		colour = coral
	}
	sep := fg(dim, " · ")
	out := fg(colour, glyph+" ") + fg(text, escape(projectOf(s)))
	if title := clean(s.Title); title != "" {
		out += sep + fg(text, escape(ansi.Truncate(title, 40, "…")))
	}
	return out + sep + fg(colour, escape(state))
}

// ExternalText fills the tile of a session in another terminal, which can't
// be shown live. It ends in a newline: tmux takes an argument ending in ";"
// as the end of the command.
func ExternalText(s sessions.Session) string {
	out := fmt.Sprintf("\n  %s\n\n  running in another terminal (pid %d)\n", projectOf(s), s.PID)
	if p := clean(s.LastPrompt); p != "" {
		out += "\n  last prompt: " + p + "\n"
	}
	return out + "\n  To use it here, quit it there, then resume it from starfield.\n"
}

// RenderConf is the grid server's tmux config. A key of "" is left unbound.
func RenderConf(gridKey, zoomKey, detachKey string) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("# starfield grid tmux config (generated)")
	b.WriteString(tmux.BaseConf())
	w(`set -g pane-border-status top`)
	w(`set -g pane-border-format " #{@sf_label} "`)
	w(`set -g pane-border-style "fg=%s"`, border)
	w(`set -g pane-active-border-style "fg=%s"`, coral)
	w("# a tile whose session ended stays until the next sync")
	w(`set -g remain-on-exit on`)
	w(`set-hook -g pane-died "wait-for -S sf-grid"`)
	w(`set -g @sf_scroll 0`)
	w(`set -g @sf_rows 1`)

	w("# header: the art over an info row, or the info row alone")
	keys, short := []string{"shift+arrows move"}, []string{"shift+arrows"}
	if zoomKey != "" {
		keys = append(keys, zoomKey+" full screen")
		short = append(short, zoomKey+" full")
	}
	if gridKey != "" {
		keys = append(keys, gridKey+" back")
		short = append(short, gridKey+" back")
	}
	keys = append(keys, detachKey+" projects")
	short = append(short, detachKey+" projects")
	row := func(name string, keys []string) string {
		return fg(coral, " ✦ "+name) + fg(text, "#{@sf_pos}") +
			"#[align=right]" + fg(dim, strings.Join(keys, " · ")+" ")
	}
	info := fmt.Sprintf("#{?#{e|<:#{client_width},%d},%s,%s}", infoWidth, row("", short), row("mission control  ", keys))
	art := func(i int) string {
		return "#[align=centre]" + fg(artShades[i], artStarfield[i]+"   "+artMission[i])
	}
	w(`set -g status-style "bg=#1a1b26,fg=%s"`, text)
	w(`set -g status-interval 5`)
	w(`set -g status-position top`)
	w(`set -g status on`)
	w(`set -g status-format[0] "#{?#{||:#{window_zoomed_flag},#{==:#{@sf_rows},1}},%s,%s}"`, info, art(0))
	w(`set -g status-format[1] "%s"`, art(1))
	w(`set -g status-format[2] "%s"`, art(2))
	w(`set -g status-format[3] "%s"`, info)

	w("# keys; while a tile is zoomed, shift+arrows go to its session")
	bind := func(key, format string, args ...any) {
		b.WriteString(tmux.Bind(key, fmt.Sprintf(format, args...)))
	}
	if gridKey != "" {
		bind(gridKey, `detach-client`)
	}
	bind(detachKey, `detach-client -E "exit %d"`, ExitHome)
	if zoomKey != "" {
		bind(zoomKey, `{ resize-pane -Z ; if -F "#{window_zoomed_flag}" { set -g status on } { set -gF status "#{?#{==:#{@sf_rows},1},on,#{@sf_rows}}" } }`)
	}
	move := func(key, edge, atEdge, dir string) {
		bind(key, `{ if -F "#{window_zoomed_flag}" { send-keys %s } { if -F "#{%s}" { %s } { select-pane %s } } }`, key, edge, atEdge, dir)
	}
	scroll := func(op string) string {
		return `set -gF @sf_scroll "#{e|` + op + `:#{@sf_scroll},1}" ; wait-for -S sf-grid`
	}
	move("S-Up", "pane_at_top", scroll("-"), "-U")
	move("S-Down", "pane_at_bottom", scroll("+"), "-D")
	// At the sides select-pane would wrap round; stay put instead.
	move("S-Left", "pane_at_left", "select-pane", "-L")
	move("S-Right", "pane_at_right", "select-pane", "-R")
	return b.String()
}
