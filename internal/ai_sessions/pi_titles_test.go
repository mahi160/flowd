package ai_sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPiTitles(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(-time.Hour).UTC()
	in, before := start.Add(time.Minute), start.Add(-time.Minute)
	write := func(file string, entries ...map[string]any) {
		t.Helper()
		var lines []string
		for _, e := range entries {
			line, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, string(line))
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	session := map[string]any{"type": "session", "cwd": "/work/demo"}
	user := func(at time.Time, content any) map[string]any {
		return map[string]any{"type": "message", "timestamp": at.Format(time.RFC3339Nano),
			"message": map[string]any{"role": "user", "content": content}}
	}
	blocks := []map[string]any{{"type": "text", "text": "\nfix the login bug\nwith this private detail"}}

	write("unnamed.jsonl", session, user(in, blocks))
	write("named.jsonl", session, user(in, "ignored"), map[string]any{"type": "session_info", "name": "Release notes"})
	write("skill.jsonl", session, user(in, "<skill name=\"x\">\n# Skill body\n</skill>\n\nreview the diff"))
	write("long.jsonl", session, user(in, strings.Repeat("é", 150)))
	write("outside.jsonl", session, user(before, "yesterday's work"))
	write("summarizer.jsonl", session, user(in, "Summarize this.\n\n---\n\nstats"))

	got := PiTitles(dir, start, time.Now(), "Summarize this.", 10)
	want := []string{"demo: Release notes", "demo: fix the login bug", "demo: review the diff", "demo: " + strings.Repeat("é", 100)}
	if !slices.Equal(got, want) {
		t.Fatalf("titles = %q, want %q", got, want)
	}
	if got := PiTitles(dir, start, time.Now(), "", 2); len(got) != 2 {
		t.Fatalf("max ignored: %q", got)
	}
}
