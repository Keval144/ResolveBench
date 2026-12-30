package models

import "time"

type Screen string

const (
	WelcomeScreen   Screen = "welcome"
	RunningScreen   Screen = "running"
	ResultsScreen   Screen = "results"
	NetworkScreen   Screen = "network"
	DetailScreen    Screen = "detail"
	ApplyGuideModal Screen = "apply"
	OptimizeScreen  Screen = "optimize"
)

type Protocol string

const (
	ProtocolUDP Protocol = "udp"
	ProtocolTCP Protocol = "tcp"
	ProtocolDoT Protocol = "dot"
	ProtocolDoH Protocol = "doh"
)

type ScoreProfile string

const (
	ScoreBalanced    ScoreProfile = "balanced"
	ScoreSpeed       ScoreProfile = "speed"
	ScoreReliability ScoreProfile = "reliability"
)

type BenchProfile string

const (
	ProfileFlash    BenchProfile = "flash"
	ProfileQuick    BenchProfile = "quick"
	ProfileStandard BenchProfile = "standard"
	ProfileDeep     BenchProfile = "deep"
)

type ErrorClass string

const (
	ErrNone        ErrorClass = ""
	ErrTimeout     ErrorClass = "timeout"
	ErrConnRefused ErrorClass = "conn_refused"
	ErrTLS         ErrorClass = "tls_error"
	ErrHTTP        ErrorClass = "http_error"
	ErrDNSError    ErrorClass = "dns_error"
	ErrNetwork     ErrorClass = "network"
	ErrCancelled   ErrorClass = "cancelled"
	ErrSkipped     ErrorClass = "circuit_open"
)

type DNSSECStatus string

const (
	DNSSECUnknown      DNSSECStatus = "unknown"
	DNSSECValidating   DNSSECStatus = "validating"
	DNSSECUnvalidated  DNSSECStatus = "unvalidated"
	DNSSECInconclusive DNSSECStatus = "inconclusive"
)

type HijackStatus string

const (
	HijackUnknown      HijackStatus = "unknown"
	HijackClean        HijackStatus = "clean"
	HijackDetected     HijackStatus = "detected"
	HijackInconclusive HijackStatus = "inconclusive"
)

type SystemDNSInfo struct {
	Raw      []string `json:"raw,omitempty"`
	Upstream []string `json:"upstream,omitempty"`
	IsStub   bool     `json:"is_stub,omitempty"`
	Source   string   `json:"source,omitempty"`
	DoTHints []string `json:"dot_hints,omitempty"`
}

type QTypeStats struct {
	QType       string        `json:"qtype"`
	P50Latency  time.Duration `json:"p50_ns"`
	SuccessRate float64       `json:"success_rate"`
	Attempts    int           `json:"attempts"`
}

type FilterProbeResult struct {
	Classification string `json:"classification"` // "unfiltered", "ad_blocking", "inconclusive"
	Tested         int    `json:"tested"`
	Blocked        int    `json:"blocked"`
}

type QuerySample struct {
	Domain      string        `json:"domain"`
	QType       string        `json:"qtype"`
	Latency     time.Duration `json:"latency_ns"`
	ConnectTime time.Duration `json:"connect_ns,omitempty"`
	Rcode       int           `json:"rcode"`
	RcodeName   string        `json:"rcode_name"`
	Truncated   bool          `json:"truncated,omitempty"`
	ADFlag      bool          `json:"ad_flag,omitempty"`
	AnswerCount int           `json:"answer_count"`
	AnswerIPs   []string      `json:"answer_ips,omitempty"`
	MinTTL      uint32        `json:"min_ttl,omitempty"`
	OK          bool          `json:"ok"`
	ErrClass    ErrorClass    `json:"err_class,omitempty"`
	ErrorMsg    string        `json:"error,omitempty"`
}

type DomainResult struct {
	Domain      string          `json:"domain"`
	Latencies   []time.Duration `json:"-"`
	AvgLatency  time.Duration   `json:"avg_ns"`
	P50Latency  time.Duration   `json:"p50_ns"`
	P95Latency  time.Duration   `json:"p95_ns"`
	MinLatency  time.Duration   `json:"min_ns"`
	MaxLatency  time.Duration   `json:"max_ns"`
	SuccessRate float64         `json:"success_rate"`
	Attempts    int             `json:"attempts"`
	Timeouts    int             `json:"timeouts"`
	Rcodes      map[string]int  `json:"rcodes,omitempty"`
	SampleIPs   []string        `json:"sample_ips,omitempty"`
	MinTTL      uint32          `json:"min_ttl,omitempty"`
}

