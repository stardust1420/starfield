// Package tmux drives starfield's private tmux server (-L starfield).
package tmux

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/stardust1420/starfield/internal/config"
)

const socketName = "starfield"

// Client runs tmux commands against the private socket.
type Client struct {
	Bin      string
	Socket   string
	ConfPath string

	// run executes tmux with args (everything after the binary). Tests
	// replace it; nil means run the real binary.
	run func(args ...string) ([]byte, error)
}

// Pane describes one managed tmux session.
type Pane struct {
	Session  string
	PanePID  int
	ClaudeID string
	Dir      string
	Created  time.Time
	Attached bool
}

// New writes the themed config to cfg.StateDir/tmux.conf and returns a Client.
func New(cfg config.Config) (*Client, error) {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		return nil, err
	}
	conf := filepath.Join(cfg.StateDir, "tmux.conf")
	if err := os.WriteFile(conf, []byte(RenderConf(cfg.DetachKey, cfg.GridKey)), 0o644); err != nil {
		return nil, err
	}
	return &Client{Bin: bin, Socket: socketName, ConfPath: conf}, nil
}

// SessionName is the tmux session name for a Claude session id.
func SessionName(claudeID string) string {
	if len(claudeID) > 8 {
		claudeID = claudeID[:8]
	}
	return "sf-" + claudeID
}

// sessionTarget matches the session named exactly name (no prefix or
// pattern match); paneTarget is its current pane. set-option takes a pane
// target in tmux 3.x ("=name" alone is refused there), and with no -w/-p it
// still sets the session option.
func sessionTarget(name string) string { return "=" + name }
func paneTarget(name string) string    { return "=" + name + ":" }

func (c *Client) base() []string {
	return []string{"-L", c.Socket, "-f", c.ConfPath}
}

func (c *Client) do(args ...string) ([]byte, error) {
	full := append(c.base(), args...)
	if c.run != nil {
		return c.run(full...)
	}
	return c.exec(full...)
}

func (c *Client) exec(args ...string) ([]byte, error) {
	cmd := exec.Command(c.Bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		// Keep stderr in the output so callers can classify the error.
		return stderr.Bytes(), err
	}
	return stdout.Bytes(), nil
}

func noServer(out []byte, err error) bool {
	s := string(out)
	if err != nil {
		s += err.Error()
	}
	return strings.Contains(s, "no server running") ||
		strings.Contains(s, "error connecting") ||
		strings.Contains(s, "No such file or directory")
}

const listFormat = "#{session_name}\t#{pane_pid}\t#{@sf_session}\t#{@sf_dir}\t#{session_created}\t#{session_attached}"

// List returns every pane on the private server; empty if none is running.
func (c *Client) List() ([]Pane, error) {
	out, err := c.do("list-panes", "-a", "-F", listFormat)
	if err != nil {
		if noServer(out, err) {
			return []Pane{}, nil
		}
		return nil, err
	}
	return parsePanes(string(out)), nil
}

func parsePanes(out string) []Pane {
	panes := []Pane{}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 6 {
			continue
		}
		pid, _ := strconv.Atoi(f[1])
		created, _ := strconv.ParseInt(f[4], 10, 64)
		attached, _ := strconv.Atoi(f[5])
		panes = append(panes, Pane{
			Session:  f[0],
			PanePID:  pid,
			ClaudeID: f[2],
			Dir:      f[3],
			Created:  time.Unix(created, 0),
			Attached: attached > 0,
		})
	}
	return panes
}

