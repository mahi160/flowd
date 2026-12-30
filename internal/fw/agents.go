package fw

// Agent time (Rex, macOS). Coding agents report working / blocked / done to
// Rex (OSC 7501). One `rex events --all` stream keeps their state, and the
// tracker samples it every tick, including panes nobody is looking at.

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os/exec"
	"runtime"
	"slices"
	"sync"
	"time"
)

const (
	// waitLimit stops an abandoned agent from counting as waiting all day.
	waitLimit    = 30 * time.Minute
	agentsRetry  = 10 * time.Second
	stateWorking = "working"
)

// statePriority orders a pane's records into one state. blocked beats working:
// pi's own root record stays "working" while its extension reports a question.
var statePriority = []string{"blocked", stateWorking, "error", "done", "idle"}

type agentPane struct {
	session string
	cwd     string
	records map[string]string // record id → state
	state   string
	since   time.Time
	seen    bool // the user has looked at the pane since state last changed
}

type agentWatcher struct {
	mu     sync.Mutex
	labels map[string]string // session id → label
	panes  map[string]*agentPane
}

func newAgentWatcher() *agentWatcher {
	return &agentWatcher{labels: map[string]string{}, panes: map[string]*agentPane{}}
}

type agentRecord struct {
	ID    string `json:"id"`
	State string `json:"state"`
	App   string `json:"effective_app"`
}

