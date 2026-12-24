package tmux

import "strings"

// BaseConf is the terminal setup every starfield tmux server shares.
func BaseConf() string {
	var b strings.Builder
	w := func(s string) { b.WriteString(s + "\n") }
	w(`set -g default-terminal "tmux-256color"`)
	w(`set -as terminal-features ",xterm-ghostty:RGB:extkeys,xterm-256color:RGB"`)
	w("# extended keys so shift+enter reaches Claude")
	w("set -s extended-keys on")
	w(`set -as terminal-features 'xterm*:extkeys'`)
	w("set -s escape-time 0")
	w("set -g history-limit 100000")
	w("set -g mouse on")
	w("set -s set-clipboard on")
	w("set -g allow-passthrough on")
	w("set -g focus-events on")
	w("# no prefix, so C-b reaches Claude")
	w("set -g prefix None")
	w("unbind C-b")
	return b.String()
}

// copyTables are the key tables of a pane that is scrolled back (which one
// depends on $EDITOR). Their own bindings win over the root table's, and the
// emacs one has C-a, so every starfield key is bound in them as well.
var copyTables = []string{"copy-mode", "copy-mode-vi"}

// Bind returns the config lines that make key run command, whether or not
// the pane is scrolled back.
func Bind(key, command string) string {
	out := "bind -n " + key + " " + command + "\n"
	for _, table := range copyTables {
		out += "bind -T " + table + " " + key + " " + command + "\n"
	}
	return out
}

// gridMarker is the session option the grid key leaves for TakeGrid.
const gridMarker = "@sf_next"

// gridBinding is what the grid key runs in an attached session: leave a
// marker on that session and detach, so starfield knows to open the grid.
var gridBinding = []string{"set-option", gridMarker, "grid", `\;`, "detach-client"}

// statusRight shows the keys at the right of the status bar.
func statusRight(detachKey, gridKey string) string {
	keys := detachKey + " ⏎ home "
	if gridKey != "" {
		keys = gridKey + " grid · " + keys
	}
	return "#[fg=#565f89] " + keys
}

// RenderConf returns the private tmux config: Ghostty-friendly terminal
// features, no prefix key, root-table keys to detach and to open the session
// grid (unless gridKey is ""), and a themed status bar.
func RenderConf(detachKey, gridKey string) string {
	var b strings.Builder
	w := func(s string) { b.WriteString(s + "\n") }
	w("# starfield private tmux config (generated; edits are overwritten)")
	b.WriteString(BaseConf())
	b.WriteString(Bind(detachKey, "detach-client"))
	if gridKey != "" {
		b.WriteString(Bind(gridKey, strings.Join(gridBinding, " ")))
	}
	w("# status bar")
	w("set -g status on")
	w("set -g status-position bottom")
	w("set -g status-interval 5")
	w(`set -g status-style "bg=#1a1b26,fg=#a9b1d6"`)
	w(`set -g status-left-length 80`)
	w(`set -g status-left "#[fg=#d97757,bold] ✦ starfield #[fg=#565f89,nobold]│#[fg=#a9b1d6] #{b:@sf_dir} "`)
	w(`set -g status-right "` + statusRight(detachKey, gridKey) + `"`)
	w(`set -g window-status-format ""`)
	w(`set -g window-status-current-format ""`)
	return b.String()
}
