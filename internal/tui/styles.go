package tui

import "github.com/charmbracelet/lipgloss"

var (
	accentColor  = lipgloss.AdaptiveColor{Light: "#0D9488", Dark: "#5FFFD7"}
	primaryColor = lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#F4F5F7"}
	subtleColor  = lipgloss.AdaptiveColor{Light: "#52525B", Dark: "#8E99A8"}
	okColor      = lipgloss.AdaptiveColor{Light: "#047857", Dark: "#34D399"}
	warnColor    = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	errColor     = lipgloss.AdaptiveColor{Light: "#BE123C", Dark: "#FB7185"}
	borderColor  = lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#28313E"}

	TitleStyle     = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	WordmarkStyle  = lipgloss.NewStyle().Bold(true).Foreground(primaryColor)
	SubtitleStyle  = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	HighlightStyle = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	SuccessStyle   = lipgloss.NewStyle().Foreground(okColor)
	WarnStyle      = lipgloss.NewStyle().Foreground(warnColor)
	ErrorStyle     = lipgloss.NewStyle().Foreground(errColor)
	DimStyle       = lipgloss.NewStyle().Foreground(subtleColor)
	TableHeader    = lipgloss.NewStyle().Bold(true).Foreground(primaryColor)
	SelectedRow    = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	PrimaryStyle   = lipgloss.NewStyle().Bold(true).Foreground(okColor)
	SecondaryStyle = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
	BorderStyle    = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderColor).
			Padding(0, 2).
			MarginTop(1)
	HeaderBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(borderColor).
			PaddingBottom(0)
)
