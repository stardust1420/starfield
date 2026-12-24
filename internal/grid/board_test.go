package grid

import (
	"strings"
	"testing"

	"github.com/stardust1420/starfield/internal/sessions"
)

// running builds one managed session per letter of ids.
func running(ids string) []sessions.Session {
	var out []sessions.Session
	for _, r := range ids {
		id := string(r)
		out = append(out, sessions.Session{ID: id, TmuxName: "sf-" + id, State: sessions.Running})
	}
	return out
}

func ids(ss []sessions.Session) string {
	var b strings.Builder
	for _, s := range ss {
		b.WriteString(s.ID)
	}
	return b.String()
}

func checkBoard(t *testing.T, b *Board, visible, position string) {
	t.Helper()
	if got := ids(b.Visible()); got != visible {
		t.Errorf("visible = %q; want %q", got, visible)
	}
	if got := b.Position(); got != position {
		t.Errorf("position = %q; want %q", got, position)
	}
}

func TestBoardScrollsByRow(t *testing.T) {
	var b Board
	b.Update(running("abcdefg"))
	checkBoard(t, &b, "abcd", "1–4 of 7 ↓")
	for _, step := range []struct {
		rows              int
		moved             bool
		visible, position string
	}{
		{1, true, "cdef", "3–6 of 7 ↑↓"},
		{1, true, "efg", "5–7 of 7 ↑"},
		{1, false, "efg", "5–7 of 7 ↑"},
		{-9, true, "abcd", "1–4 of 7 ↓"},
	} {
		if got := b.Scroll(step.rows); got != step.moved {
			t.Errorf("Scroll(%d) = %v", step.rows, got)
		}
		checkBoard(t, &b, step.visible, step.position)
	}
}

func TestBoardKeepsOrder(t *testing.T) {
	var b Board
	b.Update(running("abc"))
	b.Update(running("cad"))
	checkBoard(t, &b, "acd", "1–3 of 3")
}

func TestBoardClampsWhenSessionsEnd(t *testing.T) {
	var b Board
	b.Update(running("abcdefg"))
	b.Scroll(2)
	b.Update(running("abc"))
	checkBoard(t, &b, "abc", "1–3 of 3")
}

func TestBoardReveal(t *testing.T) {
	var b Board
	b.Update(running("abcdefg"))
	if got := b.Reveal("sf-f"); got != 3 {
		t.Errorf("Reveal(sf-f) = %d; want 3", got)
	}
	checkBoard(t, &b, "cdef", "3–6 of 7 ↑↓")
	if got := b.Reveal("nope"); got != 0 {
		t.Errorf("Reveal(nope) = %d; want 0", got)
	}
}

func TestBoardSurvivesClear(t *testing.T) {
	var b Board
	b.Update(running("ab"))
	next := running("ba")
	next[1].ID = "z" // /clear gave sf-a a new Claude id
	b.Update(next)
	checkBoard(t, &b, "zb", "1–2 of 2")
}

func TestActive(t *testing.T) {
	got := Active([]sessions.Session{
		{ID: "a", State: sessions.Running}, {ID: "b", State: sessions.Starting},
		{ID: "c", State: sessions.External}, {ID: "d", State: sessions.Stopped},
	})
	if ids(got) != "abc" {
		t.Errorf("Active = %q; want abc", ids(got))
	}
}

func TestKeyOfExternalIsItsID(t *testing.T) {
	if got := Key(sessions.Session{ID: "x", State: sessions.External}); got != "ext:x" {
		t.Errorf("Key = %q", got)
	}
}
