package dns

import (
	"fmt"
	"strings"
	"time"

	"resolvebench/internal/models"
)

type Provider struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	PrimaryDNS    string `json:"primary_dns"`
	SecondaryDNS  string `json:"secondary_dns,omitempty"`
	IPv6Primary   string `json:"ipv6_primary,omitempty"`
	IPv6Secondary string `json:"ipv6_secondary,omitempty"`
	DoTHost       string `json:"dot_host,omitempty"`
	DoHURL        string `json:"doh_url,omitempty"`
	SupportsECS   string `json:"supports_ecs"` // "no", "yes", "partial", "unknown"
	DNSSEC        bool   `json:"dnssec"`
	Category      string `json:"category"` // "speed", "privacy", "security", "adblock", "family", "system", "custom"
	UseCase       string `json:"use_case"`
	Description   string `json:"description"`
	Default       bool   `json:"default"`
	IsSystem      bool   `json:"is_system,omitempty"`
	IsSecondary   bool   `json:"is_secondary,omitempty"`
}

// Providers is the curated built-in DNS catalog.
// Default=true entries run in standard benchmarks; others are selectable via --providers or --all.
var Providers = []Provider{
	{
		ID:            "cloudflare",
		Name:          "Cloudflare",
		PrimaryDNS:    "1.1.1.1",
		SecondaryDNS:  "1.0.0.1",
		IPv6Primary:   "2606:4700:4700::1111",
		IPv6Secondary: "2606:4700:4700::1001",
		DoTHost:       "1dot1dot1dot1.cloudflare-dns.com",
		DoHURL:        "https://cloudflare-dns.com/dns-query",
		SupportsECS:   "no",
		DNSSEC:        true,
		Category:      "speed",
		UseCase:       "Speed & Privacy",
		Description:   "Fast global anycast resolver with strong privacy protections and strict DNSSEC validation (no ECS).",
		Default:       true,
	},
	{
		ID:            "google",
		Name:          "Google DNS",
		PrimaryDNS:    "8.8.8.8",
		SecondaryDNS:  "8.8.4.4",
		IPv6Primary:   "2001:4860:4860::8888",
		IPv6Secondary: "2001:4860:4860::8844",
		DoTHost:       "dns.google",
		DoHURL:        "https://dns.google/dns-query",
		SupportsECS:   "yes",
		DNSSEC:        true,
		Category:      "speed",
		UseCase:       "Reliability & ECS",
		Description:   "High-reliability global infrastructure supporting EDNS0 Client Subnet (ECS) for CDN locality.",
		Default:       true,
	},
	{
		ID:            "quad9",
		Name:          "Quad9",
		PrimaryDNS:    "9.9.9.9",
		SecondaryDNS:  "149.112.112.112",
		IPv6Primary:   "2620:fe::fe",
		IPv6Secondary: "2620:fe::9",
		DoTHost:       "dns.quad9.net",
		DoHURL:        "https://dns.quad9.net/dns-query",
		SupportsECS:   "no",
		DNSSEC:        true,
		Category:      "security",
		UseCase:       "Security & Privacy",
		Description:   "Non-profit security-focused resolver blocking known malware/phishing domains with DNSSEC (no ECS).",
		Default:       true,
	},
	{
		ID:            "adguard",
		Name:          "AdGuard DNS",
		PrimaryDNS:    "94.140.14.14",
		SecondaryDNS:  "94.140.15.15",
		IPv6Primary:   "2a10:50c0::ad1:ff",
		IPv6Secondary: "2a10:50c0::ad2:ff",
		DoTHost:       "dns.adguard-dns.com",
		DoHURL:        "https://dns.adguard-dns.com/dns-query",
		SupportsECS:   "partial",
		DNSSEC:        true,
		Category:      "adblock",
		UseCase:       "Ad Blocking",
		Description:   "Filters ads, trackers, and malicious websites system-wide at the DNS level.",
		Default:       true,
	},
	{
		ID:            "opendns",
		Name:          "OpenDNS",
		PrimaryDNS:    "208.67.222.222",
		SecondaryDNS:  "208.67.220.220",
		IPv6Primary:   "2620:119:35::35",
		IPv6Secondary: "2620:119:53::53",
		DoTHost:       "",
		DoHURL:        "https://doh.opendns.com/dns-query",
		SupportsECS:   "yes",
		DNSSEC:        true,
		Category:      "family",
		UseCase:       "Content Filtering",
		Description:   "Cisco-operated resolver with phishing protection and customizable filtering policies.",
		Default:       true,
	},
	{
		ID:            "controld",
		Name:          "Control D",
		PrimaryDNS:    "76.76.2.0",
		SecondaryDNS:  "76.76.10.0",
		IPv6Primary:   "2606:1a40::",
		IPv6Secondary: "2606:1a40:1::",
		DoTHost:       "p0.freedns.controld.com",
		DoHURL:        "https://freedns.controld.com/p0",
		SupportsECS:   "yes",
		DNSSEC:        true,
		Category:      "privacy",
		UseCase:       "Unfiltered Privacy",
		Description:   "Modern unfiltered free resolver with DoH/DoT support and ECS routing.",
		Default:       false,
	},
	{
		ID:            "cleanbrowsing",
		Name:          "CleanBrowsing",
		PrimaryDNS:    "185.228.168.9",
		SecondaryDNS:  "185.228.169.9",
		IPv6Primary:   "2a0d:2a00:1::2",
		IPv6Secondary: "2a0d:2a00:2::2",
		DoTHost:       "security-filter-dns.cleanbrowsing.org",
		DoHURL:        "https://doh.cleanbrowsing.org/doh/security-filter/",
		SupportsECS:   "no",
		DNSSEC:        true,
		Category:      "security",
		UseCase:       "Security Filter",
		Description:   "Blocks phishing, malware, and spam domains with strict security filtering.",
		Default:       false,
	},
	{
		ID:            "dnssb",
		Name:          "DNS.SB",
		PrimaryDNS:    "185.222.222.222",
		SecondaryDNS:  "45.11.45.11",
		IPv6Primary:   "2a09::",
		IPv6Secondary: "2a11::",
		DoTHost:       "dot.sb",
		DoHURL:        "https://doh.dns.sb/dns-query",
		SupportsECS:   "no",
		DNSSEC:        true,
		Category:      "privacy",
		UseCase:       "Privacy & Anycast",
		Description:   "Privacy-oriented anycast resolver with strong European and Asian presence.",
		Default:       false,
	},
	{
		ID:            "cf-security",
		Name:          "Cloudflare Sec",
		PrimaryDNS:    "1.1.1.2",
		SecondaryDNS:  "1.0.0.2",
		IPv6Primary:   "2606:4700:4700::1112",
		IPv6Secondary: "2606:4700:4700::1002",
		DoTHost:       "security.cloudflare-dns.com",
		DoHURL:        "https://security.cloudflare-dns.com/dns-query",
		SupportsECS:   "no",
		DNSSEC:        true,
		Category:      "security",
		UseCase:       "Malware Blocking",
		Description:   "Cloudflare 1.1.1.1 for Families malware-blocking variant.",
		Default:       false,
	},
	{
		ID:            "quad9-ecs",
		Name:          "Quad9 ECS",
		PrimaryDNS:    "9.9.9.11",
		SecondaryDNS:  "149.112.112.11",
		IPv6Primary:   "2620:fe::11",
		IPv6Secondary: "2620:fe::fe:11",
		DoTHost:       "dns11.quad9.net",
		DoHURL:        "https://dns11.quad9.net/dns-query",
		SupportsECS:   "yes",
		DNSSEC:        true,
		Category:      "security",
		UseCase:       "Security + ECS",
		Description:   "Quad9 secured variant with EDNS0 Client Subnet enabled for better CDN locality.",
		Default:       false,
	},
	{
		ID:            "mullvad",
		Name:          "Mullvad DNS",
		PrimaryDNS:    "194.242.2.2",
		SecondaryDNS:  "",
		IPv6Primary:   "2a07:e340::2",
		IPv6Secondary: "",
		DoTHost:       "dns.mullvad.net",
		DoHURL:        "https://dns.mullvad.net/dns-query",
		SupportsECS:   "no",
		DNSSEC:        true,
		Category:      "privacy",
		UseCase:       "No-Log Privacy",
		Description:   "Privacy-first unfiltered DNS resolver operated by Mullvad VPN.",
		Default:       false,
	},
}

