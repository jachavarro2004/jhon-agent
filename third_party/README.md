# Patched dependencies

`bubbletea/` is Jhon’s local copy of Bubble Tea. The root `go.mod` selects this copy so starting the terminal UI does not query the terminal’s background color and hold up keyboard input. Keep Jhon’s own UI code in the engine, not in this dependency. The upstream license is in [bubbletea/LICENSE](bubbletea/LICENSE).
