package fw

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestRexFocusedPane(t *testing.T) {
	var view rexView
	if err := json.Unmarshal([]byte(`{"label":"setup","active_window_id":"window:b","windows":[
		{"window_id":"window:a","label":"one","focused_block_id":"block:a"},
		{"window_id":"window:b","label":"two","focused_block_id":"block:b"}]}`), &view); err != nil {
		t.Fatal(err)
	}
	p, err := view.focusedPane()
	if err != nil {
		t.Fatal(err)
	}
	want := Pane{Session: "setup", Window: "two", Pane: "2", PaneID: "block:b"}
	if *p != want {
		t.Errorf("got %+v, want %+v", *p, want)
	}
	view.ActiveWindowID = "window:gone"
	if _, err := view.focusedPane(); err == nil {
		t.Error("want error without an active window")
	}
}

func TestRexProcessFill(t *testing.T) {
	cases := []struct{ name, argv0, want string }{
		{"node", "pi", "pi"},
		{"zsh", "-zsh", "zsh"},
		{"nvim", "/opt/homebrew/bin/nvim", "nvim"},
		{"ruby", "", "ruby"},
	}
	for _, c := range cases {
		var proc rexProcess
		raw, _ := json.Marshal(map[string]any{"foreground": map[string]any{
			"pid": 7, "name": c.name, "argv0": c.argv0, "cwd": "/tmp/x",
		}})
		if err := json.Unmarshal(raw, &proc); err != nil {
			t.Fatal(err)
		}
		var p Pane
		if err := proc.fill(&p); err != nil {
			t.Fatal(err)
		}
		if p.Command != c.want || p.PanePID != 7 || p.Cwd != "/tmp/x" {
			t.Errorf("argv0 %q: got %+v, want command %q", c.argv0, p, c.want)
		}
	}
	if err := (rexProcess{}).fill(&Pane{}); err == nil {
		t.Error("want error without a foreground process")
	}
}

func TestParseFocusedSession(t *testing.T) {
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) + "\n" }
	got, err := parseFocusedSession(enc(`{"sessionID":"session:abc","serverID":"x"}`))
	if err != nil || got != "session:abc" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := parseFocusedSession(enc(`{}`)); err == nil {
		t.Error("want error without a session id")
	}
}

func TestParseHIDIdle(t *testing.T) {
	got, err := parseHIDIdle(`  "HIDIdleTime" = 125900000000`)
	if err != nil || got != 125 {
		t.Errorf("got %d, %v; want 125", got, err)
	}
	if _, err := parseHIDIdle("nothing"); err == nil {
		t.Error("want error when the key is missing")
	}
}
