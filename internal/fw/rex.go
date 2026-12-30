package fw

// Rex support. Unlike tmux, Rex reports no last-input time and no visible
// session. On macOS both come from the system; Linux is in rextty.go. See
// docs/adr/0004-rex-focus.md.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	rexBundleID = "com.superlogical.rex"
	rexTimeout  = 5 * time.Second
)

type rexView struct {
	Label          string `json:"label"`
	ActiveWindowID string `json:"active_window_id"`
	Windows        []struct {
		WindowID       string `json:"window_id"`
		Label          string `json:"label"`
		FocusedBlockID string `json:"focused_block_id"`
	} `json:"windows"`
}

type rexProcess struct {
	Foreground *struct {
		PID   int    `json:"pid"`
		Name  string `json:"name"`
		Argv0 string `json:"argv0"`
		Cwd   string `json:"cwd"`
	} `json:"foreground"`
}

type rexBlock struct {
	session, label, block string
}

// rexTerminals lists every terminal pane of the local Rex server.
func rexTerminals() ([]rexBlock, error) {
	var ls struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"sessions"`
	}
	if err := rexJSON(&ls, "ls", "--json"); err != nil {
		return nil, err
	}
	var out []rexBlock
	for _, s := range ls.Sessions {
		var blocks struct {
			Blocks []struct {
				BlockID string `json:"block_id"`
				Creator string `json:"creator_name"`
			} `json:"blocks"`
		}
		if err := rexJSON(&blocks, "block", "ls", "-s", s.SessionID, "--json"); err != nil {
			slog.Debug("rex block ls", "err", err) // the session may have just closed
			continue
		}
		for _, b := range blocks.Blocks {
			if b.Creator == "com.superlogical.terminal" {
				out = append(out, rexBlock{session: s.SessionID, label: s.Label, block: b.BlockID})
			}
		}
	}
	return out, nil
}

// RexFrontmost reports whether Rex.app is the frontmost macOS application.
func RexFrontmost() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	asn, err := exec.Command("lsappinfo", "front").Output()
	if err != nil {
		return false
	}
	info, err := exec.Command("lsappinfo", "info", strings.TrimSpace(string(asn))).Output()
	return err == nil && strings.Contains(string(info), `bundleID="`+rexBundleID+`"`)
}

// RexPane returns the focused pane of the session Rex.app is showing, and the
// seconds since the last keyboard or mouse input.
func RexPane() (*Pane, int, error) {
	session, err := rexVisibleSession()
	if err != nil {
		return nil, 0, fmt.Errorf("rex visible session: %w", err)
	}
	var view rexView
	if err := rexJSON(&view, "session", "inspect", session, "--json"); err != nil {
		return nil, 0, err
	}
	p, err := view.focusedPane()
	if err != nil {
		return nil, 0, err
	}
	var proc rexProcess
	if err := rexJSON(&proc, "block", "call", "-s", session, "-b", p.PaneID, "process"); err != nil {
		return nil, 0, err
	}
	if err := proc.fill(p); err != nil {
		return nil, 0, err
	}
	idle, err := systemIdleSec()
	if err != nil {
		return nil, 0, err
	}
	return p, idle, nil
}

func (v rexView) focusedPane() (*Pane, error) {
	for i, w := range v.Windows {
		if w.WindowID == v.ActiveWindowID && w.FocusedBlockID != "" {
			return &Pane{
				Session: v.Label, Window: w.Label,
				Pane: strconv.Itoa(i + 1), PaneID: w.FocusedBlockID,
			}, nil
		}
	}
	return nil, fmt.Errorf("rex session %q has no focused pane", v.Label)
}

// fill sets the command, PID and cwd from the pane's foreground process.
// argv0 names the tool even when an interpreter runs it: pi is "node" by name.
func (r rexProcess) fill(p *Pane) error {
	f := r.Foreground
	if f == nil {
		return fmt.Errorf("rex pane %s has no foreground process", p.PaneID)
	}
	cmd := f.Name
	if argv := strings.Fields(f.Argv0); len(argv) > 0 {
		// Login shells report argv0 as "-zsh".
		cmd = strings.TrimPrefix(filepath.Base(argv[0]), "-")
	}
	p.Command, p.PanePID, p.Cwd = cmd, f.PID, f.Cwd
	return nil
}

// rexBinary falls back to the app's bundled CLI, for daemons started with a
// minimal PATH.
func rexBinary() string {
	if path, err := exec.LookPath("rex"); err == nil {
		return path
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/Application Support/com.superlogical.rex/RexServer/Versions/Current/Rex Server.app/Contents/MacOS/rex")
}

// rexJSON runs a read-only rex command. It never starts a Rex server.
func rexJSON(into any, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), rexTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, rexBinary(), append([]string{"--autostart=false"}, args...)...).Output()
	if err != nil {
		return fmt.Errorf("rex %s %s: %w", args[0], args[1], err)
	}
	return json.Unmarshal(out, into)
}

// rexVisibleSession reads the session Rex.app last focused from its preferences.
func rexVisibleSession() (string, error) {
	plist, err := exec.Command("defaults", "export", rexBundleID, "-").Output()
	if err != nil {
		return "", err
	}
	extract := exec.Command("plutil", "-extract", `Workspace\.lastFocusedSession`, "raw", "-o", "-", "-")
	extract.Stdin = bytes.NewReader(plist)
	out, err := extract.Output()
	if err != nil {
		return "", err
	}
	return parseFocusedSession(string(out))
}

func parseFocusedSession(b64 string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", err
	}
	var v struct {
		SessionID string `json:"sessionID"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return "", err
	}
	if !strings.HasPrefix(v.SessionID, "session:") {
		return "", fmt.Errorf("unexpected session id %q", v.SessionID)
	}
	return v.SessionID, nil
}

var hidIdleRe = regexp.MustCompile(`"HIDIdleTime" = (\d+)`)

// systemIdleSec returns the seconds since the last macOS input event.
func systemIdleSec() (int, error) {
	out, err := exec.Command("ioreg", "-c", "IOHIDSystem", "-d", "4").Output()
	if err != nil {
		return 0, err
	}
	return parseHIDIdle(string(out))
}

func parseHIDIdle(out string) (int, error) {
	m := hidIdleRe.FindStringSubmatch(out)
	if m == nil {
		return 0, fmt.Errorf("HIDIdleTime not found in ioreg output")
	}
	ns, err := strconv.ParseInt(m[1], 10, 64)
	return int(ns / 1e9), err
}
