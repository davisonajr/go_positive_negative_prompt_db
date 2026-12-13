package main

import (
	"database/sql"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/lipgloss"
	"github.com/atotto/clipboard"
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
	list     list.Model
	db       *sql.DB
	status   string
	keys     keyMap
}

type keyMap struct {
	quit        key.Binding
	copyPos     key.Binding
	copyNeg     key.Binding
	toggleHelp  key.Binding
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

func cmdTUI(args []string) error {
	path, _ := splitDB(args)
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()

	m, err := newModel(db)
	if err != nil {
		return err
	}

	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err = p.Run()
	return err
}