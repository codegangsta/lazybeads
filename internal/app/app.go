package app

import (
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"lazybeads/internal/beads"
	"lazybeads/internal/config"
	"lazybeads/internal/models"
	"lazybeads/internal/ui"
)

// ViewMode represents the current view
type ViewMode int

const (
	ViewList ViewMode = iota
	ViewDetail
	ViewForm
	ViewHelp
	ViewConfirm
	ViewEditTitle
	ViewEditStatus
	ViewEditPriority
	ViewEditType
	ViewFilter
)

// PanelFocus represents which panel is focused
type PanelFocus int

const (
	FocusInProgress PanelFocus = iota
	FocusOpen
	FocusClosed
	panelCount
)

// taskItem wraps a Task for the list component
type taskItem struct {
	task models.Task
}

func (t taskItem) Title() string {
	return t.task.Title
}

func (t taskItem) Description() string {
	return t.task.ID
}

func (t taskItem) FilterValue() string {
	return t.task.Title + " " + t.task.ID
}

// Model is the main application state
type Model struct {
	client *beads.Client
	keys   ui.KeyMap
	help   help.Model

	// Data
	tasks    []models.Task
	selected *models.Task

	// UI state
	mode         ViewMode
	focusedPanel PanelFocus
	width        int
	height       int
	err          error

	// Panels (3 vertically stacked)
	inProgressPanel PanelModel
	openPanel       PanelModel
	closedPanel     PanelModel

	// Components
	detail       viewport.Model
	helpViewport viewport.Model
	filterText   textinput.Model

	// Form state
	formTitle    textinput.Model
	formDesc     textinput.Model
	formPriority int
	formType     string
	formFocus    int
	editing      bool
	editingID    string

	// Confirmation
	confirmMsg    string
	confirmAction func() tea.Cmd

	// Modal state for field editing
	modal ui.Modal

	// Filter state
	filterQuery string
	typeFilter  string           // issue type to filter by, empty means no type filter
	searchMode  bool             // true when inline search is active
	searchInput textinput.Model  // text input for inline search in status bar

	// Status message (flash notification)
	statusMsg string

	// Custom commands from config
	customCommands []config.CustomCommand
}

// New creates a new application model
func New() Model {
	// Initialize help
	h := help.New()
	h.ShowAll = false

	// Initialize 3 panels
	inProgressPanel := NewPanel("In Progress")
	inProgressPanel.SetFocus(true) // Start with in progress focused
	openPanel := NewPanel("Open")
	closedPanel := NewPanel("Closed")
	closedPanel.SetCollapsed(true) // Start collapsed since not focused

	// Initialize detail viewport
	vp := viewport.New(0, 0)

	// Initialize help viewport
	helpVp := viewport.New(0, 0)

	// Initialize filter input (legacy - can be removed)
	filter := textinput.New()
	filter.Placeholder = "Search tasks..."
	filter.CharLimit = 100

	// Initialize inline search input for status bar
	searchInput := textinput.New()
	searchInput.Prompt = ""
	searchInput.CharLimit = 100
	searchInput.Width = 30

	// Initialize form inputs
	formTitle := textinput.New()
	formTitle.Prompt = ""
	formTitle.Placeholder = "Enter a brief, descriptive title for this task"
	formTitle.CharLimit = 200

	formDesc := textinput.New()
	formDesc.Prompt = ""
	formDesc.Placeholder = "Add details, context, or acceptance criteria (optional)"
	formDesc.CharLimit = 1000

	// Load config (ignore errors, use empty config)
	cfg, _ := config.Load()
	var customCmds []config.CustomCommand
	if cfg != nil {
		customCmds = cfg.CustomCommands
	}

	// Build key map with custom commands
	keys := ui.DefaultKeyMap()
	keys.CustomCommands = buildCustomCommandBindings(customCmds)

	return Model{
		client:          beads.NewClient(),
		keys:            keys,
		help:            h,
		mode:            ViewList,
		focusedPanel:    FocusInProgress,
		inProgressPanel: inProgressPanel,
		openPanel:       openPanel,
		closedPanel:     closedPanel,
		detail:          vp,
		helpViewport:    helpVp,
		filterText:      filter,
		searchInput:     searchInput,
		formTitle:       formTitle,
		formDesc:        formDesc,
		formPriority:    2,
		formType:        "feature",
		customCommands:  customCmds,
	}
}