type ProviderResult struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	PrimaryDNS     string             `json:"primary_dns"`
	SecondaryDNS   string             `json:"secondary_dns,omitempty"`
	TestedTarget   string             `json:"tested_target"`
	Protocol       Protocol           `json:"protocol"`
	UseCase        string             `json:"use_case"`
	Category       string             `json:"category,omitempty"`
	IsSystem       bool               `json:"is_system,omitempty"`
	IsSecondary    bool               `json:"is_secondary,omitempty"`
	SupportsECS    string             `json:"supports_ecs,omitempty"`
	DoTHost        string             `json:"dot_host,omitempty"`
	DoHURL         string             `json:"doh_url,omitempty"`
	Domains        []DomainResult     `json:"domains,omitempty"`
	AvgLatency     time.Duration      `json:"avg_ns"`
	PARLatency     time.Duration      `json:"par_ns,omitempty"` // Penalized Average Response (failed = timeout cap)
	P50Latency     time.Duration      `json:"p50_ns"`
	P90Latency     time.Duration      `json:"p90_ns"`
	P95Latency     time.Duration      `json:"p95_ns"`
	P99Latency     time.Duration      `json:"p99_ns"`
	MinLatency     time.Duration      `json:"min_ns"`
	MaxLatency     time.Duration      `json:"max_ns"`
	JitterIQR      time.Duration      `json:"jitter_iqr_ns"`
	JitterMAD      time.Duration      `json:"jitter_mad_ns"`
	ConnectTime    time.Duration      `json:"connect_ns,omitempty"`
	ColdNXDomain   time.Duration      `json:"cold_nxdomain_ns,omitempty"`
	NegCache       time.Duration      `json:"neg_cache_ns,omitempty"`
	QTypes         []QTypeStats       `json:"qtypes,omitempty"`
	OverallRate    float64            `json:"success_rate"`
	Attempts       int                `json:"attempts"`
	Successes      int                `json:"successes"`
	Timeouts       int                `json:"timeouts"`
	TruncatedCount int                `json:"truncated_count,omitempty"`
	LowConfidence  bool               `json:"low_confidence,omitempty"`
	CircuitOpened  bool               `json:"circuit_opened,omitempty"`
	DNSSEC         DNSSECStatus       `json:"dnssec_status"`
	DNSSECADFlag   bool               `json:"dnssec_ad_flag,omitempty"`
	Hijack         HijackStatus       `json:"hijack_status"`
	HijackDetail   string             `json:"hijack_detail,omitempty"`
	ServerIdentity string             `json:"server_identity,omitempty"`
	FilterInfo     *FilterProbeResult `json:"filter_info,omitempty"`
	Rcodes         map[string]int     `json:"rcodes,omitempty"`
	Score          float64            `json:"score"`
}

type CDNRouteProbe struct {
	Domain          string        `json:"domain"`
	ResolvedIP      string        `json:"resolved_ip"`
	TCPTLSHandshake time.Duration `json:"tcp_tls_ns"`
	Reachable       bool          `json:"reachable"`
	Error           string        `json:"error,omitempty"`
}

type CDNProviderSummary struct {
	ProviderID   string        `json:"provider_id"`
	ProviderName string        `json:"provider_name"`
	TestedTarget string        `json:"tested_target"`
	DNSP50       time.Duration `json:"dns_p50_ns"`
	CDNP50       time.Duration `json:"cdn_p50_ns"`
	CombinedP50  time.Duration `json:"combined_p50_ns"`
	IPsSampled   int           `json:"ips_sampled"`
}

type CDNReport struct {
	Domains                []string             `json:"domains"`
	DiffersAcrossProviders bool                 `json:"differs_across_providers"`
	Note                   string               `json:"note,omitempty"`
	Summaries              []CDNProviderSummary `json:"summaries"`
	Probes                 []CDNRouteProbe      `json:"probes,omitempty"`
}

type Recommendation struct {
	Primary   *ProviderResult `json:"primary,omitempty"`
	Secondary *ProviderResult `json:"secondary,omitempty"`
	Mode      string          `json:"mode"` // "diversity" or "single_provider"
	Rationale string          `json:"rationale"`
	Note      string          `json:"note,omitempty"`
}

type NetworkResult struct {
	Target    string        `json:"target"`
	Port      string        `json:"port"`
	Latency   time.Duration `json:"latency_ns"`
	Reachable bool          `json:"reachable"`
	Error     string        `json:"error,omitempty"`
}

type BenchSummary struct {
	SchemaVersion   string           `json:"schema_version"`
	Version         string           `json:"version"`
	Timestamp       time.Time        `json:"timestamp"`
	Duration        time.Duration    `json:"duration_ns"`
	Protocol        Protocol         `json:"protocol"`
	Profile         BenchProfile     `json:"profile"`
	ScoreProfile    ScoreProfile     `json:"score_profile"`
	DomainCount     int              `json:"domain_count"`
	SystemDNS       []string         `json:"system_dns,omitempty"`
	SystemDNSInfo   *SystemDNSInfo   `json:"system_dns_info,omitempty"`
	Results         []ProviderResult `json:"results"`
	Network         []NetworkResult  `json:"network,omitempty"`
	CDNReport       *CDNReport       `json:"cdn_report,omitempty"`
	Recommendation  Recommendation   `json:"recommendation"`
	HijackWarning   bool             `json:"hijack_warning,omitempty"`
	MethodologyNote string           `json:"methodology_note,omitempty"`
	LimitsNote      string           `json:"limits_note,omitempty"`
}

type ProgressSnapshot struct {
	Current      int
	Total        int
	Phase        string
	Label        string
	Elapsed      time.Duration
	QueriesSent  int64
	QueriesOK    int64
	QueriesFail  int64
	CircuitOpens int64
	LiveLeaders  []ProviderResult
}