// BenchDomains are clean, popular, non-ad domains across diverse CDNs and TLDs
// so filtering providers (AdGuard/Quad9/OpenDNS) are not falsely penalized.
var BenchDomains = []string{
	"github.com",
	"google.com",
	"reddit.com",
	"wikipedia.org",
	"cloudflare.com",
	"microsoft.com",
	"amazon.com",
	"stackoverflow.com",
	"youtube.com",
	"openai.com",
	"claude.ai",
	"apple.com",
}

// NetworkTargets are used for informational TCP reachability checks.
var NetworkTargets = []string{
	"1.1.1.1",
	"8.8.8.8",
	"9.9.9.9",
	"cloudflare.com",
	"google.com",
}

// ProfileSpec controls benchmark speed vs statistical confidence.
type ProfileSpec struct {
	Name            models.BenchProfile
	MaxDomains      int
	Rounds          int
	Warmups         int
	Timeout         time.Duration
	CircuitFailures int
	RunProbes       bool
	TestSecondary   bool
	Spacing         time.Duration
}

func ResolveProfileSpec(p models.BenchProfile) ProfileSpec {
	switch p {
	case models.ProfileFlash:
		return ProfileSpec{
			Name:            models.ProfileFlash,
			MaxDomains:      5,
			Rounds:          2,
			Warmups:         1,
			Timeout:         700 * time.Millisecond,
			CircuitFailures: 2,
			RunProbes:       false,
			TestSecondary:   false,
			Spacing:         0,
		}
	case models.ProfileQuick:
		return ProfileSpec{
			Name:            models.ProfileQuick,
			MaxDomains:      8,
			Rounds:          3,
			Warmups:         1,
			Timeout:         1000 * time.Millisecond,
			CircuitFailures: 3,
			RunProbes:       true,
			TestSecondary:   false,
			Spacing:         5 * time.Millisecond,
		}
	case models.ProfileDeep:
		return ProfileSpec{
			Name:            models.ProfileDeep,
			MaxDomains:      len(BenchDomains),
			Rounds:          8,
			Warmups:         2,
			Timeout:         1500 * time.Millisecond,
			CircuitFailures: 3,
			RunProbes:       true,
			TestSecondary:   true,
			Spacing:         12 * time.Millisecond,
		}
	default: // standard
		return ProfileSpec{
			Name:            models.ProfileStandard,
			MaxDomains:      len(BenchDomains),
			Rounds:          4,
			Warmups:         1,
			Timeout:         1200 * time.Millisecond,
			CircuitFailures: 3,
			RunProbes:       true,
			TestSecondary:   true,
			Spacing:         8 * time.Millisecond,
		}
	}
}