// buildCustomCommandBindings creates key bindings from custom commands
func buildCustomCommandBindings(cmds []config.CustomCommand) []key.Binding {
	var bindings []key.Binding
	for _, cmd := range cmds {
		bindings = append(bindings, key.NewBinding(
			key.WithKeys(cmd.Key),
			key.WithHelp(cmd.Key, cmd.Description),
		))
	}
	return bindings
}

// Init initializes the application
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.loadTasks(), pollTick())
}

// Update handles messages
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.updateSizes()

	case tea.KeyMsg:
		// Global key handling - intercept before components
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "q":
			// Only quit from list view
			if m.mode == ViewList {
				return m, tea.Quit
			}
		case "esc":
			// If in search mode, exit search mode and clear filter
			if m.searchMode {
				m.searchMode = false
				m.searchInput.Blur()
				m.filterQuery = ""
				m.typeFilter = ""
				m.searchInput.SetValue("")
				m.distributeTasks()
				return m, nil
			}
			// Escape goes back to list, never quits
			if m.mode != ViewList {
				m.mode = ViewList
				return m, nil
			}
			// In list mode, clear filters if active
			if m.filterQuery != "" || m.typeFilter != "" {
				m.filterQuery = ""
				m.typeFilter = ""
				m.distributeTasks()
				return m, nil
			}
			return m, nil
		}

		prevMode := m.mode
		prevSearchMode := m.searchMode
		cmd := m.handleKeyPress(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
		// If mode changed or search mode was just activated, don't pass key to child components
		if m.mode != prevMode || (m.searchMode && !prevSearchMode) {
			return m, tea.Batch(cmds...)
		}

	case tasksLoadedMsg:
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.tasks = msg.tasks
			m.distributeTasks()
		}

	case taskCreatedMsg:
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.mode = ViewList
			cmds = append(cmds, m.loadTasks())
		}

	case taskUpdatedMsg:
		if msg.err != nil {
			m.err = msg.err
		}
		cmds = append(cmds, m.loadTasks())

	case taskClosedMsg:
		if msg.err != nil {
			m.err = msg.err
		}
		m.mode = ViewList
		cmds = append(cmds, m.loadTasks())

	case taskDeletedMsg:
		if msg.err != nil {
			m.err = msg.err
		}
		m.mode = ViewList
		cmds = append(cmds, m.loadTasks())

	case editorFinishedMsg:
		if msg.err != nil {
			m.err = msg.err
		} else if m.selected != nil {
			// Update description
			return m, func() tea.Msg {
				err := m.client.Update(m.selected.ID, beads.UpdateOptions{
					Description: msg.content,
				})
				return taskUpdatedMsg{err: err}
			}
		}
		m.mode = ViewList

	case tickMsg:
		// Periodic refresh - reload tasks and schedule next tick
		cmds = append(cmds, m.loadTasks(), pollTick())

	case clipboardCopiedMsg:
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.statusMsg = "Copied!"
			cmds = append(cmds, tea.Tick(statusFlashDuration, func(t time.Time) tea.Msg {
				return clearStatusMsg{}
			}))
		}

	case clearStatusMsg:
		m.statusMsg = ""
	}

	// Update child components
	switch m.mode {
	case ViewList:
		// If in search mode, update the search input
		if m.searchMode {
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(msg)
			cmds = append(cmds, cmd)
			// Update filter query in real-time
			m.filterQuery = m.searchInput.Value()
			m.distributeTasks()
		} else {
			// Update the focused panel
			var cmd tea.Cmd
			switch m.focusedPanel {
			case FocusInProgress:
				m.inProgressPanel, cmd = m.inProgressPanel.Update(msg)
			case FocusOpen:
				m.openPanel, cmd = m.openPanel.Update(msg)
			case FocusClosed:
				m.closedPanel, cmd = m.closedPanel.Update(msg)
			}
			cmds = append(cmds, cmd)
		}
		// Sync selected item with detail panel
		m.selected = m.getSelectedTask()
	case ViewDetail:
		var cmd tea.Cmd
		m.detail, cmd = m.detail.Update(msg)
		cmds = append(cmds, cmd)
	case ViewForm:
		cmds = append(cmds, m.updateForm(msg))
	case ViewEditTitle:
		// Update text input in modal
		var cmd tea.Cmd
		m.modal.Input, cmd = m.modal.Input.Update(msg)
		cmds = append(cmds, cmd)
	case ViewFilter:
		// Update text input in modal for filter
		var cmd tea.Cmd
		m.modal.Input, cmd = m.modal.Input.Update(msg)
		cmds = append(cmds, cmd)
	case ViewHelp:
		// Update help viewport for scrolling
		var cmd tea.Cmd
		m.helpViewport, cmd = m.helpViewport.Update(msg)
		cmds = append(cmds, cmd)
	}

	return m, tea.Batch(cmds...)
}

