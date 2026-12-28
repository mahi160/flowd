package fw

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	PollIntervalSec  int      `yaml:"poll_interval_sec"`
	FocusBlockMin    int      `yaml:"focus_block_min"` // focused minutes that make one block
	IdleThresholdSec int      `yaml:"idle_threshold_sec"`
	RepoPath         string   `yaml:"repo_path"`
	GitRemote        string   `yaml:"git_remote"` // blank = local-only (no push)
	Branch           string   `yaml:"branch"`
	WatchDirs        []string `yaml:"watch_dirs"`

	MachineName string `yaml:"machine_name"` // subfolder name inside repo (default: hostname)

	AIEnabled      bool              `yaml:"ai_enabled"`
	AICommand      string            `yaml:"ai_command"` // any CLI reading stdin → stdout. Run via `sh -c`.
	AIPrompt       string            `yaml:"ai_prompt"`  // prepended to the block summary on stdin.
	AISessionPaths map[string]string `yaml:"ai_session_paths"`
}

// DBPath derives the SQLite path from RepoPath and MachineName.
// The DB always lives at <repo>/<machine>/flowd.db.
func (c *Config) DBPath() string {
	return filepath.Join(expandHome(c.RepoPath), c.MachineName, "flowd.db")
}

func DefaultConfig() *Config {
	home, _ := os.UserHomeDir()
	hostname, _ := os.Hostname()
	machine := strings.SplitN(hostname, ".", 2)[0]
	return &Config{
		PollIntervalSec:  3,
		FocusBlockMin:    30,
		IdleThresholdSec: 120,
		RepoPath:         filepath.Join(home, "flowd-private"),
		Branch:           "main",
		MachineName:      machine,
		WatchDirs:        []string{home},
		// AI is disabled by default. fw init sets it when the user picks a command.
		AIEnabled: false,
		AICommand: "",
		AIPrompt:  "Summarize this coding session (30 focused minutes) in 2 short sentences. Focus on what was accomplished and any patterns. Be concise.",
		AISessionPaths: map[string]string{
			"claude-code": filepath.Join(home, ".claude/projects"),
			"pi":          filepath.Join(home, ".pi/agent/sessions"),
		},
	}
}

func DefaultConfigPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "flowd", "config.yaml")
}

func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.RepoPath = expandHome(cfg.RepoPath)
	for i, d := range cfg.WatchDirs {
		cfg.WatchDirs[i] = expandHome(d)
	}
	for tool, dir := range cfg.AISessionPaths {
		cfg.AISessionPaths[tool] = expandHome(dir)
	}
	if cfg.MachineName == "" {
		cfg.MachineName = DefaultConfig().MachineName
	}
	// Guard against zero/negative values that would panic in time.NewTicker.
	if cfg.PollIntervalSec <= 0 {
		cfg.PollIntervalSec = 3
	}
	if cfg.FocusBlockMin <= 0 {
		cfg.FocusBlockMin = 30
	}
	if cfg.IdleThresholdSec < 0 {
		cfg.IdleThresholdSec = 120
	}
	return cfg, nil
}

func WriteConfig(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0640)
}

// dataDir returns flowd's data directory:
// $XDG_DATA_HOME/flowd (defaults to ~/.local/share/flowd).
func dataDir() string {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, _ := os.UserHomeDir()
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "flowd")
}

func expandHome(p string) string {
	if len(p) >= 2 && p[:2] == "~/" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}
