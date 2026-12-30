package osnet

import (
	"context"
	"strings"
	"testing"
	"time"

	"resolvebench/internal/models"
	"resolvebench/internal/netdiag"
)

type fakeRunner struct {
	calls []string
	out   map[string]string
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	key := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, key)
	if v, ok := f.out[key]; ok {
		return []byte(v), nil
	}
	return nil, nil
}

func TestSnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	orig := &StateSnapshot{
		ID:         "20261230-185000",
		Timestamp:  time.Now().UTC().Truncate(time.Second),
		OS:         "linux",
		Interface:  "wlan0",
		Backend:    "nmcli",
		DNSServers: []string{"192.168.1.1"},
		MTU:        1500,
	}
	if _, err := SaveSnapshotTo(dir, orig); err != nil {
		t.Fatalf("save failed: %v", err)
	}
	loaded, err := LoadSnapshotFrom(dir, "latest")
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if loaded.ID != orig.ID || loaded.Interface != "wlan0" || loaded.MTU != 1500 {
		t.Fatalf("unexpected loaded snapshot: %+v", loaded)
	}
}

func TestBuildPlanRespectsGuards(t *testing.T) {
	primary := models.ProviderResult{
		ID: "cloudflare", Name: "Cloudflare", TestedTarget: "1.1.1.1",
		P50Latency: 10 * time.Millisecond, OverallRate: 100, DoTHost: "1dot1dot1dot1.cloudflare-dns.com", DoHURL: "https://cloudflare-dns.com/dns-query",
	}
	secondary := models.ProviderResult{
		ID: "quad9", Name: "Quad9", TestedTarget: "9.9.9.9", P50Latency: 14 * time.Millisecond, OverallRate: 100,
	}
	diag := netdiag.DiagReport{
		DNSResults: []models.ProviderResult{
			{ID: "system", Name: "System DNS", TestedTarget: "192.168.1.1", IsSystem: true, P50Latency: 35 * time.Millisecond, OverallRate: 100},
			primary,
			secondary,
		},
		DNSRec: netdiag.DiagReport{}.DNSRec,
		MTU:    netdiag.MTUResult{Tested: true, InterfaceMTU: 1500, DetectedMTU: 1420, Optimal: false},
		Issues: []netdiag.Issue{{Code: "dns_hijack", Severity: "high"}},
	}
	diag.DNSRec = models.Recommendation{Primary: &primary, Secondary: &secondary, Mode: "diversity"}

	state := StateSnapshot{
		OS:            "linux",
		Interface:     "wlan0",
		Backend:       "nmcli",
		DNSServers:    []string{"192.168.1.1"},
		IsWiFi:        true,
		WifiPowerSave: "on",
		OnBattery:     true,
		BatteryKnown:  true,
		VPNDetected:   true,
		VPNInterfaces: []string{"tailscale0"},
		MTU:           1500,
		LinuxBBRAvail: true,
		LinuxCC:       "cubic",
		LinuxQdisc:    "fq_codel",
	}

	plan := BuildPlan(state, diag, PlanOptions{IncludeOSTuning: false})
	var sawDNS, sawDoT, sawMTU, sawPS, sawBBR bool
	for _, c := range plan {
		switch c.Kind {
		case ChangeDNS:
			sawDNS = true
			if c.Enabled {
				t.Fatalf("expected DNS change disabled when VPN detected")
			}
		case ChangeDoT:
			sawDoT = true
		case ChangeMTU:
			sawMTU = true
			if !c.Enabled {
				t.Fatalf("expected MTU fix enabled")
			}
		case ChangeWifiPS:
			sawPS = true
			if c.Enabled {
				t.Fatalf("expected Wi-Fi power-save disabled by default on battery")
			}
		case ChangeLinuxBBR:
			sawBBR = true
			if c.Enabled {
				t.Fatalf("expected BBR disabled unless IncludeOSTuning=true")
			}
		}
	}
	if !sawDNS || !sawDoT || !sawMTU || !sawPS || !sawBBR {
		t.Fatalf("missing expected changes: dns=%t dot=%t mtu=%t ps=%t bbr=%t", sawDNS, sawDoT, sawMTU, sawPS, sawBBR)
	}
}

func TestBuildPlanSkipsDNSWhenAlreadyOptimal(t *testing.T) {
	primary := models.ProviderResult{ID: "cloudflare", Name: "Cloudflare", TestedTarget: "1.1.1.1", P50Latency: 12 * time.Millisecond, OverallRate: 100}
	diag := netdiag.DiagReport{
		DNSResults: []models.ProviderResult{
			{ID: "system", Name: "System DNS", TestedTarget: "8.8.8.8", IsSystem: true, P50Latency: 13 * time.Millisecond, OverallRate: 100},
			primary,
		},
		DNSRec: models.Recommendation{Primary: &primary},
	}
	plan := BuildPlan(StateSnapshot{OS: "windows", Interface: "Wi-Fi", DNSServers: []string{"8.8.8.8"}}, diag, PlanOptions{})
	if len(plan) != 0 {
		t.Fatalf("expected empty plan when System DNS is within 1ms and 100%% OK, got %+v", plan)
	}
}
