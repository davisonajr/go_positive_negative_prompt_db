# TUI List Implementation Plan

## Goal
Add a new `tui` (or `browse`) subcommand with a bubbletea-based TUI for navigating prompt duplets with search/filter and clipboard copy. Keep the existing `list` command unchanged for scripting.

## Current State
- Go CLI with `list` command outputting plain table to stdout
- SQLite database with `prompts` table (id, positive, negative, created_at)
- Dependencies: `github.com/mattn/go-sqlite3`

## Implementation Steps

### 1. Add Dependencies
- `github.com/charmbracelet/bubbletea` - TUI framework
- `github.com/charmbracelet/bubbles/list` - list component with filtering
- `github.com/charmbracelet/bubbles/key` - key binding handling
- `github.com/charmbracelet/lipgloss` - styling
- `github.com/atotto/clipboard` - clipboard operations

### 2. Create TUI Model (`tui_list.go`)
- Define `PromptItem` implementing `list.Item` for bubbletea list
- Define `Model` with:
  - `list.Model` for the prompt list
  - Database connection
  - Key bindings (quit, copy positive, copy negative, search toggle)
- Implement `Init()`, `Update()`, `View()` methods
- Handle search/filter via `list.Model`'s built-in filtering
- Handle copy-to-clipboard for positive/negative prompts

### 3. Update `main.go`
- Add `github.com/charmbracelet/bubbles/key` import
- Add new `cmdTUI` function that launches bubbletea program with the TUI model
- Register `tui` (and optionally `browse` alias) in the command switch
- Keep `--db` flag support via existing `splitDB`
- Keep existing `cmdList` unchanged

### 4. Key Bindings (bubbletea default + custom)
- Navigation: `j`/`k`, `↑`/`↓`, `PgUp`/`PgDn`, `Home`/`End`
- Search: `/` to toggle filter input (built-in)
- Copy positive: `y` (yank positive)
- Copy negative: `Y` (yank negative) or `ctrl+y`
- Quit: `q`, `ctrl+c`, `esc`
- View full: `enter` to show full prompt in detail view (optional)

### 5. Clipboard Integration
- On copy key press, get selected item's positive/negative text
- Use `clipboard.WriteAll()` to copy to system clipboard
- Show brief status message in TUI (e.g., "Copied positive prompt")

### 6. Styling
- Use lipgloss for:
  - Selected item highlight
  - Status bar at bottom
  - Help text with key bindings
  - Truncated text with ellipsis

## Files to Create/Modify
- `go.mod` - add new dependencies
- `tui_list.go` - new file with TUI model
- `main.go` - add `cmdTUI` function and register `tui`/`browse` command

## Validation
- Build: `go build`
- Test existing: `superdoutor list` still outputs plain table
- Test new: `superdoutor tui` launches TUI with existing data
- Verify TUI: Navigation, search (`/`), copy (`y`/`Y`), quit (`q`)

## Out of Scope
- Edit/delete in TUI (user only requested navigate, search, copy)
- Multi-select batch operations
- Detail view on Enter (can be added later)

## Usage Update
Update `usage()` in `main.go` to include:
```
  superdoutor tui [flags]           Interactive TUI browser (alias: browse)
```