func (m *Model) updateSizes() {
	// Reserve space for help bar (1 line) + margins
	contentHeight := m.height - 2
	if contentHeight < 0 {
		contentHeight = 0
	}

	// Determine how many panels are visible
	visiblePanels := m.getVisiblePanels()
	numPanels := len(visiblePanels)
	if numPanels == 0 {
		numPanels = 1 // Shouldn't happen, but avoid division by zero
	}

	// Account for newlines between panels when joined vertically
	// JoinVertical adds (numPanels - 1) newlines between panels
	joinedHeight := contentHeight - (numPanels - 1)
	if joinedHeight < numPanels {
		joinedHeight = numPanels // Minimum 1 line per panel
	}

	// Wide mode: panels on left, detail on right
	var panelWidth int
	if m.width >= 80 {
		panelWidth = m.width/2 - 1
		m.detail.Width = m.width/2 - 4
		m.detail.Height = contentHeight - 2
	} else {
		// Narrow mode: full width panels stacked
		panelWidth = m.width - 2
		m.detail.Width = m.width - 4
		m.detail.Height = contentHeight - 2
	}

	// Check if Closed panel is collapsed (only when not focused)
	closedCollapsed := m.closedPanel.IsCollapsed()
	collapsedHeight := 3 // Collapsed panel takes 3 lines (top border + 1 content + bottom border)

	// Calculate available height for expanded panels
	availableHeight := joinedHeight
	numExpandedPanels := numPanels
	if closedCollapsed {
		availableHeight -= collapsedHeight
		numExpandedPanels--
	}
	if numExpandedPanels < 1 {
		numExpandedPanels = 1
	}

	// Calculate panel heights - distribute evenly with remainder going to first panels
	panelHeight := availableHeight / numExpandedPanels
	remainder := availableHeight % numExpandedPanels
	if panelHeight < 4 {
		panelHeight = 4
	}

	// Distribute heights to visible panels
	expandedPanelIndex := 0
	for _, panel := range visiblePanels {
		switch panel {
		case FocusInProgress:
			h := panelHeight
			if expandedPanelIndex < remainder {
				h++
			}
			m.inProgressPanel.SetSize(panelWidth, h)
			expandedPanelIndex++
		case FocusOpen:
			h := panelHeight
			if expandedPanelIndex < remainder {
				h++
			}
			m.openPanel.SetSize(panelWidth, h)
			expandedPanelIndex++
		case FocusClosed:
			if closedCollapsed {
				m.closedPanel.SetSize(panelWidth, collapsedHeight)
			} else {
				h := panelHeight
				if expandedPanelIndex < remainder {
					h++
				}
				m.closedPanel.SetSize(panelWidth, h)
				expandedPanelIndex++
			}
		}
	}

	// Set size 0 for hidden panels (In Progress when empty)
	if !m.isInProgressVisible() {
		m.inProgressPanel.SetSize(panelWidth, 0)
	}

	// Update form input widths for placeholder text display
	formWidth := m.width - 24 // Account for padding and borders
	if formWidth < 20 {
		formWidth = 20
	}
	m.formTitle.Width = formWidth
	m.formDesc.Width = formWidth

	// Update help viewport size
	// Help view: title (2 lines) + content + help bar (1 line)
	helpHeight := m.height - 4
	if helpHeight < 5 {
		helpHeight = 5
	}
	m.helpViewport.Width = m.width - 4
	m.helpViewport.Height = helpHeight
}

