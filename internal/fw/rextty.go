package fw

// Rex on Linux, where the server has no screen to ask. The pane in use is the
// one with the latest input: the kernel stamps a terminal's access time when a
// program reads from it, at most 8 s late. See docs/adr/0004-rex-focus.md.

import (
	"cmp"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strings"
	"time"
)

// rexListEvery is how often the pane list is reread. Between those, a tick only
// stats the terminals and asks Rex about the pane in use.
const rexListEvery = 30 * time.Second

type rexTTY struct {
	session, label, tty string
}

type rexTTYs struct {
	listed time.Time
	ttys   map[string]rexTTY // block id
}

// pane returns the Rex pane last typed in and the seconds since, or nil when
// none was used within limit seconds (0: no limit).
func (r *rexTTYs) pane(limit int) (*Pane, int) {
	if time.Since(r.listed) >= rexListEvery {
		r.refresh()
	}
	return latestInput(r.ttys, limit, ttyIdleSec, rexProcessOf)
}

func (r *rexTTYs) refresh() {
	r.listed = time.Now()
	blocks, err := rexTerminals()
	if err != nil {
		slog.Debug("rex panes", "err", err)
	}
	next := map[string]rexTTY{}
	for _, b := range blocks {
		tty := r.ttys[b.block].tty // a block keeps its terminal for life
		if tty == "" {
			if proc, err := rexProcessOf(b.session, b.block); err == nil && proc.Foreground != nil {
				tty = ttyOf(proc.Foreground.PID)
			}
		}
		if tty != "" {
			next[b.block] = rexTTY{session: b.session, label: b.label, tty: tty}
		}
	}
	r.ttys = next
}

// latestInput picks the pane with the smallest idle time. Panes running tmux
// are skipped: tmux tracks those itself.
func latestInput(
	ttys map[string]rexTTY,
	limit int,
	idleSec func(tty string) (int, error),
	process func(session, block string) (rexProcess, error),
) (*Pane, int) {
	if limit <= 0 {
		limit = math.MaxInt
	}
	type used struct {
		block string
		idle  int
	}
	var recent []used
	for block, t := range ttys {
		if idle, err := idleSec(t.tty); err == nil && idle < limit {
			recent = append(recent, used{block, idle})
		}
	}
	slices.SortFunc(recent, func(a, b used) int {
		return cmp.Or(cmp.Compare(a.idle, b.idle), cmp.Compare(a.block, b.block))
	})
	for _, u := range recent {
		t := ttys[u.block]
		proc, err := process(t.session, u.block)
		if err != nil {
			slog.Debug("rex pane", "err", err)
			continue
		}
		p := &Pane{Session: t.label, PaneID: u.block}
		if err := proc.fill(p); err != nil || p.Command == "tmux" {
			continue
		}
		return p, u.idle
	}
	return nil, 0
}

func rexProcessOf(session, block string) (rexProcess, error) {
	var proc rexProcess
	err := rexJSON(&proc, "block", "call", "-s", session, "-b", block, "process")
	return proc, err
}

// ttyOf returns the terminal of a process, "" if unknown. Any of the standard
// streams will do, since some may be redirected.
func ttyOf(pid int) string {
	for fd := range 3 {
		path, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%d", pid, fd))
		if err == nil && strings.HasPrefix(path, "/dev/pts/") {
			return path
		}
	}
	return ""
}
