package tui

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"resolvebench/internal/export"
	"resolvebench/internal/models"
	"resolvebench/internal/netdiag"
	"resolvebench/internal/osnet"

	tea "github.com/charmbracelet/bubbletea"
)

type optPhase int

const (
	optScanning optPhase = iota
	optPlanReady
	optApplying
	optDone
)

type optProgressState struct {
	mu     sync.Mutex
	phase  string
	detail string
	pct    int
}

func (p *optProgressState) set(phase, detail string, pct int) {
	p.mu.Lock()
	p.phase = phase
	p.detail = detail
	p.pct = pct
	p.mu.Unlock()
}

func (p *optProgressState) get() (phase, detail string, pct int) {
	p.mu.Lock()
	phase, detail, pct = p.phase, p.detail, p.pct
	p.mu.Unlock()
	return
}

type optScanDoneMsg struct {
	runID uint64
	state osnet.StateSnapshot
	diag  netdiag.DiagReport
	plan  []osnet.NetworkChange
}

type optApplyDoneMsg struct {
	runID  uint64
	report osnet.ApplyReport
}

type optRollbackDoneMsg struct {
	runID uint64
	msg   string
	err   error
}

type optState struct {
	phase      optPhase
	prevScreen models.Screen
	progress   *optProgressState
	state      osnet.StateSnapshot
	diag       netdiag.DiagReport
	plan       []osnet.NetworkChange
	cursor     int
	includeOS  bool
	forceEnc   bool
	applyRep   *osnet.ApplyReport
	statusNote string
	statusErr  bool
}

func NewOptimizeModel(version string) *Model {
	m := NewModel(version)
	m.screen = models.OptimizeScreen
	m.opt = optState{
		phase:      optScanning,
		prevScreen: models.WelcomeScreen,
		progress:   &optProgressState{phase: "Inspecting", detail: "Reading OS network state...", pct: 5},
	}
	return &m
}

func (m *Model) Init() tea.Cmd {
	if m.screen == models.OptimizeScreen {
		return m.startOptimize(false)
	}
	return nil
}

func (m *Model) startOptimize(reuseDNS bool) tea.Cmd {
	m.cancelRun()
	runID := m.runSeq.Add(1)
	m.runID = runID

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	m.ctx = ctx
	m.cancel = cancel

	prev := m.screen
	if prev == models.OptimizeScreen {
		prev = m.opt.prevScreen
	}
	if prev == "" {
		prev = models.WelcomeScreen
	}

	progState := &optProgressState{phase: "Inspecting", detail: "Reading OS network state...", pct: 5}
	m.opt = optState{
		phase:      optScanning,
		prevScreen: prev,
		progress:   progState,
		includeOS:  m.opt.includeOS,
		forceEnc:   m.opt.forceEnc,
	}
	m.startedAt = time.Now()
	m.screen = models.OptimizeScreen

	includeOS := m.opt.includeOS
	forceEnc := m.opt.forceEnc
	preRes := m.results
	preRec := m.rec
	prog := m.Program

	go func() {
		st := osnet.InspectState(ctx, nil)
		diag := netdiag.RunDiagnostics(ctx, netdiag.DiagOptions{
			GatewayIP:     st.GatewayIP,
			InterfaceMTU:  st.MTU,
			SkipDNS:       reuseDNS && len(preRes) > 0,
			PreDNSResults: preRes,
			PreDNSRec:     preRec,
			OnPhase: func(phase, detail string, pct int) {
				progState.set(phase, detail, pct)
			},
		})
		if ctx.Err() != nil {
			return
		}
		plan := osnet.BuildPlan(st, diag, osnet.PlanOptions{
			IncludeOSTuning: includeOS,
			ForceEncrypt:    forceEnc,
		})
		if prog != nil {
			prog.Send(optScanDoneMsg{
				runID: runID,
				state: st,
				diag:  diag,
				plan:  plan,
			})
		}
	}()

	return tickCmd()
}

func (m *Model) rebuildOptimizePlan() {
	m.opt.plan = osnet.BuildPlan(m.opt.state, m.opt.diag, osnet.PlanOptions{
		IncludeOSTuning: m.opt.includeOS,
		ForceEncrypt:    m.opt.forceEnc,
	})
	if m.opt.cursor >= len(m.opt.plan) {
		m.opt.cursor = max(0, len(m.opt.plan)-1)
	}
}

