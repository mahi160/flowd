package fw

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// parseDBTime parses the datetime formats SQLite may return. We always store
// UTC, so all formats are interpreted as UTC when no timezone is present.
func parseDBTime(s string) time.Time {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		// go-sqlite3 without _loc=UTC stores time.Time in space-separator format:
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02T15:04:05Z",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// LoadBlocks fetches full Block structs for blocks whose start_ts falls in [start, end).
func LoadBlocks(ctx context.Context, d *DB, start, end time.Time) ([]Block, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT data, start_ts, end_ts, project, repo, focused_minutes, switches, summary, ai_summary
		 FROM blocks WHERE start_ts >= ? AND start_ts < ? ORDER BY start_ts`,
		start.UTC(), end.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Block
	for rows.Next() {
		var (
			data, p, r, sum, ai string
			startStr, endStr    string
			focused, switches   int
		)
		if err := rows.Scan(&data, &startStr, &endStr, &p, &r, &focused, &switches, &sum, &ai); err != nil {
			return nil, err
		}
		var b Block
		if data != "" {
			_ = json.Unmarshal([]byte(data), &b)
		}
		// Fall back to flat columns for legacy rows or if JSON was empty.
		if b.Project == "" {
			b.Project = p
		}
		if b.Repo == "" {
			b.Repo = r
		}
		if b.FocusedMin == 0 {
			b.FocusedMin = focused
		}
		if b.Switches == 0 {
			b.Switches = switches
		}
		if b.StartTS.IsZero() {
			b.StartTS = parseDBTime(startStr)
		}
		if b.EndTS.IsZero() {
			b.EndTS = parseDBTime(endStr)
		}
		b.Summary = sum
		if ai != "" {
			b.AISummary = ai
		}
		if b.ByTool == nil {
			b.ByTool = map[string]int{}
		}
		if b.ByProject == nil {
			b.ByProject = map[string]int{}
		}
		if b.Languages == nil {
			b.Languages = map[string]int{}
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func TextReport(blocks []Block, label string) string {
	if len(blocks) == 0 {
		return fmt.Sprintf("no blocks for %s\n", label)
	}
	var sb strings.Builder
	total, agents, waiting := 0, 0, 0
	fmt.Fprintf(&sb, "=== %s ===\n\n", label)
	for _, b := range blocks {
		fmt.Fprintf(&sb, "%s → %s  %-20s focus:%dm  switches:%d\n",
			b.StartTS.Local().Format("15:04"), b.EndTS.Local().Format("15:04"),
			b.Repo, b.FocusedMin, b.Switches)
		total += b.FocusedMin
		agents += b.AgentMin
		waiting += b.AgentWaitMin
	}
	fmt.Fprintf(&sb, "\ntotal: %d blocks, %d focused minutes\n", len(blocks), total)
	if line := agentLine(agents, waiting); line != "" {
		fmt.Fprintf(&sb, "agents: %s\n", line)
	}
	return sb.String()
}

// PeriodRange returns [start, end) for "today" or "week" anchored to local time.
func PeriodRange(period string, now time.Time) (time.Time, time.Time) {
	loc := now.Location()
	y, m, d := now.Date()
	switch period {
	case "week":
		end := time.Date(y, m, d, 0, 0, 0, 0, loc).Add(24 * time.Hour)
		return end.AddDate(0, 0, -7), end
	case "month":
		start := time.Date(y, m, 1, 0, 0, 0, 0, loc)
		return start, time.Date(y, m+1, 1, 0, 0, 0, 0, loc)
	case "year":
		return time.Date(y, 1, 1, 0, 0, 0, 0, loc),
			time.Date(y+1, 1, 1, 0, 0, 0, 0, loc)
	case "yesterday":
		start := time.Date(y, m, d, 0, 0, 0, 0, loc).AddDate(0, 0, -1)
		return start, start.Add(24 * time.Hour)
	case "all":
		// 10-year lookback safely covers all stored data.
		return now.AddDate(-10, 0, 0),
			time.Date(y, m, d, 0, 0, 0, 0, loc).Add(24 * time.Hour)
	default: // "today"
		start := time.Date(y, m, d, 0, 0, 0, 0, loc)
		return start, start.Add(24 * time.Hour)
	}
}
