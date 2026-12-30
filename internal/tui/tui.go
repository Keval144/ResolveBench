package tui

import (
	"context"
	"sync/atomic"
	"time"

	"resolvebench/internal/dns"
	"resolvebench/internal/models"
	"resolvebench/internal/network"

	tea "github.com/charmbracelet/bubbletea"
)

const uiTickInterval = 33 * time.Millisecond // ~30 FPS cap

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type tickMsg time.Time

type benchDoneMsg struct {
	runID       uint64
	results     []models.ProviderResult
	rec         models.Recommendation
	networkRezs []models.NetworkResult
	duration    time.Duration
}

type providerChoice struct {
	provider dns.Provider
	enabled  bool
}

type Model struct {
	Program      *tea.Program
	version      string
	screen       models.Screen
	width        int
	height       int
	protocol     models.Protocol
	profile      models.BenchProfile
	scoreProfile models.ScoreProfile
	choices      []providerChoice
	cursor       int
	resultCursor int
	sortKey      string

	// Run state (protected by runID generation guard)
	runID     uint64
	runSeq    atomic.Uint64
	ctx       context.Context
	cancel    context.CancelFunc
	tracker   *dns.ProgressTracker
	snap      models.ProgressSnapshot
	startedAt time.Time
	spinIdx   int
	lastDur   time.Duration

	results     []models.ProviderResult
	rec         models.Recommendation
	networkRezs []models.NetworkResult
	systemDNS    []string
	errMsg       string
	cachedHdrKey string
	cachedHdrVal string
	opt          optState
}

