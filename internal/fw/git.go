package fw

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var extLang = map[string]string{
	".go": "Go", ".rs": "Rust", ".py": "Python", ".js": "JavaScript",
	".ts": "TypeScript", ".tsx": "TypeScript", ".jsx": "JavaScript",
	".rb": "Ruby", ".java": "Java", ".kt": "Kotlin", ".swift": "Swift",
	".c": "C", ".h": "C", ".cpp": "C++", ".cc": "C++", ".hpp": "C++",
	".cs": "C#", ".php": "PHP", ".sh": "Shell", ".zsh": "Shell", ".bash": "Shell",
	".lua": "Lua", ".vim": "Vim", ".md": "Markdown", ".yaml": "YAML", ".yml": "YAML",
	".toml": "TOML", ".json": "JSON", ".html": "HTML", ".css": "CSS", ".scss": "SCSS",
	".sql": "SQL", ".tf": "Terraform", ".svelte": "Svelte",
	".vue": "Vue", ".dart": "Dart", ".ex": "Elixir", ".exs": "Elixir", ".erl": "Erlang",
	".scala": "Scala", ".clj": "Clojure", ".hs": "Haskell", ".ml": "OCaml",
}

// knownLangs is the set of language names we consider meaningful.
// Derived from extLang values. Anything not in this set is noise.
var knownLangs = func() map[string]bool {
	m := map[string]bool{}
	for _, v := range extLang {
		m[v] = true
	}
	return m
}()

// isKnownLang reports whether a language name is one we recognise (not a noise
// extension like "lock", "svg", "db", etc.).
func isKnownLang(lang string) bool {
	return knownLangs[lang]
}

func langOf(ext string) string {
	if l, ok := extLang[ext]; ok {
		return l
	}
	if ext == "" {
		return "other"
	}
	return strings.TrimPrefix(ext, ".")
}

// LangFromCommand maps a runtime process name to a language.
func LangFromCommand(cmd string) string {
	switch cmd {
	case "node", "bun":
		return "JavaScript"
	case "deno":
		return "TypeScript"
	case "python", "python3":
		return "Python"
	case "go":
		return "Go"
	case "cargo":
		return "Rust"
	case "ruby":
		return "Ruby"
	case "java":
		return "Java"
	case "php":
		return "PHP"
	case "elixir":
		return "Elixir"
	}
	return ""
}

// langFromFiletype maps a neovim filetype string to the canonical language name
// used throughout flowd. Returns "" for filetypes we don't track.
func langFromFiletype(ft string) string {
	switch ft {
	case "go":
		return "Go"
	case "python":
		return "Python"
	case "javascript", "javascriptreact":
		return "JavaScript"
	case "typescript", "typescriptreact":
		return "TypeScript"
	case "rust":
		return "Rust"
	case "lua":
		return "Lua"
	case "ruby":
		return "Ruby"
	case "java":
		return "Java"
	case "kotlin":
		return "Kotlin"
	case "swift":
		return "Swift"
	case "c":
		return "C"
	case "cpp":
		return "C++"
	case "cs":
		return "C#"
	case "php":
		return "PHP"
	case "elixir":
		return "Elixir"
	case "haskell":
		return "Haskell"
	case "scala":
		return "Scala"
	case "html":
		return "HTML"
	case "css", "scss", "sass", "less":
		return "CSS"
	case "svelte":
		return "Svelte"
	case "vue":
		return "Vue"
	case "sh", "bash", "zsh":
		return "Shell"
	case "sql":
		return "SQL"
	case "markdown", "mdx":
		return "Markdown"
	case "yaml", "toml", "json", "jsonc":
		return "Config"
	case "dockerfile":
		return "Dockerfile"
	}
	return ""
}

// ScanLangs returns file-extension counts for source files in dir (maxdepth 2).
// Uses filepath.WalkDir — no external process, works on all platforms.
func ScanLangs(dir string) map[string]int {
	counts := map[string]int{}
	depth := strings.Count(filepath.Clean(dir), string(os.PathSeparator))

	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		// Skip hidden dirs and common noise dirs.
		name := d.Name()
		if d.IsDir() {
			if name == "node_modules" || name == "vendor" || name == ".git" ||
				(len(name) > 0 && name[0] == '.') {
				return filepath.SkipDir
			}
			// Limit depth to 2 below the root.
			cur := strings.Count(filepath.Clean(path), string(os.PathSeparator))
			if cur-depth > 2 {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == "" {
			return nil
		}
		lang := langOf(ext)
		if lang != "other" {
			counts[lang]++
		}
		return nil
	})
	return counts
}

