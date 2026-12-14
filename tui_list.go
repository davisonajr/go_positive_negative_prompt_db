package main

import (
	"database/sql"
	"fmt"
	"os"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type PromptItem struct {
	prompt Prompt
}

func (i PromptItem) FilterValue() string {
	return i.prompt.Positive + " " + i.prompt.Negative
}

func (i PromptItem) Title() string {
	return truncate(i.prompt.Positive, 50)
}

func (i PromptItem) Description() string {
	return truncate(i.prompt.Negative, 50)
}

type model struct {
	list   list.Model
	db     *sql.DB
	status string
	keys   keyMap
}

type keyMap struct {
	quit       key.Binding
	copyPos    key.Binding
	copyNeg    key.Binding
	toggleHelp key.Binding
}

func (k keyMap) ShortHelp() []key.Binding {
	return []key.Binding{
		k.copyPos,
		k.copyNeg,
		k.quit,
	}
}

func (k keyMap) FullHelp() [][]key.Binding {
	return [][]key.Binding{
		{k.copyPos, k.copyNeg, k.toggleHelp, k.quit},
	}
}

func defaultKeyMap() keyMap {
	return keyMap{
		quit: key.NewBinding(
			key.WithKeys("q", "ctrl+c", "esc"),
			key.WithHelp("q", "quit"),
		),
		copyPos: key.NewBinding(
			key.WithKeys("y"),
			key.WithHelp("y", "copy positive"),
		),
		copyNeg: key.NewBinding(
			key.WithKeys("Y"),
			key.WithHelp("Y", "copy negative"),
		),
		toggleHelp: key.NewBinding(
			key.WithKeys("?"),
			key.WithHelp("?", "toggle help"),
		),
	}
}

func (m model) Init() tea.Cmd {
	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetWidth(msg.Width)
		m.list.SetHeight(msg.Height - 4)
		return m, nil

	case tea.KeyMsg:
		switch {
		case key.Matches(msg, m.keys.quit):
			return m, tea.Quit

		case key.Matches(msg, m.keys.copyPos):
			if i, ok := m.list.SelectedItem().(PromptItem); ok {
				if err := clipboard.WriteAll(i.prompt.Positive); err != nil {
					m.status = fmt.Sprintf("Error copying: %v", err)
				} else {
					m.status = "Copied positive prompt"
				}
				return m, nil
			}

		case key.Matches(msg, m.keys.copyNeg):
			if i, ok := m.list.SelectedItem().(PromptItem); ok {
				if err := clipboard.WriteAll(i.prompt.Negative); err != nil {
					m.status = fmt.Sprintf("Error copying: %v", err)
				} else {
					m.status = "Copied negative prompt"
				}
				return m, nil
			}

		case key.Matches(msg, m.keys.toggleHelp):
			m.list.SetShowHelp(!m.list.ShowHelp())
			return m, nil
		}
	}

	newList, cmd := m.list.Update(msg)
	m.list = newList
	cmds = append(cmds, cmd)

	return m, tea.Batch(cmds...)
}

func (m model) View() string {
	statusStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("241")).
		MarginTop(1)

	help := m.list.Help
	help.Styles.ShortKey = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	help.Styles.ShortDesc = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	help.Styles.FullKey = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))
	help.Styles.FullDesc = lipgloss.NewStyle().Foreground(lipgloss.Color("241"))

	return lipgloss.JoinVertical(
		lipgloss.Left,
		m.list.View(),
		statusStyle.Render(m.status),
		help.View(m.keys),
	)
}

func loadPrompts(db *sql.DB) ([]Prompt, error) {
	return List(db)
}

func newModel(db *sql.DB) (model, error) {
	prompts, err := loadPrompts(db)
	if err != nil {
		return model{}, err
	}

	items := make([]list.Item, len(prompts))
	for i, p := range prompts {
		items[i] = PromptItem{prompt: p}
	}

	l := list.New(items, list.NewDefaultDelegate(), 0, 0)
	l.Title = "Prompt Duplets"
	l.SetShowStatusBar(true)
	l.SetFilteringEnabled(true)
	l.Styles.Title = lipgloss.NewStyle().
		Foreground(lipgloss.Color("205")).
		Bold(true).
		MarginBottom(1)
	l.Styles.PaginationStyle = lipgloss.NewStyle().
		Foreground(lipgloss.Color("241"))
	l.Styles.HelpStyle = lipgloss.NewStyle().
		Foreground(lipgloss.Color("241"))

	keys := defaultKeyMap()

	return model{
		list:   l,
		db:     db,
		status: "Navigate with ↑/↓ or j/k. Search with /. y = copy positive, Y = copy negative, q = quit",
		keys:   keys,
	}, nil
}

// truncate shortens s to n runes (rune-aware: never splits UTF-8).
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 0 {
		n = 0
	}
	return string(r[:n]) + "..."
}

// cmdTUI starts the interactive TUI browser. It is guarded: when stdout or
// stdin is not a terminal it returns a structured validation error (exit 2)
// pointing at the JSON list/get commands, before opening the DB.
func cmdTUI(ctx *cliContext, args []string) Outcome {
	fs := newFlagSet("tui")
	var dbFlag string
	bindDBFlag(fs, &dbFlag)
	rest, err := parseFlagSet(fs, args)
	if err != nil {
		return flagParseOutcome("tui", err)
	}
	if o := checkNoArgs("tui", rest); o != nil {
		return *o
	}
	if !isTTYReader(ctx.stdin) || !isTTYWriter(ctx.stdout) {
		actions := []NextAction{
			{Command: "superdoutor list", Why: "read prompts as JSON instead of the TUI"},
			{Command: "superdoutor guide", Why: "read the CLI contract and workflow"},
		}
		return errOutcome(validationErr(
			"tui requires a terminal (stdout and stdin)",
			"use the JSON commands non-interactively: 'superdoutor list' to browse, 'superdoutor get --id <id>' to read one prompt",
			map[string]interface{}{"command": "tui"},
		), actions)
	}
	h, failOpen := ctx.openExistingDB(dbFlag)
	if failOpen != nil {
		return *failOpen
	}
	defer h.Close()

	m, err := newModel(h.db)
	if err != nil {
		return outcomeFromErr(err, statusNext())
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		return outcomeFromErr(err, []NextAction{{Command: "superdoutor list", Why: "read prompts as JSON instead of the TUI"}})
	}
	actions := []NextAction{{Command: "superdoutor list", Why: "list prompts as JSON"}}
	return Outcome{Data: map[string]interface{}{"status": "exited", "db_path": h.path}, NextActions: actions}
}

// Keep os referenced for the TTY helpers in fileio.go (os.Stdin/os.Stdout are
// checked there, not here); this avoids an unused-import churn in this file.
var _ = os.Stdout