func (m *Model) distributeTasks() {
	var inProgress, open, closed []models.Task
	filterLower := strings.ToLower(m.filterQuery)
	for _, t := range m.tasks {
		// Apply filter if set
		if filterLower != "" {
			titleLower := strings.ToLower(t.Title)
			idLower := strings.ToLower(t.ID)
			if !strings.Contains(titleLower, filterLower) && !strings.Contains(idLower, filterLower) {
				continue
			}
		}
		// Apply type filter if set
		if m.typeFilter != "" && t.Type != m.typeFilter {
			continue
		}
		switch t.Status {
		case "in_progress":
			inProgress = append(inProgress, t)
		case "open":
			open = append(open, t)
		case "closed":
			closed = append(closed, t)
		}
	}

	// Sort closed tasks by ClosedAt (most recently closed first)
	sort.Slice(closed, func(i, j int) bool {
		// Tasks with ClosedAt come before those without
		if closed[i].ClosedAt == nil && closed[j].ClosedAt == nil {
			return false
		}
		if closed[i].ClosedAt == nil {
			return false
		}
		if closed[j].ClosedAt == nil {
			return true
		}
		// Most recently closed first (descending order)
		return closed[i].ClosedAt.After(*closed[j].ClosedAt)
	})

	m.inProgressPanel.SetTasks(inProgress)
	m.openPanel.SetTasks(open)
	m.closedPanel.SetTasks(closed)

	// If In Progress panel disappears while focused, move focus to Open panel
	if m.focusedPanel == FocusInProgress && len(inProgress) == 0 {
		m.inProgressPanel.SetFocus(false)
		m.focusedPanel = FocusOpen
		m.openPanel.SetFocus(true)
		m.selected = m.getSelectedTask()
	}

	// Recalculate sizes since panel visibility may have changed
	m.updateSizes()
}

// cycleTypeFilter advances the type filter to the next issue type present in the
// loaded tasks, wrapping around to no filter after the last one
func (m *Model) cycleTypeFilter() {
	seen := make(map[string]bool)
	var types []string
	for _, t := range m.tasks {
		if t.Type != "" && !seen[t.Type] {
			seen[t.Type] = true
			types = append(types, t.Type)
		}
	}
	if len(types) == 0 {
		return
	}
	sort.Strings(types)

	currentIdx := -1
	for i, typ := range types {
		if typ == m.typeFilter {
			currentIdx = i
			break
		}
	}

	if currentIdx+1 < len(types) {
		m.typeFilter = types[currentIdx+1]
	} else {
		m.typeFilter = ""
	}

	m.distributeTasks()
}

func (m *Model) getSelectedTask() *models.Task {
	switch m.focusedPanel {
	case FocusInProgress:
		return m.inProgressPanel.SelectedTask()
	case FocusOpen:
		return m.openPanel.SelectedTask()
	case FocusClosed:
		return m.closedPanel.SelectedTask()
	}
	return nil
}

// isInProgressVisible returns true if the In Progress panel should be shown
func (m *Model) isInProgressVisible() bool {
	return m.inProgressPanel.TaskCount() > 0
}

// getVisiblePanels returns the list of currently visible panel focus values
func (m *Model) getVisiblePanels() []PanelFocus {
	var panels []PanelFocus
	if m.isInProgressVisible() {
		panels = append(panels, FocusInProgress)
	}
	panels = append(panels, FocusOpen)
	panels = append(panels, FocusClosed)
	return panels
}

func (m *Model) cyclePanelFocus(direction int) {
	visiblePanels := m.getVisiblePanels()
	if len(visiblePanels) == 0 {
		return
	}

	// Track if we're leaving the Closed panel
	wasClosedFocused := m.focusedPanel == FocusClosed

	// Clear focus from current panel
	switch m.focusedPanel {
	case FocusInProgress:
		m.inProgressPanel.SetFocus(false)
	case FocusOpen:
		m.openPanel.SetFocus(false)
	case FocusClosed:
		m.closedPanel.SetFocus(false)
	}

	// Find current panel index in visible panels
	currentIdx := -1
	for i, p := range visiblePanels {
		if p == m.focusedPanel {
			currentIdx = i
			break
		}
	}

	// If current panel is not visible (e.g., In Progress disappeared), start from first visible
	if currentIdx == -1 {
		currentIdx = 0
	}

	// Cycle to next visible panel
	newIdx := (currentIdx + direction + len(visiblePanels)) % len(visiblePanels)
	m.focusedPanel = visiblePanels[newIdx]

	// Set focus on new panel
	switch m.focusedPanel {
	case FocusInProgress:
		m.inProgressPanel.SetFocus(true)
	case FocusOpen:
		m.openPanel.SetFocus(true)
	case FocusClosed:
		m.closedPanel.SetFocus(true)
	}

	// Handle Closed panel collapse/expand
	nowClosedFocused := m.focusedPanel == FocusClosed
	if wasClosedFocused && !nowClosedFocused {
		// Leaving Closed panel - collapse it
		m.closedPanel.SetCollapsed(true)
		m.updateSizes()
	} else if !wasClosedFocused && nowClosedFocused {
		// Entering Closed panel - expand it
		m.closedPanel.SetCollapsed(false)
		m.updateSizes()
	}

	// Update selected task for detail panel
	m.selected = m.getSelectedTask()
}
