package tmux

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSessionName(t *testing.T) {
	if got := SessionName("0123456789abcdef"); got != "sf-01234567" {
		t.Fatalf("got %q", got)
	}
	if got := SessionName("abc"); got != "sf-abc" {
		t.Fatalf("short id: got %q", got)
	}
}

func TestParsePanes(t *testing.T) {
	out := "sf-aaaaaaaa\t123\tfull-id-1\t/a/b\t1700000000\t1\n" +
		"other\t456\t\t\t1700000100\t0\n\n"
	got := parsePanes(out)
	want := []Pane{
		{Session: "sf-aaaaaaaa", PanePID: 123, ClaudeID: "full-id-1", Dir: "/a/b", Created: time.Unix(1700000000, 0), Attached: true},
		{Session: "other", PanePID: 456, Created: time.Unix(1700000100, 0)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestRenderConfBindsDetachKey(t *testing.T) {
	conf := RenderConf("C-]", "C-a")
	for _, s := range []string{"bind -n C-] detach-client", "extended-keys on", "set -g prefix None", "unbind C-b", "#d97757", "C-] ⏎ home"} {
		if !strings.Contains(conf, s) {
			t.Errorf("conf missing %q", s)
		}
	}
}

func TestNewSessionArgv(t *testing.T) {
	var calls [][]string
	c := &Client{Bin: "tmux", Socket: "starfield", ConfPath: "/x/tmux.conf"}
	c.run = func(args ...string) ([]byte, error) {
		calls = append(calls, args)
		return nil, nil
	}
	err := c.NewSession("sf-1", "/d", "id-1", []string{"claude", "--resume", "id-1"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	pre := []string{"-L", "starfield", "-f", "/x/tmux.conf"}
	cat := func(a ...string) []string { return append(append([]string{}, pre...), a...) }
	want := [][]string{
		cat("new-session", "-d", "-s", "sf-1", "-c", "/d", "-x", "80", "-y", "24", "--", "claude", "--resume", "id-1"),
		cat("set-option", "-t", "=sf-1:", "@sf_session", "id-1"),
		cat("set-option", "-t", "=sf-1:", "@sf_dir", "/d"),
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("got %v\nwant %v", calls, want)
	}
}

func TestAttachCmdDropsTMUXEnv(t *testing.T) {
	t.Setenv("TMUX", "x")
	c := &Client{Bin: "/bin/tmux", Socket: "starfield", ConfPath: "/x/tmux.conf"}
	cmd := c.AttachCmd("sf-1")
	for _, e := range cmd.Env {
		if strings.HasPrefix(e, "TMUX=") {
			t.Fatalf("TMUX leaked: %q", e)
		}
	}
	if len(cmd.Env) == 0 {
		t.Fatal("env empty")
	}
	want := []string{"/bin/tmux", "-L", "starfield", "-f", "/x/tmux.conf", "set-option", "-t", "=sf-1:", "status", "on", ";", "attach-session", "-t", "=sf-1"}
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("got %v", cmd.Args)
	}
}

func TestKillAndCaptureTargetsAnchored(t *testing.T) {
	var calls [][]string
	c := &Client{Bin: "tmux", Socket: "starfield", ConfPath: "/x/tmux.conf"}
	c.run = func(args ...string) ([]byte, error) {
		calls = append(calls, args)
		return nil, nil
	}
	if err := c.Kill("sf-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Capture("sf-1", 10); err != nil {
		t.Fatal(err)
	}
	pre := []string{"-L", "starfield", "-f", "/x/tmux.conf"}
	cat := func(a ...string) []string { return append(append([]string{}, pre...), a...) }
	want := [][]string{
		cat("kill-session", "-t", "=sf-1"),
		cat("capture-pane", "-p", "-e", "-t", "=sf-1:", "-S", "-10"),
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("got %v\nwant %v", calls, want)
	}
}

func TestRenderConfBindsGridKey(t *testing.T) {
	conf := RenderConf("C-]", "C-a")
	for _, want := range []string{`bind -n C-a set-option @sf_next grid \; detach-client`, "C-a grid"} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf missing %q", want)
		}
	}
	for _, want := range []string{"bind -T copy-mode C-a ", "bind -T copy-mode-vi C-a ", "bind -T copy-mode C-] "} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf missing %q: the key would fail while scrolled back", want)
		}
	}
	if strings.Contains(RenderConf("C-]", ""), "@sf_next") {
		t.Error("grid key bound though it is off")
	}
}

// fakeRun is a client whose tmux calls are recorded (without the -L/-f
// prefix) and answered by reply.
func fakeRun(reply func(args []string) (string, error)) (*Client, *[]string) {
	calls := &[]string{}
	c := &Client{Bin: "tmux", Socket: "starfield", ConfPath: "/x/tmux.conf"}
	c.run = func(args ...string) ([]byte, error) {
		*calls = append(*calls, strings.Join(args[4:], " "))
		out, err := reply(args[4:])
		return []byte(out), err
	}
	return c, calls
}

func TestApplyKeys(t *testing.T) {
	c, _ := fakeRun(func([]string) (string, error) {
		return "no server running on /x", errors.New("exit status 1")
	})
	if err := c.ApplyKeys("C-]", "C-a"); err != nil {
		t.Errorf("no server: %v", err)
	}

	c, calls := fakeRun(func([]string) (string, error) { return "", nil })
	if err := c.ApplyKeys("C-q", "C-a"); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, table := range []string{"root", "copy-mode", "copy-mode-vi"} {
		want = append(want, "bind-key -T "+table+" C-q detach-client",
			"bind-key -T "+table+` C-a set-option @sf_next grid \; detach-client`)
	}
	want = append(want, "set-option -g status-right "+statusRight("C-q", "C-a"))
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls = %q", *calls)
	}

	*calls = nil
	if err := c.ApplyKeys("C-]", ""); err != nil || strings.Contains(strings.Join(*calls, " "), "@sf_next") {
		t.Errorf("grid off: %v, calls %q", err, *calls)
	}
}

func TestTakeGrid(t *testing.T) {
	marker := "grid\n"
	c, calls := fakeRun(func(args []string) (string, error) { return marker, nil })
	if !c.TakeGrid("sf-1") {
		t.Error("marker not seen")
	}
	want := []string{"show-options -qv -t =sf-1: @sf_next", "set-option -u -t =sf-1: @sf_next"}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls = %q", *calls)
	}
	marker, *calls = "", nil
	if c.TakeGrid("sf-1") || len(*calls) != 1 {
		t.Errorf("no marker: calls = %q", *calls)
	}
}

func TestTileArgv(t *testing.T) {
	c := &Client{Bin: "/bin/tmux", Socket: "starfield", ConfPath: "/x/tmux.conf"}
	want := []string{"env", "-u", "TMUX", "/bin/tmux", "-L", "starfield", "-f", "/x/tmux.conf", "attach-session", "-t", "=sf-1"}
	if got := c.TileArgv("sf-1"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestSetStatusBar(t *testing.T) {
	c, calls := fakeRun(func([]string) (string, error) { return "", nil })
	_ = c.SetStatusBar("sf-1", false)
	_ = c.SetStatusBar("sf-1", true)
	want := []string{"set-option -t =sf-1: status off", "set-option -t =sf-1: status on"}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls = %q", *calls)
	}
}
