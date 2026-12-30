package fw

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func statusEvent(block, id, state, app string) []byte {
	return fmt.Appendf(nil, `{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"block_event","payload":{`+
		`"block_id":%q,"name":"program_status_changed","payload":{"id":%q,"record":{"id":%q,"state":%q,"effective_app":%q}}}}}}`,
		block, id, id, state, app)
}

func TestAgentWatcher(t *testing.T) {
	w := newAgentWatcher()
	now := time.Now()
	all := func(string) bool { return true }
	w.apply([]byte(`{"type":"session_created","payload":{"session":{"session_id":"session:s","label":"fix-login"}}}`), now)

	check := func(name, focused string, present bool, at time.Time, working, waiting []string) {
		t.Helper()
		gotWorking, gotWaiting := w.sample(focused, present, all, at)
		if !slices.Equal(gotWorking, working) || !slices.Equal(gotWaiting, waiting) {
			t.Errorf("%s: got working %q waiting %q, want %q %q", name, gotWorking, gotWaiting, working, waiting)
		}
	}
	label := []string{"fix-login"}

	if block, _ := w.apply(statusEvent("block:a", "", "working", "pi"), now); block != "block:a" {
		t.Errorf("new pane not reported: %q", block)
	}
	w.apply(statusEvent("block:b", "", "working", "terraform"), now)
	check("working, builds ignored", "", true, now, label, nil)

	// The root record stays working while the extension reports a question.
	w.apply(statusEvent("block:a", "pi", "blocked", "pi"), now)
	check("blocked beats working", "", true, now, nil, label)
	check("away from the machine", "", false, now, nil, nil)
	check("abandoned", "", true, now.Add(waitLimit), nil, nil)
	check("looked at", "block:a", true, now, nil, nil)
	check("stays seen", "", true, now, nil, nil)

	w.apply(statusEvent("block:a", "pi", "done", "pi"), now)
	w.apply(statusEvent("block:a", "", "done", "pi"), now)
	check("finished elsewhere", "", true, now, nil, label)

	w.apply([]byte(`{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"block_event","payload":{"block_id":"block:a","name":"program_status_removed","payload":{"ids":["","pi"]}}}}}`), now)
	check("removed", "", true, now, nil, nil)
}

func TestAgentTimeAndTasksInBlock(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "flowd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tr := NewTracker(db, 60, 120, nil)
	start := time.Now().Add(-time.Minute)
	tr.write(EvActive, "block:a", `{"session":"fix-login","command":"nvim"}`)
	tr.write(EvActive, "block:a", `{"session":"3","command":"nvim"}`)
	tr.write(EvAgents, "", `{"working":["fix-login","api"],"waiting":["docs"]}`)

	b, err := BuildBlock(context.Background(), db, start, time.Now().Add(time.Minute), 60, false)
	if err != nil {
		t.Fatal(err)
	}
	if b.FocusedMin != 2 || b.AgentMin != 2 || b.AgentWaitMin != 1 {
		t.Errorf("focus %d agents %d waiting %d", b.FocusedMin, b.AgentMin, b.AgentWaitMin)
	}
	for _, want := range []string{"**Tasks:** fix-login 1min\n", "**Agents:** 2min working, 1min waiting on you ("} {
		if !strings.Contains(b.Summary, want) {
			t.Errorf("summary lacks %q:\n%s", want, b.Summary)
		}
	}
}
