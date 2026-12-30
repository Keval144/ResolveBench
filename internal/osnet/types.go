package osnet

import (
	"context"
	"os/exec"
	"time"
)

// RiskLevel indicates how safe a change is to apply automatically.
type RiskLevel string

const (
	RiskSafe RiskLevel = "safe" // Reversible DNS, flush cache, MTU fix, Wi-Fi power-save on AC
	RiskTune RiskLevel = "tune" // Advanced OS TCP/qdisc/autotuning setting (--tune-os)
)

// ChangeKind identifies the exact OS setting being modified.
type ChangeKind string

const (
	ChangeDNS        ChangeKind = "dns"
	ChangeDoT        ChangeKind = "dot"
	ChangeDoH        ChangeKind = "doh"
	ChangeFlushCache ChangeKind = "flush_cache"
	ChangeMTU        ChangeKind = "mtu"
	ChangeWifiPS     ChangeKind = "wifi_powersave"
	ChangeLinuxBBR   ChangeKind = "linux_bbr"
	ChangeWinAutoTun ChangeKind = "win_autotuning"
)

// StateSnapshot records the exact pre-change OS network state for 1-step rollback.
type StateSnapshot struct {
	ID            string    `json:"id"`
	Timestamp     time.Time `json:"timestamp"`
	OS            string    `json:"os"`
	Interface     string    `json:"interface"`
	Connection    string    `json:"connection,omitempty"` // NetworkManager connection name (Linux)
	Backend       string    `json:"backend"`              // "nmcli", "resolvectl", "windows-ps", "unsupported"
	GatewayIP     string    `json:"gateway_ip,omitempty"`
	IsWiFi        bool      `json:"is_wifi"`
	IsVPN         bool      `json:"is_vpn"`
	VPNDetected   bool      `json:"vpn_detected"`
	VPNInterfaces []string  `json:"vpn_interfaces,omitempty"`
	OnBattery     bool      `json:"on_battery"`
	BatteryKnown  bool      `json:"battery_known"`
	IsElevated    bool      `json:"is_elevated"`

	// DNS / Encryption state
	DNSServers []string `json:"dns_servers,omitempty"`
	IgnoreAuto bool     `json:"ignore_auto_dns,omitempty"`
	DoTMode    string   `json:"dot_mode,omitempty"`    // Linux systemd-resolved: "no", "opportunistic", "yes"
	DoHEnabled bool     `json:"doh_enabled,omitempty"` // Windows DoH auto-upgrade template

	// Link / Power state
	MTU           int    `json:"mtu,omitempty"`
	WifiPowerSave string `json:"wifi_powersave,omitempty"` // "on", "off", "unknown"

	// OS TCP Tuning state
	LinuxQdisc    string `json:"linux_qdisc,omitempty"`
	LinuxCC       string `json:"linux_cc,omitempty"`
	LinuxBBRAvail bool   `json:"linux_bbr_available,omitempty"`
	SysctlExisted bool   `json:"sysctl_existed,omitempty"`
	SysctlBackup  string `json:"sysctl_backup,omitempty"`
	WinAutoTuning string `json:"win_autotuning,omitempty"` // "normal", "disabled", "restricted", ...

	Warnings []string `json:"warnings,omitempty"`
}

// NetworkChange describes a single concrete, reversible change.
type NetworkChange struct {
	Kind        ChangeKind `json:"kind"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Before      string     `json:"before"`
	After       string     `json:"after"`
	Impact      string     `json:"impact"`
	Risk        RiskLevel  `json:"risk"`
	Enabled     bool       `json:"enabled"`
	SkippedNote string     `json:"skipped_note,omitempty"`

	// Structured payload used by platform apply/rollback handlers.
	DNSServers []string `json:"dns_servers,omitempty"`
	DoTHost    string   `json:"dot_host,omitempty"`
	DoHURL     string   `json:"doh_url,omitempty"`
	MTU        int      `json:"mtu,omitempty"`
}

// ChangeResult captures execution outcome for a single change.
type ChangeResult struct {
	Kind    ChangeKind `json:"kind"`
	Title   string     `json:"title"`
	Applied bool       `json:"applied"`
	Error   string     `json:"error,omitempty"`
	Command string     `json:"command,omitempty"`
}

// VerifyResult captures post-apply A/B health check metrics.
type VerifyResult struct {
	DNSOK         bool          `json:"dns_ok"`
	DNSBeforeP50  time.Duration `json:"dns_before_p50_ns"`
	DNSAfterP50   time.Duration `json:"dns_after_p50_ns"`
	UpBeforeP50   time.Duration `json:"upstream_before_p50_ns"`
	UpAfterP50    time.Duration `json:"upstream_after_p50_ns"`
	Passed        bool          `json:"passed"`
	FailureReason string        `json:"failure_reason,omitempty"`
}

// ApplyReport summarizes an apply + verify (+ optional auto-rollback) execution.
type ApplyReport struct {
	SnapshotID  string         `json:"snapshot_id"`
	SnapshotErr string         `json:"snapshot_error,omitempty"`
	Results     []ChangeResult `json:"results"`
	Verify      VerifyResult   `json:"verify"`
	RolledBack  bool           `json:"rolled_back"`
	RollbackMsg string         `json:"rollback_msg,omitempty"`
	Duration    time.Duration  `json:"duration_ns"`
}

// CmdRunner abstracts shell command execution for deterministic offline testing.
type CmdRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	return cmd.CombinedOutput()
}

// DefaultRunner executes real OS commands.
var DefaultRunner CmdRunner = execRunner{}