func NewModel(version string) Model {
	initStyles()
	if version == "" {
		version = "dev"
	}
	sys := dns.DetectSystemDNS()
	var choices []providerChoice
	if len(sys) > 0 {
		sec := ""
		if len(sys) > 1 {
			sec = sys[1]
		}
		choices = append(choices, providerChoice{
			provider: dns.Provider{
				ID:           "system",
				Name:         "System DNS",
				PrimaryDNS:   sys[0],
				SecondaryDNS: sec,
				SupportsECS:  "unknown",
				Category:     "system",
				UseCase:      "Current OS Baseline",
				IsSystem:     true,
				Default:      true,
			},
			enabled: true,
		})
	}
	for _, p := range dns.Providers {
		choices = append(choices, providerChoice{
			provider: p,
			enabled:  p.Default,
		})
	}

	return Model{
		version:      version,
		screen:       models.WelcomeScreen,
		protocol:     models.ProtocolUDP,
		profile:      models.ProfileStandard,
		scoreProfile: models.ScoreBalanced,
		choices:      choices,
		sortKey:      "score",
		systemDNS:    sys,
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(uiTickInterval, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tickMsg:
		if m.screen == models.RunningScreen && m.tracker != nil {
			m.snap = m.tracker.Snapshot(time.Since(m.startedAt))
			m.spinIdx = (m.spinIdx + 1) % len(spinnerFrames)
			return m, tickCmd()
		}
		if m.screen == models.OptimizeScreen && (m.opt.phase == optScanning || m.opt.phase == optApplying) {
			m.spinIdx = (m.spinIdx + 1) % len(spinnerFrames)
			return m, tickCmd()
		}
		return m, nil

	case optScanDoneMsg:
		if msg.runID != m.runID {
			return m, nil
		}
		m.opt.state = msg.state
		m.opt.diag = msg.diag
		m.opt.plan = msg.plan
		m.opt.cursor = 0
		m.opt.phase = optPlanReady
		return m, nil

	case optApplyDoneMsg:
		if msg.runID != m.runID {
			return m, nil
		}
		rep := msg.report
		m.opt.applyRep = &rep
		m.opt.phase = optDone
		return m, nil

	case optRollbackDoneMsg:
		if msg.runID != m.runID {
			return m, nil
		}
		m.opt.phase = optPlanReady
		if msg.err != nil {
			m.opt.statusNote = "Rollback failed: " + msg.err.Error()
			m.opt.statusErr = true
		} else {
			m.opt.statusNote = "✓ " + msg.msg
			m.opt.statusErr = false
		}
		return m, nil

	case benchDoneMsg:
		// Ignore stale results from cancelled previous runs!
		if msg.runID != m.runID {
			return m, nil
		}
		m.results = msg.results
		m.rec = msg.rec
		m.networkRezs = msg.networkRezs
		m.lastDur = msg.duration
		m.resultCursor = 0
		m.sortKey = "score"
		m.screen = models.ResultsScreen
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyCtrlC {
		m.cancelRun()
		return m, tea.Quit
	}
	if m.screen == models.OptimizeScreen {
		return m.handleOptimizeKey(msg)
	}
	switch msg.Type {
	case tea.KeyEscape:
		switch m.screen {
		case models.DetailScreen, models.ApplyGuideModal, models.NetworkScreen:
			m.screen = models.ResultsScreen
			return m, nil
		default:
			m.cancelRun()
			return m, tea.Quit
		}

	case tea.KeyUp:
		if m.screen == models.WelcomeScreen && m.cursor > 0 {
			m.cursor--
		} else if m.screen == models.ResultsScreen && m.resultCursor > 0 {
			m.resultCursor--
		}
		return m, nil

	case tea.KeyDown:
		if m.screen == models.WelcomeScreen && m.cursor < len(m.choices)-1 {
			m.cursor++
		} else if m.screen == models.ResultsScreen && m.resultCursor < len(m.results)-1 {
			m.resultCursor++
		}
		return m, nil

	case tea.KeySpace:
		if m.screen == models.WelcomeScreen {
			if len(m.choices) > 0 {
				m.choices[m.cursor].enabled = !m.choices[m.cursor].enabled
			}
			return m, nil
		}
		if m.screen == models.ResultsScreen || m.screen == models.NetworkScreen || m.screen == models.DetailScreen || m.screen == models.ApplyGuideModal {
			return m, m.startBenchmark()
		}

	case tea.KeyEnter:
		switch m.screen {
		case models.WelcomeScreen:
			return m, m.startBenchmark()
		case models.ResultsScreen:
			if len(m.results) > 0 {
				m.screen = models.DetailScreen
			}
			return m, nil
		case models.DetailScreen, models.ApplyGuideModal, models.NetworkScreen:
			m.screen = models.ResultsScreen
			return m, nil
		}

	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			m.cancelRun()
			return m, tea.Quit
		case "j":
			if m.screen == models.WelcomeScreen && m.cursor < len(m.choices)-1 {
				m.cursor++
			} else if m.screen == models.ResultsScreen && m.resultCursor < len(m.results)-1 {
				m.resultCursor++
			}
		case "k":
			if m.screen == models.WelcomeScreen && m.cursor > 0 {
				m.cursor--
			} else if m.screen == models.ResultsScreen && m.resultCursor > 0 {
				m.resultCursor--
			}
		case "p":
			if m.screen == models.WelcomeScreen {
				m.cycleProtocol()
			}
		case "f":
			if m.screen == models.WelcomeScreen {
				m.cycleProfile()
			}
		case "w":
			if m.screen == models.WelcomeScreen {
				m.cycleScoreProfile()
			}
		case "c":
			if m.screen == models.ResultsScreen || m.screen == models.NetworkScreen || m.screen == models.DetailScreen || m.screen == models.ApplyGuideModal {
				m.screen = models.WelcomeScreen
			}
		case "n":
			if m.screen == models.ResultsScreen || m.screen == models.DetailScreen || m.screen == models.ApplyGuideModal {
				m.screen = models.NetworkScreen
			} else if m.screen == models.NetworkScreen {
				m.screen = models.ResultsScreen
			}
		case "a":
			if m.screen == models.ResultsScreen || m.screen == models.DetailScreen || m.screen == models.NetworkScreen {
				m.screen = models.ApplyGuideModal
			} else if m.screen == models.ApplyGuideModal {
				m.screen = models.ResultsScreen
			}
		case "s":
			if m.screen == models.ResultsScreen && len(m.results) > 1 {
				m.cycleSort()
			}
		case "r":
			if m.screen == models.ResultsScreen || m.screen == models.NetworkScreen || m.screen == models.DetailScreen {
				return m, m.startBenchmark()
			}
		case "o":
			reuseDNS := m.screen == models.ResultsScreen || m.screen == models.DetailScreen || m.screen == models.NetworkScreen || m.screen == models.ApplyGuideModal
			return m, m.startOptimize(reuseDNS)
		}
	}
	return m, nil
}

func (m *Model) cycleProtocol() {
	order := []models.Protocol{models.ProtocolUDP, models.ProtocolTCP, models.ProtocolDoT, models.ProtocolDoH}
	for i, p := range order {
		if p == m.protocol {
			m.protocol = order[(i+1)%len(order)]
			return
		}
	}
	m.protocol = models.ProtocolUDP
}

func (m *Model) cycleProfile() {
	order := []models.BenchProfile{models.ProfileFlash, models.ProfileQuick, models.ProfileStandard, models.ProfileDeep}
	for i, p := range order {
		if p == m.profile {
			m.profile = order[(i+1)%len(order)]
			return
		}
	}
	m.profile = models.ProfileStandard
}

func (m *Model) cycleScoreProfile() {
	order := []models.ScoreProfile{models.ScoreBalanced, models.ScoreSpeed, models.ScoreReliability}
	for i, p := range order {
		if p == m.scoreProfile {
			m.scoreProfile = order[(i+1)%len(order)]
			return
		}
	}
	m.scoreProfile = models.ScoreBalanced
}

func (m *Model) cycleSort() {
	order := []string{"score", "p50", "p95", "jitter", "rate"}
	for i, k := range order {
		if k == m.sortKey {
			m.sortKey = order[(i+1)%len(order)]
			dns.SortByKey(m.results, m.sortKey)
			m.resultCursor = 0
			return
		}
	}
	m.sortKey = "score"
	dns.SortByKey(m.results, m.sortKey)
}

func (m *Model) cancelRun() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

func (m *Model) selectedProviders() []dns.Provider {
	var out []dns.Provider
	for _, c := range m.choices {
		if c.enabled {
			out = append(out, c.provider)
		}
	}
	if len(out) == 0 {
		return dns.DefaultProviders()
	}
	return out
}

func (m *Model) startBenchmark() tea.Cmd {
	m.cancelRun()
	runID := m.runSeq.Add(1)
	m.runID = runID

	ctx, cancel := context.WithCancel(context.Background())
	m.ctx = ctx
	m.cancel = cancel

	// Immutable snapshot passed to goroutine — zero data race on rapid restart!
	tracker := &dns.ProgressTracker{}
	opts := dns.BenchOptions{
		Providers:    m.selectedProviders(),
		Domains:      dns.BenchDomains,
		Protocol:     m.protocol,
		Profile:      m.profile,
		ScoreProfile: m.scoreProfile,
	}
	prog := m.Program

	m.tracker = tracker
	m.snap = models.ProgressSnapshot{Phase: "Starting", Label: "Initializing endpoints..."}
	m.startedAt = time.Now()
	m.results = nil
	m.networkRezs = nil
	m.errMsg = ""
	m.screen = models.RunningScreen

	go func() {
		start := time.Now()
		results, rec := dns.RunBenchmarkWithOptions(ctx, opts, tracker, nil)
		tracker.SetStatus("Network", "Checking TCP reachability (parallel)...")
		netResults := network.RunLatencyTests(ctx, nil)
		if ctx.Err() != nil {
			return
		}
		if prog != nil {
			prog.Send(benchDoneMsg{
				runID:       runID,
				results:     results,
				rec:         rec,
				networkRezs: netResults,
				duration:    time.Since(start),
			})
		}
	}()

	return tickCmd()
}

func (m *Model) View() string {
	switch m.screen {
	case models.WelcomeScreen:
		return m.welcomeView()
	case models.RunningScreen:
		return m.runningView()
	case models.ResultsScreen:
		return m.resultsView()
	case models.DetailScreen:
		return m.detailView()
	case models.ApplyGuideModal:
		return m.applyGuideView()
	case models.NetworkScreen:
		return m.networkView()
	case models.OptimizeScreen:
		return m.optimizeView()
	default:
		return "unknown screen"
	}
}