func (m *Model) applyOptimizePlan() tea.Cmd {
	enabled := 0
	for _, c := range m.opt.plan {
		if c.Enabled {
			enabled++
		}
	}
	if enabled == 0 {
		m.opt.statusNote = "Select at least one change with Space before applying."
		m.opt.statusErr = true
		return nil
	}
	if !m.opt.state.IsElevated && (runtime.GOOS == "linux" || runtime.GOOS == "windows") {
		if runtime.GOOS == "linux" {
			m.opt.statusNote = "Elevation required — exit and run: resolvebench optimize --apply"
		} else {
			m.opt.statusNote = "Elevation required — re-run in an Administrator terminal"
		}
		m.opt.statusErr = true
		return nil
	}

	m.cancelRun()
	runID := m.runSeq.Add(1)
	m.runID = runID

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	m.ctx = ctx
	m.cancel = cancel

	progState := &optProgressState{phase: "Applying", detail: "Saving snapshot & applying changes...", pct: 35}
	m.opt.phase = optApplying
	m.opt.progress = progState
	m.opt.statusNote = ""
	m.opt.statusErr = false

	st := m.opt.state
	plan := make([]osnet.NetworkChange, len(m.opt.plan))
	copy(plan, m.opt.plan)
	diag := m.opt.diag
	prog := m.Program

	go func() {
		rep := osnet.ApplyAndVerify(ctx, st, plan, diag, nil)
		progState.set("Done", "Verification complete", 100)
		if prog != nil {
			prog.Send(optApplyDoneMsg{runID: runID, report: rep})
		}
	}()

	return tickCmd()
}

func (m *Model) rollbackLatestSnapshot() tea.Cmd {
	if !m.opt.state.IsElevated && (runtime.GOOS == "linux" || runtime.GOOS == "windows") {
		if runtime.GOOS == "linux" {
			m.opt.statusNote = "Elevation required — exit and run: resolvebench rollback"
		} else {
			m.opt.statusNote = "Elevation required — run `resolvebench rollback` as Administrator"
		}
		m.opt.statusErr = true
		return nil
	}

	m.cancelRun()
	runID := m.runSeq.Add(1)
	m.runID = runID

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.ctx = ctx
	m.cancel = cancel

	progState := &optProgressState{phase: "Rollback", detail: "Restoring latest snapshot...", pct: 50}
	m.opt.phase = optApplying
	m.opt.progress = progState
	prog := m.Program

	go func() {
		snap, err := osnet.LoadSnapshot("latest")
		if err != nil {
			if prog != nil {
				prog.Send(optRollbackDoneMsg{runID: runID, err: err})
			}
			return
		}
		if err := osnet.RestoreSnapshotWithRunner(ctx, snap, nil); err != nil {
			if prog != nil {
				prog.Send(optRollbackDoneMsg{runID: runID, err: err})
			}
			return
		}
		if prog != nil {
			prog.Send(optRollbackDoneMsg{runID: runID, msg: fmt.Sprintf("Restored snapshot %s (%s)", snap.ID, snap.Interface)})
		}
	}()

	return tickCmd()
}

func (m *Model) handleOptimizeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.cancelRun()
		if m.opt.prevScreen == "" || m.opt.prevScreen == models.OptimizeScreen {
			m.screen = models.WelcomeScreen
		} else {
			m.screen = m.opt.prevScreen
		}
		return m, nil
	case tea.KeyUp:
		if m.opt.phase == optPlanReady && m.opt.cursor > 0 {
			m.opt.cursor--
		}
		return m, nil
	case tea.KeyDown:
		if m.opt.phase == optPlanReady && m.opt.cursor < len(m.opt.plan)-1 {
			m.opt.cursor++
		}
		return m, nil
	case tea.KeySpace:
		if m.opt.phase == optPlanReady && len(m.opt.plan) > 0 {
			m.opt.plan[m.opt.cursor].Enabled = !m.opt.plan[m.opt.cursor].Enabled
			m.opt.statusNote = ""
		}
		return m, nil
	case tea.KeyEnter:
		if m.opt.phase == optPlanReady {
			return m, m.applyOptimizePlan()
		}
		if m.opt.phase == optDone {
			m.opt.phase = optPlanReady
			return m, nil
		}
		return m, nil
	case tea.KeyRunes:
		switch string(msg.Runes) {
		case "q":
			m.cancelRun()
			return m, tea.Quit
		case "j":
			if m.opt.phase == optPlanReady && m.opt.cursor < len(m.opt.plan)-1 {
				m.opt.cursor++
			}
		case "k":
			if m.opt.phase == optPlanReady && m.opt.cursor > 0 {
				m.opt.cursor--
			}
		case "t":
			if m.opt.phase == optPlanReady {
				m.opt.includeOS = !m.opt.includeOS
				m.rebuildOptimizePlan()
			}
		case "e":
			if m.opt.phase == optPlanReady {
				m.opt.forceEnc = !m.opt.forceEnc
				m.rebuildOptimizePlan()
			}
		case "r":
			return m, m.startOptimize(false)
		case "u":
			if m.opt.phase == optPlanReady || m.opt.phase == optDone {
				return m, m.rollbackLatestSnapshot()
			}
		}
	}
	return m, nil
}

