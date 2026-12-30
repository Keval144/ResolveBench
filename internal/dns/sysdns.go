package dns

import (
	"bufio"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"resolvebench/internal/models"
)

// DetectSystemDNS returns the OS's effective upstream DNS resolver IPs in priority order.
// When a local stub resolver (e.g. systemd-resolved 127.0.0.53) is detected on Linux,
// it unwraps the real upstream DNS servers via `resolvectl status`.
func DetectSystemDNS() []string {
	info := DetectSystemDNSInfo(true)
	if len(info.Upstream) > 0 {
		return info.Upstream
	}
	return info.Raw
}

// DetectSystemDNSInfo returns both raw OS nameservers and unwrapped upstream servers.
func DetectSystemDNSInfo(unwrapStub bool) models.SystemDNSInfo {
	var info models.SystemDNSInfo
	switch runtime.GOOS {
	case "darwin":
		info.Raw = parseScutilDNS()
		info.Source = "scutil"
	case "linux":
		info.Raw = parseResolvConf("/etc/resolv.conf")
		info.Source = "/etc/resolv.conf"
	default:
		info.Raw = parseResolvConf("/etc/resolv.conf")
		info.Source = "/etc/resolv.conf"
	}
	info.Raw = dedupStrings(info.Raw)

	for _, ip := range info.Raw {
		if isLocalStub(ip) {
			info.IsStub = true
			break
		}
	}

	if unwrapStub && info.IsStub && runtime.GOOS == "linux" {
		if out, err := exec.Command("resolvectl", "status").Output(); err == nil {
			up, hints := parseResolvectlStatus(string(out))
			if len(up) > 0 {
				info.Upstream = up
				info.DoTHints = hints
				info.Source = "resolvectl (unwrapped from local stub)"
				return info
			}
		}
	}

	// Non-stub or unwrap unavailable: copy raw IPs as effective upstream.
	if len(info.Raw) > 0 {
		info.Upstream = append([]string(nil), info.Raw...)
	}
	return info
}

func isLocalStub(ipStr string) bool {
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false
	}
	return addr.IsLoopback()
}

// parseResolvectlStatus extracts active upstream IPv4/IPv6 DNS servers (and optional #sni DoT hints)
// while skipping "Fallback DNS Servers:" blocks.
func parseResolvectlStatus(output string) ([]string, []string) {
	var ips []string
	var hints []string
	inDNSList := false
	sc := bufio.NewScanner(strings.NewReader(output))

	for sc.Scan() {
		rawLine := sc.Text()
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			inDNSList = false
			continue
		}

		if strings.Contains(trimmed, ":") {
			// Skip fallback lists and unrelated metadata keys.
			if strings.HasPrefix(trimmed, "Fallback DNS Servers:") {
				inDNSList = false
				continue
			}
			if strings.HasPrefix(trimmed, "Current DNS Server:") || strings.HasPrefix(trimmed, "DNS Servers:") {
				inDNSList = strings.HasPrefix(trimmed, "DNS Servers:")
				parts := strings.SplitN(trimmed, ":", 2)
				if len(parts) == 2 {
					extracted, h := extractResolvectlTokens(parts[1])
					ips = append(ips, extracted...)
					hints = append(hints, h...)
				}
				continue
			}
			// Check whether it's an IPv6 continuation line (starts with hex/colon) vs a new key header.
			if !inDNSList || !looksLikeIPv6OrToken(trimmed) {
				inDNSList = false
				continue
			}
		}

		if inDNSList {
			extracted, h := extractResolvectlTokens(trimmed)
			ips = append(ips, extracted...)
			hints = append(hints, h...)
		}
	}

	return dedupStrings(ips), dedupStrings(hints)
}

func looksLikeIPv6OrToken(s string) bool {
	first := strings.Fields(s)
	if len(first) == 0 {
		return false
	}
	ipPart, _, _ := strings.Cut(first[0], "#")
	_, err := netip.ParseAddr(ipPart)
	return err == nil
}

func extractResolvectlTokens(s string) ([]string, []string) {
	var ips []string
	var hints []string
	for _, tok := range strings.Fields(s) {
		ipPart, sni, hasSNI := strings.Cut(tok, "#")
		if _, err := netip.ParseAddr(ipPart); err == nil {
			ips = append(ips, ipPart)
			if hasSNI && sni != "" {
				hints = append(hints, sni)
			}
		}
	}
	return ips, hints
}

func parseResolvConf(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var ips []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			candidate := fields[1]
			if _, err := netip.ParseAddr(candidate); err == nil {
				ips = append(ips, candidate)
			}
		}
	}
	return ips
}

func parseScutilDNS() []string {
	out, err := exec.Command("scutil", "--dns").Output()
	if err != nil {
		return parseResolvConf("/etc/resolv.conf")
	}
	var ips []string
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "nameserver[") {
			if idx := strings.IndexByte(line, ':'); idx != -1 {
				candidate := strings.TrimSpace(line[idx+1:])
				if _, err := netip.ParseAddr(candidate); err == nil {
					ips = append(ips, candidate)
				}
			}
		}
	}
	if len(ips) == 0 {
		return parseResolvConf("/etc/resolv.conf")
	}
	return ips
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