// rexEvent is the envelope of one `rex events --json` line. Session events wrap
// an inner event, and block events wrap one more.
type rexEvent struct {
	Type    string `json:"type"`
	Payload struct {
		SessionID string `json:"session_id"`
		Session   struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"session"`
		Event struct {
			Type    string `json:"type"`
			Payload struct {
				BlockID string `json:"block_id"`
				Label   string `json:"label"`
				Name    string `json:"name"`
				Payload struct {
					ID     string      `json:"id"`
					IDs    []string    `json:"ids"`
					Record agentRecord `json:"record"`
				} `json:"payload"`
			} `json:"payload"`
		} `json:"event"`
	} `json:"payload"`
}

// apply updates the watcher from one event line. It returns the pane and
// session ids when the event revealed a new agent pane, else "".
func (w *agentWatcher) apply(line []byte, now time.Time) (block, session string) {
	var e rexEvent
	if json.Unmarshal(line, &e) != nil {
		return "", ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	switch e.Type {
	case "session_created":
		w.labels[e.Payload.Session.SessionID] = e.Payload.Session.Label
	case "session_destroyed":
		for id, p := range w.panes {
			if p.session == e.Payload.SessionID {
				delete(w.panes, id)
			}
		}
	case "session_event":
		sid, ev := e.Payload.SessionID, e.Payload.Event
		id := ev.Payload.BlockID
		switch {
		case ev.Type == "session_label_changed":
			w.labels[sid] = ev.Payload.Label
		case ev.Type == "block_closed":
			delete(w.panes, id)
		case ev.Payload.Name == "program_status_changed":
			if w.setRecord(sid, id, ev.Payload.Payload.Record, ev.Payload.Payload.ID, now) {
				return id, sid
			}
		case ev.Payload.Name == "program_status_removed":
			w.removeRecords(id, ev.Payload.Payload.IDs, now)
		}
	}
	return "", ""
}

// setRecord stores an AI agent's report and says whether its pane is new.
// Callers hold w.mu.
func (w *agentWatcher) setRecord(session, block string, r agentRecord, id string, now time.Time) bool {
	if !aiCLIArgv[r.App] && r.App != "claude-code" {
		return false // builds and other programs report status too
	}
	p, known := w.panes[block]
	if !known {
		p = &agentPane{records: map[string]string{}}
		w.panes[block] = p
	}
	p.session = session
	p.records[id] = r.State
	p.update(now)
	return !known
}

func (w *agentWatcher) removeRecords(block string, ids []string, now time.Time) {
	p, ok := w.panes[block]
	if !ok {
		return
	}
	for _, id := range ids {
		delete(p.records, id)
	}
	if len(p.records) == 0 {
		delete(w.panes, block)
		return
	}
	p.update(now)
}

// update derives the pane state from its records.
func (p *agentPane) update(now time.Time) {
	best := len(statePriority) - 1
	for _, s := range p.records {
		if i := slices.Index(statePriority, s); i >= 0 && i < best {
			best = i
		}
	}
	if s := statePriority[best]; s != p.state {
		slog.Debug("agent state", "session", p.session, "state", s)
		p.state, p.since, p.seen = s, now, false
	}
}

// sample returns the session label of every agent that is working, and of every
// agent waiting on the user: stopped, not looked at yet, while they're present.
// focused is the pane in front of the user, "" if none.
func (w *agentWatcher) sample(focused string, present bool, watched func(cwd string) bool, now time.Time) (working, waiting []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, p := range w.panes {
		if present && id == focused {
			p.seen = true
		}
		if !watched(p.cwd) {
			continue
		}
		switch p.state {
		case stateWorking:
			working = append(working, w.labels[p.session])
		case "blocked", "done", "error":
			if present && !p.seen && now.Sub(p.since) < waitLimit {
				waiting = append(waiting, w.labels[p.session])
			}
		}
	}
	return working, waiting
}

// run follows the Rex server until ctx ends, reconnecting when it goes away.
// needCwd asks for each agent's directory, for watch_dirs filtering.
func (w *agentWatcher) run(ctx context.Context, needCwd bool) {
	if runtime.GOOS != "darwin" {
		return
	}
	for {
		if err := w.follow(ctx, needCwd); err != nil {
			slog.Debug("rex events", "err", err)
		}
		w.mu.Lock()
		clear(w.panes)
		w.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(agentsRetry):
		}
	}
}

func (w *agentWatcher) follow(ctx context.Context, needCwd bool) error {
	cmd := exec.CommandContext(ctx, rexBinary(), "--autostart=false", "events", "--all", "--json")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Events that arrive during the snapshot wait in the pipe, then apply on top.
	w.snapshot(needCwd)

	// ReadBytes, not Scanner: events can carry long titles or clipboard text.
	r := bufio.NewReader(out)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			waitErr := cmd.Wait()
			if err == io.EOF {
				return waitErr
			}
			return err
		}
		if block, session := w.apply(line, time.Now()); block != "" && needCwd {
			w.fetchCwd(session, block)
		}
	}
}

// snapshot loads the agents that were already running. Their history is
// unknown, so stopped ones don't count as waiting.
func (w *agentWatcher) snapshot(needCwd bool) {
	var ls struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
		} `json:"sessions"`
	}
	if err := rexJSON(&ls, "ls", "--json"); err != nil {
		slog.Debug("rex ls", "err", err)
		return
	}
	for _, s := range ls.Sessions {
		w.mu.Lock()
		w.labels[s.SessionID] = s.Label
		w.mu.Unlock()

		var blocks struct {
			Blocks []struct {
				BlockID string `json:"block_id"`
				Creator string `json:"creator_name"`
			} `json:"blocks"`
		}
		if err := rexJSON(&blocks, "block", "ls", "-s", s.SessionID, "--json"); err != nil {
			slog.Debug("rex block ls", "err", err)
			continue
		}
		for _, b := range blocks.Blocks {
			if b.Creator != "com.superlogical.terminal" {
				continue
			}
			var status struct {
				Records []agentRecord `json:"records"`
			}
			if err := rexJSON(&status, "block", "call", "-s", s.SessionID, "-b", b.BlockID, "program_status"); err != nil {
				slog.Debug("rex program_status", "err", err)
				continue
			}
			w.mu.Lock()
			isNew := false
			for _, r := range status.Records {
				isNew = w.setRecord(s.SessionID, b.BlockID, r, r.ID, time.Now()) || isNew
			}
			if p := w.panes[b.BlockID]; p != nil {
				p.seen = true
			}
			w.mu.Unlock()
			if isNew && needCwd {
				w.fetchCwd(s.SessionID, b.BlockID)
			}
		}
	}
}

func (w *agentWatcher) fetchCwd(session, block string) {
	var proc rexProcess
	if err := rexJSON(&proc, "block", "call", "-s", session, "-b", block, "process"); err != nil {
		slog.Debug("rex agent cwd", "err", err)
		return
	}
	if proc.Foreground == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.panes[block]; p != nil {
		p.cwd = proc.Foreground.Cwd
	}
}
