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

## Linux

A Linux server has no frontmost app to ask, so the terminals answer. The kernel
stamps a tty's access time when a program reads input from it (at most 8 s late;
output does not touch it). The pane with the latest input is the one in use,
whichever client typed: Mac, iPad or phone. Panes running tmux are left to tmux,
and between Rex and tmux the latest input wins.

The cost: reading and scrolling send no input, so they do not count past the
idle threshold, and `rex send` from a script looks like typing.

## Known gaps

On macOS the Quick Terminal keeps its session elsewhere, and panes on remote
hosts are not tracked there: run flowd on that host instead.

**Considered alternative:** a long-running `rex do` script reacting to events.
Rejected: events show what programs do, not what the user is looking at, so it
would still need all three signals.
