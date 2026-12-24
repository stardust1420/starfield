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
	amber  = "#e0af68"
	ink    = "#1a1b26" // the dark of the header, and text on coral
	slate  = "#2f3549" // the header bar of a tile that isn't active
	bright = "#e6e9f5"
	faded  = "#8b90a8" // text in a tile that isn't active; reads on dark and light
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

// labelInset is the part of a tile's header that isn't its label: the edge
// tmux draws first, the active marker, and the end of the bar.
const labelInset = 10

// Label is a tile's header text, in tmux format syntax, for a tile of this
// width: "project │ title", and the state as a badge at the right. The
// project and title take the colours of the bar they are on, which shows
// the active tile. They are cut to fit, since tmux would cut the state.
func Label(s sessions.Session, width int) string {
	state := activity(s.Status)
	glyph, colour := "●", green
	switch {
	case s.State == sessions.Starting:
		glyph, colour, state = "◔", amber, "starting"
	case s.State == sessions.External:
		glyph, colour, state = "◌", steel, "external · "+state
	case state == "idle":
		glyph, colour = "○", text
	case state != "running": // e.g. waiting for the user
		colour = amber
	}
	badge := " " + glyph + " " + strings.ToUpper(state) + " "

	room := max(0, width-labelInset-ansi.StringWidth(badge)-1)
	project := ansi.Truncate(projectOf(s), room, "…")
	out := "#[bold]" + escape(project) + "#[nobold]"
	const sep = " │ "
	room -= ansi.StringWidth(project) + ansi.StringWidth(sep)
	if title := clean(s.Title); title != "" && room > 1 {
		out += sep + escape(ansi.Truncate(title, room, "…"))
	}
	return out + " #[align=right]#[bg=" + ink + "]#[bold]" + fg(colour, escape(badge))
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
	w("# every tile has a solid header bar, coral on the active one")
	bar := func(marker, colour, on string) string {
		return "#[fg=" + colour + "]#[bg=" + on + "]#[fill=" + on + "]" + marker
	}
	// The bar ends in blank cells: with a scrollbar, tmux 3.6 cuts up to
	// four off the end of a header at the screen's right edge.
	w(`set -g pane-border-format "#{?pane_active,%s,%s}#{@sf_label}#{?pane_active,%s,%s}#{?#{==:#{@sf_boxes},1},,  }"`,
		bar(" ▸ ", ink, coral), bar("   ", bright, slate), bar("  ", ink, coral), bar("  ", bright, slate))
	w(`set -g pane-border-lines heavy`)
	w(`set -g pane-border-style "fg=%s"`, dim)
	w(`set -g pane-active-border-style "fg=%s"`, coral)
	w("# plain text is faded in the other tiles")
	w(`set -g window-style "fg=%s"`, faded)
	w(`set -g window-active-style "fg=terminal"`)
	w("# an invisible scrollbar keeps text off the line to its left (tmux 3.6);")
	w("# it never shows in the alternate screen, which a tile's client would use")
	w(`set -g alternate-screen off`)
	w(`set -g history-limit 0`)
	w(`set -gq pane-scrollbars on`)
	w(`set -gq pane-scrollbars-position left`)
	w(`set -gq pane-scrollbars-style "bg=default,fg=default,width=1,pad=1"`)
	w("# a tile whose session ended stays until the next sync")
	w(`set -g remain-on-exit on`)
	for _, event := range []string{"pane-died", "client-attached", "client-resized"} {
		w(`set-hook -g %s "wait-for -S sf-grid"`, event)
	}
	w(`set -g @sf_boxes 0`)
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
			"#[align=right]" + fg(text, strings.Join(keys, " · ")+" ")
	}
	info := fmt.Sprintf("#{?#{e|<:#{client_width},%d},%s,%s}", infoWidth, row("", short), row("mission control  ", keys))
	// A box loses its border, and so its header, in full screen; the info row
	// stands in for it.
	var leave []string
	if zoomKey != "" {
		leave = append(leave, zoomKey+" tiles")
	}
	if gridKey != "" {
		leave = append(leave, gridKey+" back")
	}
	zoomed := bar(" ▸ ", ink, coral) + "#{@sf_label}#[align=centre]" + fg(text, strings.Join(leave, " · "))
	info = fmt.Sprintf("#{?#{&&:#{window_zoomed_flag},#{==:#{@sf_boxes},1}},%s,%s}", zoomed, info)
	art := func(i int) string {
		return "#[align=centre]" + fg(artShades[i], artStarfield[i]+"   "+artMission[i])
	}
	w(`set -g status-style "bg=%s,fg=%s"`, ink, text)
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
		bind(zoomKey, `{ resize-pane -Z ; if -F "#{window_zoomed_flag}" { set -g status on } { set -gF status "#{?#{==:#{@sf_rows},1},on,#{@sf_rows}}" } ; wait-for -S sf-grid }`)
	}
	// @sf_left and so on hold the pane next to this one, "" at the edge;
	// place sets them. tmux's own directions don't know boxes, and wrap round.
	move := func(key, next, atEdge string) {
		bind(key, `{ if -F "#{window_zoomed_flag}" { send-keys %s } { if -F "#{%s}" { run-shell -C "select-pane -t '#{%s}'" } { %s } } }`, key, next, next, atEdge)
	}
	scroll := func(op string) string {
		return `set -gF @sf_scroll "#{e|` + op + `:#{@sf_scroll},1}" ; wait-for -S sf-grid`
	}
	move("S-Up", "@sf_up", scroll("-"))
	move("S-Down", "@sf_down", scroll("+"))
	move("S-Left", "@sf_left", "refresh-client")
	move("S-Right", "@sf_right", "refresh-client")
	w("# a click between boxes does nothing, and tiles can't be dragged about")
	w(`bind -n MouseDown1Pane if -F -t = "#{||:#{pane_floating_flag},#{!=:#{@sf_boxes},1}}" { select-pane -t = ; send-keys -M }`)
	w(`unbind -n MouseDrag1Border`)
	return b.String()
}
