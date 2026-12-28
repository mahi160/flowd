package fw

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadConfigExpandsAISessionPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "config.yaml")
	if err := os.WriteFile(path, []byte("ai_session_paths:\n  pi: ~/.pi/agent/sessions\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.AISessionPaths["pi"], filepath.Join(home, ".pi/agent/sessions"); got != want {
		t.Fatalf("pi path = %q, want %q", got, want)
	}
}

// Only the user's own work authored inside the block counts: a pull brings in
// other people's commits and a rebase re-dates old ones.
func TestOwnCommitsSkipsOthersMergesAndRebasedWork(t *testing.T) {
	repo := t.TempDir()
	start := time.Now().Add(-time.Hour).Truncate(time.Second)
	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), append([]string{"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}, env...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(file, email string, authored time.Time) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, file), []byte("a\nb\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		run(nil, "add", file)
		run([]string{"GIT_AUTHOR_EMAIL=" + email, "GIT_AUTHOR_DATE=" + authored.Format(time.RFC3339)}, "commit", "-qm", file)
	}
	run(nil, "init", "-qb", "main")
	run(nil, "config", "user.email", "me@example.invalid")
	run(nil, "config", "user.name", "me")

	commit("base", "me@example.invalid", start.Add(-48*time.Hour))
	run(nil, "checkout", "-qb", "side")
	commit("theirs", "them@example.invalid", start.Add(time.Minute))
	run(nil, "checkout", "-q", "main")
	commit("rebased", "me@example.invalid", start.Add(-24*time.Hour)) // committed now, written yesterday
	commit("mine", "me@example.invalid", start.Add(2*time.Minute))
	run(nil, "merge", "-q", "--no-ff", "-m", "merge side", "side")

	got := OwnCommits(repo, start, time.Now().Add(time.Minute))
	if len(got) != 1 || got[0].Subject != "mine" {
		t.Fatalf("commits = %+v, want only %q", got, "mine")
	}
	if got[0].Files["mine"] != (FileStat{Added: 2}) || len(got[0].Files) != 1 {
		t.Fatalf("files = %+v", got[0].Files)
	}
}