// runGit runs a git command in dir, returns combined output and error.
// This is the single canonical git runner for the whole package.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// git runs a git command and returns only an error (discards stdout/stderr
// on success). Wraps runGit for callers that don't need the output.
func git(ctx context.Context, dir string, args ...string) error {
	out, err := runGit(ctx, dir, args...)
	if err != nil {
		return fmt.Errorf("git %v: %w\n%s", args, err, out)
	}
	return nil
}

// gitTimeout is the max time we'll wait for any single git metadata query.
// Prevents hangs on network filesystems or slow git hooks.
const gitTimeout = 5 * time.Second

// gitQuery runs a read-only git command in dir with gitTimeout applied and
// returns trimmed stdout, or "" on any error. It is the canonical runner for
// the metadata queries below (RepoRoot, CurrentBranch, OwnCommits, …).
func gitQuery(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	fullArgs := append([]string{"-C", dir}, args...)
	out, err := exec.CommandContext(ctx, "git", fullArgs...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func RepoRoot(cwd string) string {
	return gitQuery(cwd, "rev-parse", "--show-toplevel")
}

// hasGitRemote returns true if a push remote is available.
func hasGitRemote(cfg *Config) bool {
	return cfg.GitRemote != "" ||
		gitQuery(expandHome(cfg.RepoPath), "remote", "get-url", "origin") != ""
}

func RepoName(cwd string) string {
	root := RepoRoot(cwd)
	if root == "" {
		return ""
	}
	return filepath.Base(root)
}

func CurrentBranch(repo string) string {
	return gitQuery(repo, "rev-parse", "--abbrev-ref", "HEAD")
}

type FileStat struct {
	Added, Removed int
}

// parseNumstat merges git --numstat output into a FileStat map.
func parseNumstat(s string, files map[string]FileStat) {
	for _, ln := range strings.Split(strings.TrimSpace(s), "\n") {
		if ln == "" {
			continue
		}
		parts := strings.Fields(ln)
		if len(parts) < 3 {
			continue
		}
		a, _ := strconv.Atoi(parts[0]) // "-" → 0 for binary files
		r, _ := strconv.Atoi(parts[1])
		f := parts[2]
		cur := files[f]
		cur.Added += a
		cur.Removed += r
		files[f] = cur
	}
}

// Commit is one of the user's own commits.
type Commit struct {
	Hash    string
	Subject string
	Files   map[string]FileStat
}

// OwnCommits returns the non-merge commits on HEAD that the repo's configured
// user authored in [since, until), newest first. Author time and email keep out
// pulled work by others and old commits re-dated by a rebase. Only committed
// work counts, so blocks never count the same diff twice. Returns nil when git
// is unavailable.
func OwnCommits(repo string, since, until time.Time) []Commit {
	email := gitQuery(repo, "config", "user.email")
	// --since filters on commit time, which is never before the author time.
	out := gitQuery(repo, "log", "--no-merges", "--numstat",
		"--since="+since.UTC().Format("2006-01-02T15:04:05Z"),
		"--pretty=format:%x1e%h%x1f%at%x1f%ae%x1f%s")
	var commits []Commit
	for _, record := range strings.Split(out, "\x1e") {
		header, numstat, _ := strings.Cut(record, "\n")
		parts := strings.SplitN(header, "\x1f", 4)
		if len(parts) < 4 {
			continue
		}
		authored, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || authored < since.Unix() || authored >= until.Unix() {
			continue
		}
		if email != "" && !strings.EqualFold(parts[2], email) {
			continue
		}
		files := map[string]FileStat{}
		parseNumstat(numstat, files)
		commits = append(commits, Commit{Hash: parts[0], Subject: parts[3], Files: files})
	}
	return commits
}