// NewSession starts a detached session running argv (exec'd directly, no
// shell) in dir and tags it with the Claude id and dir.
func (c *Client) NewSession(name, dir, claudeID string, argv []string, width, height int) error {
	args := []string{"new-session", "-d", "-s", name, "-c", dir,
		"-x", strconv.Itoa(width), "-y", strconv.Itoa(height), "--"}
	args = append(args, argv...)
	if out, err := c.do(args...); err != nil {
		return fmt.Errorf("new-session: %w: %s", err, strings.TrimSpace(string(out)))
	}
	for _, kv := range [][2]string{{"@sf_session", claudeID}, {"@sf_dir", dir}} {
		if out, err := c.do("set-option", "-t", paneTarget(name), kv[0], kv[1]); err != nil {
			_, _ = c.do("kill-session", "-t", sessionTarget(name))
			return fmt.Errorf("set-option %s: %w: %s", kv[0], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// AttachCmd returns the command that attaches to the session. TMUX is removed
// from the environment so it works when starfield itself runs inside tmux. The
// status bar is turned on first: the grid hides it, and a starfield that died
// with the grid open would have left it hidden.
func (c *Client) AttachCmd(name string) *exec.Cmd {
	cmd := exec.Command(c.Bin, append(c.base(),
		"set-option", "-t", paneTarget(name), "status", "on", ";",
		"attach-session", "-t", sessionTarget(name))...)
	env := make([]string, 0, len(os.Environ()))
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") {
			env = append(env, e)
		}
	}
	cmd.Env = env
	return cmd
}

// Run runs one tmux command and returns its trimmed output. An error carries
// what tmux printed.
func (c *Client) Run(args ...string) (string, error) {
	out, err := c.do(args...)
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", args[0], err, text)
	}
	return text, nil
}

// ApplyKeys binds the detach and grid keys on a server that is already
// running, which read its config when it started, maybe with other keys or
// under an older starfield. With no server there is nothing to do.
func (c *Client) ApplyKeys(detachKey, gridKey string) error {
	var cmds [][]string
	for _, table := range append([]string{"root"}, copyTables...) {
		cmds = append(cmds, []string{"bind-key", "-T", table, detachKey, "detach-client"})
		if gridKey != "" {
			cmds = append(cmds, append([]string{"bind-key", "-T", table, gridKey}, gridBinding...))
		}
	}
	cmds = append(cmds, []string{"set-option", "-g", "status-right", statusRight(detachKey, gridKey)})
	for _, args := range cmds {
		if out, err := c.do(args...); err != nil {
			if noServer(out, err) {
				return nil
			}
			return fmt.Errorf("%s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// TakeGrid reports whether the session was left with the grid key, and
// clears the marker.
func (c *Client) TakeGrid(name string) bool {
	out, err := c.Run("show-options", "-qv", "-t", paneTarget(name), gridMarker)
	if err != nil || out == "" {
		return false
	}
	_, _ = c.Run("set-option", "-u", "-t", paneTarget(name), gridMarker)
	return true
}

// Alive reports whether the session exists.
func (c *Client) Alive(name string) bool {
	_, err := c.do("has-session", "-t", sessionTarget(name))
	return err == nil
}

// SetStatusBar shows or hides the session's status bar.
func (c *Client) SetStatusBar(name string, on bool) error {
	value := "off"
	if on {
		value = "on"
	}
	_, err := c.Run("set-option", "-t", paneTarget(name), "status", value)
	return err
}

// TileArgv is the command that attaches to the session from inside a pane
// of the grid's own tmux server.
func (c *Client) TileArgv(name string) []string {
	argv := append([]string{"env", "-u", "TMUX", c.Bin}, c.base()...)
	return append(argv, "attach-session", "-t", sessionTarget(name))
}

// Kill ends the session.
func (c *Client) Kill(name string) error {
	if out, err := c.do("kill-session", "-t", sessionTarget(name)); err != nil {
		return fmt.Errorf("kill-session: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Capture returns the last lines of the session's pane, with escapes.
func (c *Client) Capture(name string, lines int) (string, error) {
	out, err := c.do("capture-pane", "-p", "-e", "-t", paneTarget(name), "-S", "-"+strconv.Itoa(lines))
	if err != nil {
		return "", err
	}
	return string(out), nil
}
