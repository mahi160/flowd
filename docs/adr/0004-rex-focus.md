# Which Rex pane the user is looking at

tmux answers "which pane, and how long since the user typed?" through
`list-clients`. Rex's API has neither: the app attaches to every session at
once, and no method or event reports the visible session or the last input.

On macOS we combine three signals:

- **Rex in use:** Rex.app is the frontmost application (`lsappinfo`).
- **Visible session:** the `Workspace.lastFocusedSession` preference of
  `com.superlogical.rex`. The rest of the path is the public CLI: the
  session's active window, its focused block, that block's foreground process.
- **Idle time:** system-wide `HIDIdleTime` (`ioreg`).

The preference is **undocumented**. If an update renames it, Rex tracking
stops (tmux tracking is unaffected) and `fw --debug` logs
`rex visible session`. Replace it as soon as Rex exposes this.

Known gaps: the Quick Terminal keeps its session elsewhere, and panes on
remote hosts or viewed from iOS are not tracked.

**Considered alternative:** a long-running `rex do` script reacting to events.
Rejected: events show what programs do, not what the user is looking at, so it
would still need all three signals.
