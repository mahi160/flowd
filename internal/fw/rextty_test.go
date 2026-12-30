package fw

import (
	"errors"
	"testing"
)

func TestLatestInput(t *testing.T) {
	ttys := map[string]rexTTY{
		"block:old":    {label: "docs", tty: "/dev/pts/1"},
		"block:recent": {label: "fix-login", tty: "/dev/pts/2"},
		"block:tmux":   {label: "wrapper", tty: "/dev/pts/3"},
		"block:gone":   {label: "closed", tty: "/dev/pts/4"},
	}
	idle := map[string]int{"/dev/pts/1": 90, "/dev/pts/2": 30, "/dev/pts/3": 5, "/dev/pts/4": 1}
	process := func(_, block string) (rexProcess, error) {
		var r rexProcess
		if block == "block:gone" {
			return r, errors.New("block closed")
		}
		name := "nvim"
		if block == "block:tmux" {
			name = "tmux"
		}
		r.Foreground = &struct {
			PID   int    `json:"pid"`
			Name  string `json:"name"`
			Argv0 string `json:"argv0"`
			Cwd   string `json:"cwd"`
		}{Name: name, Cwd: "/repo"}
		return r, nil
	}
	idleSec := func(tty string) (int, error) { return idle[tty], nil }

	p, secs := latestInput(ttys, 120, idleSec, process)
	if p == nil || p.PaneID != "block:recent" || p.Session != "fix-login" || secs != 30 {
		t.Errorf("got %+v idle %d, want block:recent: tmux and closed panes are skipped", p, secs)
	}
	if p, _ := latestInput(ttys, 10, idleSec, process); p != nil {
		t.Errorf("nothing typed within the limit, got %+v", p)
	}
}