func DefaultProviders() []Provider {
	out := make([]Provider, 0, len(Providers))
	for _, p := range Providers {
		if p.Default {
			out = append(out, p)
		}
	}
	return out
}

func SelectProviders(ids []string, includeAll, includeSystem bool) ([]Provider, error) {
	var selected []Provider
	if len(ids) == 0 {
		if includeAll {
			selected = append(selected, Providers...)
		} else {
			selected = append(selected, DefaultProviders()...)
		}
	} else {
		byKey := make(map[string]Provider, len(Providers)*2)
		for _, p := range Providers {
			byKey[strings.ToLower(p.ID)] = p
			byKey[strings.ToLower(p.Name)] = p
		}
		for _, raw := range ids {
			key := strings.ToLower(strings.TrimSpace(raw))
			if key == "" {
				continue
			}
			if key == "system" {
				includeSystem = true
				continue
			}
			if key == "all" {
				selected = append(selected, Providers...)
				continue
			}
			p, ok := byKey[key]
			if !ok {
				return nil, fmt.Errorf("unknown DNS provider %q (use `resolvebench list-dns` to see valid IDs)", raw)
			}
			selected = append(selected, p)
		}
	}

	if includeSystem {
		sys := DetectSystemDNS()
		if len(sys) > 0 {
			sec := ""
			if len(sys) > 1 {
				sec = sys[1]
			}
			selected = append([]Provider{{
				ID:           "system",
				Name:         "System DNS",
				PrimaryDNS:   sys[0],
				SecondaryDNS: sec,
				SupportsECS:  "unknown",
				Category:     "system",
				UseCase:      "Current OS Baseline",
				Description:  "Your operating system's currently configured DNS resolver.",
				Default:      true,
				IsSystem:     true,
			}}, selected...)
		}
	}

	// Deduplicate by ID+PrimaryDNS while preserving order
	seen := make(map[string]bool, len(selected))
	dedup := make([]Provider, 0, len(selected))
	for _, p := range selected {
		k := p.ID + "|" + p.PrimaryDNS
		if seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, p)
	}
	return dedup, nil
}
