package tui

import (
	"sync"

	"github.com/charmbracelet/lipgloss"
)

var (
	stylesOnce sync.Once

	accentColor  = lipgloss.AdaptiveColor{Light: "#0891B2", Dark: "#5FFFFF"}
	indigoColor  = lipgloss.AdaptiveColor{Light: "#4F46E5", Dark: "#7C7CFF"}
	azureColor   = lipgloss.AdaptiveColor{Light: "#0284C7", Dark: "#62C0FF"}
	eyeColor     = lipgloss.AdaptiveColor{Light: "#059669", Dark: "#00F0A0"}
	emeraldColor = lipgloss.AdaptiveColor{Light: "#047857", Dark: "#00D787"}
	primaryColor = lipgloss.AdaptiveColor{Light: "#0F172A", Dark: "#EEF4FF"}
	subtleColor  = lipgloss.AdaptiveColor{Light: "#475569", Dark: "#89A0C0"}
	okColor      = lipgloss.AdaptiveColor{Light: "#047857", Dark: "#00D787"}
	warnColor    = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#FBBF24"}
	errColor     = lipgloss.AdaptiveColor{Light: "#BE123C", Dark: "#FB7185"}
	borderColor  = lipgloss.AdaptiveColor{Light: "#CBD5E1", Dark: "#243247"}

	bannerGradient []lipgloss.AdaptiveColor
	barGradient    []lipgloss.AdaptiveColor

	TitleStyle     lipgloss.Style
	WordmarkStyle  lipgloss.Style
	SubtitleStyle  lipgloss.Style
	HighlightStyle lipgloss.Style
	SuccessStyle   lipgloss.Style
	WarnStyle      lipgloss.Style
	ErrorStyle     lipgloss.Style
	DimStyle       lipgloss.Style
	TableHeader    lipgloss.Style
	SelectedRow    lipgloss.Style
	PrimaryStyle   lipgloss.Style
	SecondaryStyle lipgloss.Style
	BorderStyle    lipgloss.Style
	HeaderBoxStyle lipgloss.Style
)

// initStyles lazily initializes AdaptiveColor styles only when the TUI actually starts,
// avoiding a 5-second termenv OSC 11 background-color query stall on headless CLI commands.
func initStyles() {
	stylesOnce.Do(func() {
		bannerGradient = []lipgloss.AdaptiveColor{
			{Light: "#4F46E5", Dark: "#7C7CFF"},
			{Light: "#4353E0", Dark: "#7094FF"},
			{Light: "#0284C7", Dark: "#62C0FF"},
			{Light: "#0891B2", Dark: "#5FFFFF"},
			{Light: "#0284C7", Dark: "#62C0FF"},
			{Light: "#4353E0", Dark: "#7094FF"},
			{Light: "#4F46E5", Dark: "#7C7CFF"},
			{Light: "#047857", Dark: "#00D787"},
		}
		barGradient = []lipgloss.AdaptiveColor{
			indigoColor,
			azureColor,
			accentColor,
			emeraldColor,
			eyeColor,
		}

		TitleStyle = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
		WordmarkStyle = lipgloss.NewStyle().Bold(true).Foreground(primaryColor)
		SubtitleStyle = lipgloss.NewStyle().Bold(true).Foreground(azureColor)
		HighlightStyle = lipgloss.NewStyle().Bold(true).Foreground(accentColor)
		SuccessStyle = lipgloss.NewStyle().Foreground(okColor)
		WarnStyle = lipgloss.NewStyle().Foreground(warnColor)
		ErrorStyle = lipgloss.NewStyle().Foreground(errColor)
		DimStyle = lipgloss.NewStyle().Foreground(subtleColor)
		TableHeader = lipgloss.NewStyle().Bold(true).Foreground(primaryColor)
		SelectedRow = lipgloss.NewStyle().Bold(true).Foreground(eyeColor)
		PrimaryStyle = lipgloss.NewStyle().Bold(true).Foreground(eyeColor)
		SecondaryStyle = lipgloss.NewStyle().Bold(true).Foreground(azureColor)
		BorderStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(borderColor).
			Padding(0, 2).
			MarginTop(1)
		HeaderBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder(), false, false, true, false).
			BorderForeground(borderColor).
			PaddingBottom(0)
	})
}
