// Package grid shows every active session side by side ("mission control"):
// a second, short-lived tmux server whose panes each attach to a session on
// the starfield server.
package grid

import (
	"fmt"

	"github.com/stardust1420/starfield/internal/sessions"
)

// MaxTiles is how many sessions show at once, in rows of columns.
const (
	MaxTiles = 4
	columns  = 2
)

// Active is the sessions that are alive, in the order given.
func Active(ss []sessions.Session) []sessions.Session {
	var out []sessions.Session
	for _, s := range ss {
		if s.State != sessions.Stopped {
			out = append(out, s)
		}
	}
	return out
}

// Key identifies a tile's session. A managed one goes by its tmux name,
// since /clear changes the Claude id under it.
func Key(s sessions.Session) string {
	if s.TmuxName != "" {
		return s.TmuxName
	}
	return "ext:" + s.ID
}

// Board is the ordered list of sessions and the part of it on screen.
type Board struct {
	list []sessions.Session
	top  int // first visible row
}

// Update takes the latest sessions. Known ones keep their place, so tiles
// don't move under the user; new ones go last and missing ones drop out.
func (b *Board) Update(active []sessions.Session) {
	latest := make(map[string]sessions.Session, len(active))
	for _, s := range active {
		latest[Key(s)] = s
	}
	next := make([]sessions.Session, 0, len(active))
	for _, old := range b.list {
		if s, ok := latest[Key(old)]; ok {
			next = append(next, s)
			delete(latest, Key(old))
		}
	}
	for _, s := range active {
		if _, ok := latest[Key(s)]; ok {
			next = append(next, s)
			delete(latest, Key(s))
		}
	}
	b.list = next
	b.Scroll(0)
}

// Scroll moves by rows, within the list, and reports whether it moved.
func (b *Board) Scroll(rows int) bool {
	last := (len(b.list)+columns-1)/columns - MaxTiles/columns
	was := b.top
	b.top = max(0, min(b.top+rows, last))
	return b.top != was
}

// Visible is the sessions on screen.
func (b *Board) Visible() []sessions.Session {
	from := min(b.top*columns, len(b.list))
	return b.list[from:min(from+MaxTiles, len(b.list))]
}

// Reveal scrolls as little as needed to show the session with this key and
// returns its index in Visible, 0 if there is no such session.
func (b *Board) Reveal(key string) int {
	for i, s := range b.list {
		if Key(s) != key {
			continue
		}
		row := i / columns
		if row < b.top {
			b.Scroll(row - b.top)
		} else if bottom := b.top + MaxTiles/columns - 1; row > bottom {
			b.Scroll(row - bottom)
		}
		return i - b.top*columns
	}
	return 0
}

// Position is "3–6 of 7 ↑↓", the arrows showing where there is more.
func (b *Board) Position() string {
	from, n := b.top*columns, len(b.Visible())
	pos := fmt.Sprintf("%d–%d of %d", from+1, from+n, len(b.list))
	arrows := ""
	if from > 0 {
		arrows += "↑"
	}
	if from+n < len(b.list) {
		arrows += "↓"
	}
	if arrows != "" {
		pos += " " + arrows
	}
	return pos
}
