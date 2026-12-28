package fw

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func findChrome() string {
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser",
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// The committed dashboard artifact is embedded as is, so a stale or broken build
// ships silently. Load it in a real browser and require the app to mount.
func TestDashboardArtifactRenders(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chrome found in CI")
		}
		t.Skip("no Chrome found")
	}
	initPlatform("test")
	now := time.Now()
	block := Block{StartTS: now.Add(-time.Hour), EndTS: now, Repo: "demo", FocusedMin: 30,
		ByProject: map[string]int{"demo": 30}, ByTool: map[string]int{"nvim": 30}}
	blocks := map[string][]Block{}
	for _, period := range []string{"today", "week", "month", "year", "all"} {
		blocks[period] = []Block{block}
	}
	dir := t.TempDir()
	html := filepath.Join(dir, "dashboard.html")
	if err := RenderDashboard(buildDashPayload("today", blocks, nil, 1), html); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--no-sandbox",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--virtual-time-budget=3000",
		"--dump-dom", "file://"+html)
	cmd.WaitDelay = time.Second
	// Headless Chrome may linger after printing the DOM, so judge the output, not the exit.
	out, err := cmd.Output()
	dom := string(out)
	if !strings.Contains(dom, `<div id="app">`) {
		t.Fatalf("chrome did not dump the page: %v", err)
	}
	if strings.Contains(dom, `<div id="app"></div>`) {
		t.Fatal("dashboard did not render; rebuild it with `make dashboard` and check the browser console")
	}
}
