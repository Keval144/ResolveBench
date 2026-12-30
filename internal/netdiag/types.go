package netdiag

import (
	"time"

	"resolvebench/internal/models"
)

// Grade represents a simple human-friendly quality rating (A+..F or "?").
type Grade string

const (
	GradeAPlus   Grade = "A+"
	GradeA       Grade = "A"
	GradeB       Grade = "B"
	GradeC       Grade = "C"
	GradeD       Grade = "D"
	GradeF       Grade = "F"
	GradeUnknown Grade = "?"
)

// RTTStats holds percentile and jitter metrics over a probe series.
type RTTStats struct {
	Target   string        `json:"target"`
	Label    string        `json:"label"`
	Sent     int           `json:"sent"`
	Received int           `json:"received"`
	LossPct  float64       `json:"loss_pct"`
	Min      time.Duration `json:"min_ns"`
	P50      time.Duration `json:"p50_ns"`
	P95      time.Duration `json:"p95_ns"`
	Max      time.Duration `json:"max_ns"`
	Jitter   time.Duration `json:"jitter_iqr_ns"`
	Grade    Grade         `json:"grade"`
	Error    string        `json:"error,omitempty"`
}

// BufferbloatResult measures latency inflation under short bounded download load.
type BufferbloatResult struct {
	IdleP50       time.Duration `json:"idle_p50_ns"`
	LoadedP50     time.Duration `json:"loaded_p50_ns"`
	LoadedP95     time.Duration `json:"loaded_p95_ns"`
	DeltaP50      time.Duration `json:"delta_p50_ns"`
	ThroughputMbp float64       `json:"throughput_mbps"`
	Samples       int           `json:"samples"`
	Grade         Grade         `json:"grade"`
	Error         string        `json:"error,omitempty"`
}

// MTUResult captures the path-MTU probe outcome.
type MTUResult struct {
	InterfaceMTU int    `json:"interface_mtu,omitempty"`
	DetectedMTU  int    `json:"detected_mtu,omitempty"`
	Optimal      bool   `json:"optimal"`
	Tested       bool   `json:"tested"`
	Target       string `json:"target,omitempty"`
	Detail       string `json:"detail,omitempty"`
}

// Issue summarizes a concrete finding from diagnostics.
type Issue struct {
	Code     string `json:"code"`     // e.g. "dns_slow", "dns_hijack", "wifi_jitter", "bufferbloat", "mtu_blackhole"
	Severity string `json:"severity"` // "high", "medium", "low", "info"
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	FixHint  string `json:"fix_hint"`
}

// DiagReport aggregates all lightweight network latency & bottleneck probes.
type DiagReport struct {
	Timestamp      time.Time              `json:"timestamp"`
	Duration       time.Duration          `json:"duration_ns"`
	GatewayIP      string                 `json:"gateway_ip,omitempty"`
	Gateway        RTTStats               `json:"gateway"`
	Upstream       RTTStats               `json:"upstream"`
	Bufferbloat    BufferbloatResult      `json:"bufferbloat"`
	MTU            MTUResult              `json:"mtu"`
	DNSResults     []models.ProviderResult `json:"dns_results,omitempty"`
	DNSRec         models.Recommendation  `json:"dns_recommendation"`
	CDNReport      *models.CDNReport      `json:"cdn_report,omitempty"`
	IPv6Healthy    bool                   `json:"ipv6_healthy"`
	IPv6Tested     bool                   `json:"ipv6_tested"`
	OverallGrade   Grade                  `json:"overall_grade"`
	Issues         []Issue                `json:"issues,omitempty"`
	PrimaryBottleneck string              `json:"primary_bottleneck,omitempty"`
}

// DiagOptions configures a diagnostic run.
type DiagOptions struct {
	GatewayIP      string
	InterfaceMTU   int
	Quick          bool // Skip bufferbloat load test for ~3s run
	SkipDNS        bool // Reuse already-measured DNS results when invoked from TUI Results screen
	IncludeCDN     bool
	PreDNSResults  []models.ProviderResult
	PreDNSRec      models.Recommendation
	UpstreamTarget string // default "1.1.1.1:443"
	LoadURL        string // bounded download endpoint for bufferbloat test
	OnPhase        func(phase, detail string, pct int)
}
