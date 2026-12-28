package ai_sessions

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const titleLength = 100

type piTitleEntry struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	Name      string `json:"name"`
	Message   *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// PiTitles returns "project: title" for the pi sessions under dir that had a
// message in [start, end), sorted, at most max. The title is the session name,
// otherwise the first line of the first prompt. Sessions whose first prompt
// starts with skipPrefix are left out: those are the summarizer's own runs.
func PiTitles(dir string, start, end time.Time, skipPrefix string, max int) []string {
	seen := map[string]bool{}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil // skip inaccessible paths
		}
		// Transcripts are append-only: one untouched since start has nothing new.
		if info, err := d.Info(); err != nil || info.ModTime().Before(start) {
			return nil
		}
		if title := piTitle(path, start, end, skipPrefix); title != "" {
			seen[title] = true
		}
		return nil
	})
	titles := make([]string, 0, len(seen))
	for title := range seen {
		titles = append(titles, title)
	}
	sort.Strings(titles)
	return titles[:min(len(titles), max)]
}

func piTitle(path string, start, end time.Time, skipPrefix string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()

	var project, name, prompt string
	active := false
	reader := bufio.NewReader(file)
	for {
		line, readErr := reader.ReadBytes('\n')
		var e piTitleEntry
		if json.Unmarshal(line, &e) == nil {
			switch {
			case e.Type == "session":
				project = filepath.Base(e.Cwd)
			case e.Type == "session_info":
				name = e.Name
			case e.Type == "message" && e.Message != nil:
				if ts, err := time.Parse(time.RFC3339, e.Timestamp); err == nil && !ts.Before(start) && ts.Before(end) {
					active = true
				}
				if prompt == "" && e.Message.Role == "user" {
					prompt = messageText(e.Message.Content)
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	if !active || (skipPrefix != "" && strings.HasPrefix(prompt, skipPrefix)) {
		return ""
	}
	title := name
	if title == "" {
		title = firstLine(prompt)
	}
	if title == "" {
		return ""
	}
	if runes := []rune(title); len(runes) > titleLength {
		title = string(runes[:titleLength])
	}
	return project + ": " + title
}

// messageText reads pi message content: a string or a list of typed blocks.
func messageText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// firstLine is the first non-empty line the user typed, past any expanded skill.
func firstLine(prompt string) string {
	if strings.HasPrefix(prompt, "<skill ") {
		if i := strings.LastIndex(prompt, "</skill>"); i >= 0 {
			prompt = prompt[i+len("</skill>"):]
		}
	}
	line, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	return strings.TrimSpace(line)
}
