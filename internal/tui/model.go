package tui

import (
	"context"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"loopctl/internal/scheduler"
	"loopctl/internal/store"
	"loopctl/internal/tui/views"
)

type screen int

const (
	screenLoops screen = iota
	screenRuns
	screenRunDetail
)

type rootModel struct {
	ctx   context.Context
	st    store.Store
	sched *scheduler.Scheduler
	cfg   Config

	width, height int

	stack         []screen
	showApprovals bool
	showHelp      bool

	spinner       spinner.Model
	spinnerActive bool

	// loops screen
	loops                []store.LoopSummary
	selectedLoop         int
	pendingApprovalCount int
	lastApprovalCount    int
	approvalFlash        bool

	// runs screen
	currentLoopID   string
	currentLoopName string
	runs            []store.Run
	selectedRun     int

	// run detail screen
	currentRunID  string
	currentRun    store.Run
	events        []store.Event
	lastEventID   int64
	selectedEvent int
	expanded      map[int64]bool
	follow        bool
	detailVP      viewport.Model
	eventOffsets  []int

	// approvals modal
	approvals         []store.Approval
	approvalLoopNames map[string]string
	selectedApproval  int

	statusMsg string
	err       error
}

// Init exists to satisfy the tea.Model interface for composability
// purposes when embedding this struct value receiver where required.
func newRootModel(ctx context.Context, st store.Store, sched *scheduler.Scheduler, cfg Config) *rootModel {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(views.ColorRunning)

	vp := viewport.New(80, 20)

	return &rootModel{
		ctx:      ctx,
		st:       st,
		sched:    sched,
		cfg:      cfg,
		stack:    []screen{screenLoops},
		spinner:  sp,
		detailVP: vp,
		expanded: map[int64]bool{},
		follow:   true,
		width:    100,
		height:   30,
	}
}

func (m *rootModel) Init() tea.Cmd {
	// The spinner ticker itself is started lazily once loopsLoadedMsg
	// reveals a RUNNING loop (see anyLoopRunning) rather than
	// unconditionally here, so idle sessions don't redraw forever.
	return tea.Batch(m.pollLoopsCmd(), m.pollApprovalsCmd(), tickCmd())
}

func (m *rootModel) top() screen {
	return m.stack[len(m.stack)-1]
}

func (m *rootModel) pushScreen(s screen) {
	m.stack = append(m.stack, s)
}

func (m *rootModel) popScreen() {
	if len(m.stack) > 1 {
		m.stack = m.stack[:len(m.stack)-1]
	}
}

// contentHeight is the number of terminal rows available for the current
// screen's body, after the header and footer/help hint lines.
func (m *rootModel) contentHeight() int {
	h := m.height - 4
	if h < 3 {
		h = 3
	}
	return h
}