func (m *Model) optimizeView() string {
	var b strings.Builder
	b.Grow(2048)
	b.WriteString(m.header())

	if m.opt.phase == optScanning || m.opt.phase == optApplying {
		phase, detail, pct := "Working", "", 0
		if m.opt.progress != nil {
			phase, detail, pct = m.opt.progress.get()
		}
		spin := TitleStyle.Render(spinnerFrames[m.spinIdx])
		b.WriteString(fmt.Sprintf("%s %s   %s\n\n",
			spin,
			TableHeader.Render("Network Optimizer · "+phase),
			DimStyle.Render(fmt.Sprintf("elapsed %s", time.Since(m.startedAt).Round(100*time.Millisecond))),
		))
		barW := 40
		if m.width > 0 && m.width < 60 {
			barW = 22
		}
		b.WriteString("  " + progressBar(pct, 100, barW) + fmt.Sprintf("  %3d%%\n", pct))
		if detail != "" {
			b.WriteString("  " + DimStyle.Render(detail) + "\n")
		}
		b.WriteString("\n" + DimStyle.Render("Esc back · q quit"))
		return b.String()
	}

	st := m.opt.state
	d := m.opt.diag
	iface := st.Interface
	if iface == "" {
		iface = "auto"
	}
	elevBadge := WarnStyle.Render("read-only")
	if st.IsElevated {
		elevBadge = SuccessStyle.Render("elevated")
	}

	b.WriteString(fmt.Sprintf("%s  %s  %s\n",
		SubtitleStyle.Render("Network Optimizer"),
		DimStyle.Render(fmt.Sprintf("%s · %s (%s) · %s", st.OS, iface, st.Backend, d.Duration.Round(10*time.Millisecond))),
		elevBadge,
	))

	// Compact health card
	var card strings.Builder
	card.WriteString(fmt.Sprintf("Grade: %s   %s\n", gradeBadge(d.OverallGrade), d.PrimaryBottleneck))
	card.WriteString(fmt.Sprintf("  Gateway:     %s  %s\n", gradeBadge(d.Gateway.Grade), fmtRTTMini(d.Gateway)))
	card.WriteString(fmt.Sprintf("  Upstream:    %s  %s\n", gradeBadge(d.Upstream.Grade), fmtRTTMini(d.Upstream)))
	if d.Bufferbloat.Samples > 0 {
		card.WriteString(fmt.Sprintf("  Bufferbloat: %s  idle %s → loaded %s (+%s · %.1f Mbps)\n",
			gradeBadge(d.Bufferbloat.Grade),
			export.FormatDur(d.Bufferbloat.IdleP50),
			export.FormatDur(d.Bufferbloat.LoadedP50),
			export.FormatDur(d.Bufferbloat.DeltaP50),
			d.Bufferbloat.ThroughputMbp,
		))
	} else {
		card.WriteString("  Bufferbloat: " + DimStyle.Render("?  (not measured)") + "\n")
	}
	if d.MTU.Tested {
		mtuBadge := SuccessStyle.Render("OK")
		if !d.MTU.Optimal {
			mtuBadge = ErrorStyle.Render("FIX")
		}
		card.WriteString(fmt.Sprintf("  Path MTU:    %s  %d / %d\n", mtuBadge, d.MTU.DetectedMTU, d.MTU.InterfaceMTU))
	} else {
		card.WriteString("  Path MTU:    " + DimStyle.Render("?  ("+d.MTU.Detail+")") + "\n")
	}
	if d.DNSRec.Primary != nil {
		card.WriteString(fmt.Sprintf("  Best DNS:    %s  %s (%s) · p50 %s",
			SuccessStyle.Render("★"),
			d.DNSRec.Primary.Name,
			d.DNSRec.Primary.TestedTarget,
			export.FormatDur(d.DNSRec.Primary.P50Latency),
		))
	}
	b.WriteString(BorderStyle.Render(card.String()))
	b.WriteString("\n\n")

	if m.opt.phase == optDone && m.opt.applyRep != nil {
		rep := m.opt.applyRep
		b.WriteString(TableHeader.Render("Apply & Verify Result"))
		b.WriteString("\n")
		if rep.SnapshotErr != "" {
			b.WriteString(ErrorStyle.Render("  ✗ Snapshot failed (aborted): "+rep.SnapshotErr) + "\n")
		} else {
			if rep.SnapshotID != "" {
				b.WriteString(DimStyle.Render("  Snapshot: "+rep.SnapshotID) + "\n")
			}
			for _, cr := range rep.Results {
				if cr.Applied {
					b.WriteString(SuccessStyle.Render("  ✓ "+cr.Title) + "\n")
				} else {
					b.WriteString(ErrorStyle.Render("  ✗ "+cr.Title+" — "+cr.Error) + "\n")
				}
			}
			if rep.Verify.Passed {
				b.WriteString("\n" + SuccessStyle.Render(fmt.Sprintf("  ✓ Verified OK · DNS %s → %s · Upstream %s → %s",
					export.FormatDur(rep.Verify.DNSBeforeP50),
					export.FormatDur(rep.Verify.DNSAfterP50),
					export.FormatDur(rep.Verify.UpBeforeP50),
					export.FormatDur(rep.Verify.UpAfterP50),
				)) + "\n")
			} else if rep.RollbackMsg != "" {
				b.WriteString("\n" + WarnStyle.Render("  ! "+rep.RollbackMsg) + "\n")
			}
		}
		if m.opt.statusNote != "" {
			stStyle := SuccessStyle
			if m.opt.statusErr {
				stStyle = WarnStyle
			}
			b.WriteString("\n" + stStyle.Render("  "+m.opt.statusNote) + "\n")
		}
		b.WriteString("\n" + DimStyle.Render("Enter plan · u rollback · r rescan · Esc back · q quit"))
		return b.String()
	}

	b.WriteString(fmt.Sprintf("%s   %s %s   %s %s\n",
		TableHeader.Render("Proposed Changes"),
		DimStyle.Render("OS Tune [t]:"), togglePill(m.opt.includeOS),
		DimStyle.Render("Encrypt [e]:"), togglePill(m.opt.forceEnc),
	))
	if len(m.opt.plan) == 0 {
		b.WriteString(SuccessStyle.Render("  ✓ Already optimal — no changes needed right now.") + "\n")
	} else {
		for i, c := range m.opt.plan {
			cursor := "  "
			if i == m.opt.cursor {
				cursor = HighlightStyle.Render("▸ ")
			}
			chk := DimStyle.Render("[ ]")
			if c.Enabled {
				chk = SuccessStyle.Render("[✓]")
			}
			badge := SuccessStyle.Render("SAFE")
			if c.Risk == osnet.RiskTune {
				badge = WarnStyle.Render("TUNE")
			}
			title := c.Title
			if i == m.opt.cursor {
				title = SelectedRow.Render(title)
			}
			b.WriteString(fmt.Sprintf("%s%s [%s] %s\n", cursor, chk, badge, title))
			b.WriteString(fmt.Sprintf("      %s  →  %s   %s\n",
				DimStyle.Render(c.Before),
				c.After,
				DimStyle.Render("("+c.Impact+")"),
			))
			if c.SkippedNote != "" {
				b.WriteString("      " + WarnStyle.Render("note: "+c.SkippedNote) + "\n")
			}
		}
	}

	if len(st.Warnings) > 0 {
		b.WriteString("\n")
		for _, w := range st.Warnings {
			b.WriteString(WarnStyle.Render("  ! "+w) + "\n")
		}
	}
	if m.opt.statusNote != "" {
		stStyle := SuccessStyle
		if m.opt.statusErr {
			stStyle = WarnStyle
		}
		b.WriteString("\n" + stStyle.Render("  "+m.opt.statusNote) + "\n")
	}

	b.WriteString("\n" + DimStyle.Render("↑/↓ move · Space toggle · t OS tune · e encrypt · Enter apply · u rollback · r rescan · Esc back"))
	return b.String()
}

func gradeBadge(g netdiag.Grade) string {
	switch g {
	case netdiag.GradeAPlus, netdiag.GradeA:
		return SuccessStyle.Render(fmt.Sprintf("%-2s", g))
	case netdiag.GradeB, netdiag.GradeC:
		return WarnStyle.Render(fmt.Sprintf("%-2s", g))
	case netdiag.GradeD, netdiag.GradeF:
		return ErrorStyle.Render(fmt.Sprintf("%-2s", g))
	default:
		return DimStyle.Render("? ")
	}
}

func fmtRTTMini(s netdiag.RTTStats) string {
	if s.Received == 0 {
		if s.Error != "" {
			return DimStyle.Render(s.Error)
		}
		return DimStyle.Render("no response")
	}
	return fmt.Sprintf("p50 %s · jitter %s · loss %.0f%%",
		export.FormatDur(s.P50),
		export.FormatDur(s.Jitter),
		s.LossPct,
	)
}

func togglePill(on bool) string {
	if on {
		return SuccessStyle.Render("ON")
	}
	return DimStyle.Render("OFF")
}
