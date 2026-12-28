package fw

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/mahi160/flowd/internal/ai_sessions"
)

// summaryInput is what the per-block summary sees: the block's numbers plus
// what was worked on. Only the model's answer is written to the journal.
func summaryInput(cfg *Config, b *Block) string {
	var sb strings.Builder
	sb.WriteString(b.Summary)
	list := func(heading string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&sb, "\n%s:\n- %s\n", heading, strings.Join(items, "\n- "))
	}
	list("Commits", b.Commits[:min(len(b.Commits), 20)])
	if dir := cfg.AISessionPaths["pi"]; dir != "" {
		list("AI session titles", ai_sessions.PiTitles(dir, b.StartTS, b.EndTS, cfg.AIPrompt, 8))
	}
	return sb.String()
}

// RunAI runs `sh -c <command>` with `prompt + "\n\n---\n\n" + body` on stdin
// and returns trimmed stdout. The 60s timeout protects the daemon from
// hanging AI commands.
//
// Examples of `command`:
//
//	claude --print
//	codex exec --model gpt-4o
//	llm -m claude-3-5-sonnet
//	pi chat
//	opencode run
func RunAI(ctx context.Context, command, prompt, body string) (string, error) {
	if command == "" {
		return "", nil
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, "sh", "-c", command)
	input := body
	if prompt != "" {
		input = prompt + "\n\n---\n\n" + body
	}
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ai %q: %w", command, err)
	}
	return strings.TrimSpace(string(out)), nil
}
