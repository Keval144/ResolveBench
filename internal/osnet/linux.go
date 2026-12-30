//go:build linux

package osnet

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const linuxSysctlPath = "/etc/sysctl.d/99-resolvebench.conf"

// InspectState reads current Linux network, DNS, MTU, Wi-Fi power-save, VPN, and sysctl state.
func InspectState(ctx context.Context, runner CmdRunner) StateSnapshot {
	if runner == nil {
		runner = DefaultRunner
	}
	s := StateSnapshot{
		OS:         "linux",
		Backend:    "resolvectl",
		IsElevated: os.Geteuid() == 0,
	}

	// 1. Default route → active interface + gateway IP
	if out, err := runner.Run(ctx, "ip", "-j", "route", "show", "default"); err == nil {
		var routes []struct {
			Dev     string `json:"dev"`
			Gateway string `json:"gateway"`
			Metric  int    `json:"metric"`
		}
		if json.Unmarshal(out, &routes) == nil && len(routes) > 0 {
			best := routes[0]
			for _, r := range routes[1:] {
				if r.Metric < best.Metric {
					best = r
				}
			}
			s.Interface = best.Dev
			s.GatewayIP = best.Gateway
		}
	}

	// 2. Link inventory → MTU, VPN detection, Wi-Fi detection
	if out, err := runner.Run(ctx, "ip", "-j", "link", "show"); err == nil {
		var links []struct {
			IfName string `json:"ifname"`
			MTU    int    `json:"mtu"`
			Oper   string `json:"operstate"`
		}
		if json.Unmarshal(out, &links) == nil {
			for _, l := range links {
				if isVPNName(l.IfName) && (l.Oper == "UP" || l.Oper == "UNKNOWN") {
					s.VPNDetected = true
					s.VPNInterfaces = append(s.VPNInterfaces, l.IfName)
				}
				if l.IfName == s.Interface {
					s.MTU = l.MTU
					s.IsVPN = isVPNName(l.IfName)
				}
			}
		}
	}

	if s.Interface != "" {
		if _, err := os.Stat(filepath.Join("/sys/class/net", s.Interface, "wireless")); err == nil {
			s.IsWiFi = true
		} else if strings.HasPrefix(s.Interface, "wl") {
			s.IsWiFi = true
		}
	}

	// 3. Detect NetworkManager connection managing active interface (preferred over raw resolvectl)
	if s.Interface != "" {
		if out, err := runner.Run(ctx, "nmcli", "-t", "-f", "NAME,DEVICE,TYPE", "con", "show", "--active"); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				parts := strings.Split(strings.TrimSpace(line), ":")
				if len(parts) >= 3 && parts[1] == s.Interface {
					s.Connection = parts[0]
					s.Backend = "nmcli"
					break
				}
			}
		}
	}

	// 4. Read current DNS servers & DoT mode
	if s.Backend == "nmcli" && s.Connection != "" {
		if out, err := runner.Run(ctx, "nmcli", "-g", "ipv4.dns,ipv4.ignore-auto-dns", "con", "show", s.Connection); err == nil {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			if len(lines) >= 1 && strings.TrimSpace(lines[0]) != "" {
				s.DNSServers = splitList(lines[0])
			}
			if len(lines) >= 2 && strings.TrimSpace(lines[1]) == "yes" {
				s.IgnoreAuto = true
			}
		}
	}
	if len(s.DNSServers) == 0 && s.Interface != "" {
		if out, err := runner.Run(ctx, "resolvectl", "status", s.Interface); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				tr := strings.TrimSpace(line)
				if strings.HasPrefix(tr, "Current DNS Server:") {
					ip := strings.TrimSpace(strings.TrimPrefix(tr, "Current DNS Server:"))
					if ip != "" {
						s.DNSServers = append(s.DNSServers, ip)
					}
				} else if strings.HasPrefix(tr, "DNSOverTLS:") {
					s.DoTMode = strings.TrimSpace(strings.TrimPrefix(tr, "DNSOverTLS:"))
				}
			}
		}
	}
	if s.DoTMode == "" {
		if out, err := runner.Run(ctx, "resolvectl", "status"); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				tr := strings.TrimSpace(line)
				if strings.Contains(tr, "DNSOverTLS:") {
					parts := strings.SplitN(tr, ":", 2)
					if len(parts) == 2 {
						s.DoTMode = strings.TrimSpace(parts[1])
						break
					}
				}
			}
		}
	}

	// 5. Wi-Fi power-save state
	if s.IsWiFi && s.Interface != "" {
		if out, err := runner.Run(ctx, "iw", "dev", s.Interface, "get", "power_save"); err == nil {
			txt := strings.ToLower(string(out))
			if strings.Contains(txt, "on") {
				s.WifiPowerSave = "on"
			} else if strings.Contains(txt, "off") {
				s.WifiPowerSave = "off"
			}
		} else {
			s.WifiPowerSave = "unknown"
		}
	}

	// 6. AC / Battery state (zero external command)
	s.OnBattery, s.BatteryKnown = readLinuxBattery()

	// 7. Kernel TCP congestion control & qdisc
	s.LinuxQdisc = readTrim("/proc/sys/net/core/default_qdisc")
	s.LinuxCC = readTrim("/proc/sys/net/ipv4/tcp_congestion_control")
	availCC := readTrim("/proc/sys/net/ipv4/tcp_available_congestion_control")
	for _, f := range strings.Fields(availCC) {
		if f == "bbr" {
			s.LinuxBBRAvail = true
			break
		}
	}
	if data, err := os.ReadFile(linuxSysctlPath); err == nil {
		s.SysctlExisted = true
		s.SysctlBackup = string(data)
	}

	if s.VPNDetected {
		s.Warnings = append(s.Warnings, fmt.Sprintf("Active VPN/tunnel detected (%s) — DNS changes disabled by default", strings.Join(s.VPNInterfaces, ", ")))
	}
	if s.Backend == "resolvectl" && s.Interface != "" {
		s.Warnings = append(s.Warnings, "Changes via resolvectl may reset on reconnect if not managed by NetworkManager")
	}
	if !s.IsElevated {
		s.Warnings = append(s.Warnings, "Not running as root — dry-run works now; --apply requests sudo automatically")
	}
	return s
}

func applyOneChange(ctx context.Context, snap *StateSnapshot, ch NetworkChange, runner CmdRunner) ChangeResult {
	res := ChangeResult{Kind: ch.Kind, Title: ch.Title}

	switch ch.Kind {
	case ChangeDNS:
		if snap.Backend == "nmcli" && snap.Connection != "" {
			dnsArg := strings.Join(ch.DNSServers, " ")
			res.Command = fmt.Sprintf("nmcli con mod %q ipv4.dns %q ipv4.ignore-auto-dns yes && nmcli con up %q", snap.Connection, dnsArg, snap.Connection)
			if _, err := runner.Run(ctx, "nmcli", "con", "mod", snap.Connection, "ipv4.dns", dnsArg, "ipv4.ignore-auto-dns", "yes"); err != nil {
				res.Error = err.Error()
				return res
			}
			if _, err := runner.Run(ctx, "nmcli", "con", "up", snap.Connection); err != nil {
				res.Error = err.Error()
				return res
			}
			res.Applied = true
			return res
		}
		if snap.Interface != "" {
			args := append([]string{"dns", snap.Interface}, ch.DNSServers...)
			res.Command = "resolvectl " + strings.Join(args, " ")
			if _, err := runner.Run(ctx, "resolvectl", args...); err != nil {
				res.Error = err.Error()
				return res
			}
			res.Applied = true
			return res
		}
		res.Error = "no active network interface detected"

	case ChangeDoT:
		if snap.Interface != "" {
			res.Command = fmt.Sprintf("resolvectl dnsovertls %s yes", snap.Interface)
			if _, err := runner.Run(ctx, "resolvectl", "dnsovertls", snap.Interface, "yes"); err != nil {
				res.Error = err.Error()
				return res
			}
			// Re-set DNS with SNI hostname when supported (ip#hostname).
			if ch.DoTHost != "" && len(ch.DNSServers) > 0 {
				var dotSpecs []string
				for _, ip := range ch.DNSServers {
					dotSpecs = append(dotSpecs, ip+"#"+ch.DoTHost)
				}
				args := append([]string{"dns", snap.Interface}, dotSpecs...)
				_, _ = runner.Run(ctx, "resolvectl", args...)
			}
			res.Applied = true
			return res
		}
		res.Error = "no active interface for DoT"

	case ChangeFlushCache:
		res.Command = "resolvectl flush-caches"
		if _, err := runner.Run(ctx, "resolvectl", "flush-caches"); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeMTU:
		if ch.MTU < 1280 || snap.Interface == "" {
			res.Error = "invalid MTU or interface"
			return res
		}
		if snap.Backend == "nmcli" && snap.Connection != "" {
			res.Command = fmt.Sprintf("nmcli con mod %q 802-3-ethernet.mtu %d", snap.Connection, ch.MTU)
			key := "802-3-ethernet.mtu"
			if snap.IsWiFi {
				key = "802-11-wireless.mtu"
			}
			if _, err := runner.Run(ctx, "nmcli", "con", "mod", snap.Connection, key, fmt.Sprintf("%d", ch.MTU)); err != nil {
				// Fallback to immediate link change.
				res.Command = fmt.Sprintf("ip link set dev %s mtu %d", snap.Interface, ch.MTU)
				if _, err2 := runner.Run(ctx, "ip", "link", "set", "dev", snap.Interface, "mtu", fmt.Sprintf("%d", ch.MTU)); err2 != nil {
					res.Error = err2.Error()
					return res
				}
				res.Applied = true
				return res
			}
			_, _ = runner.Run(ctx, "ip", "link", "set", "dev", snap.Interface, "mtu", fmt.Sprintf("%d", ch.MTU))
			res.Applied = true
			return res
		}
		res.Command = fmt.Sprintf("ip link set dev %s mtu %d", snap.Interface, ch.MTU)
		if _, err := runner.Run(ctx, "ip", "link", "set", "dev", snap.Interface, "mtu", fmt.Sprintf("%d", ch.MTU)); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeWifiPS:
		if snap.Backend == "nmcli" && snap.Connection != "" {
			res.Command = fmt.Sprintf("nmcli con mod %q 802-11-wireless.powersave 2", snap.Connection)
			if _, err := runner.Run(ctx, "nmcli", "con", "mod", snap.Connection, "802-11-wireless.powersave", "2"); err == nil {
				_, _ = runner.Run(ctx, "iw", "dev", snap.Interface, "set", "power_save", "off")
				res.Applied = true
				return res
			}
		}
		if snap.Interface != "" {
			res.Command = fmt.Sprintf("iw dev %s set power_save off", snap.Interface)
			if _, err := runner.Run(ctx, "iw", "dev", snap.Interface, "set", "power_save", "off"); err != nil {
				res.Error = err.Error()
				return res
			}
			res.Applied = true
			return res
		}
		res.Error = "no Wi-Fi interface found"

	case ChangeLinuxBBR:
		content := "# Managed by ResolveBench — remove this file and run `sysctl --system` to revert\nnet.core.default_qdisc = fq\nnet.ipv4.tcp_congestion_control = bbr\n"
		res.Command = "write " + linuxSysctlPath + " && sysctl --system"
		if err := os.WriteFile(linuxSysctlPath, []byte(content), 0o644); err != nil {
			res.Error = err.Error()
			return res
		}
		if _, err := runner.Run(ctx, "sysctl", "-w", "net.core.default_qdisc=fq"); err != nil {
			res.Error = err.Error()
			return res
		}
		if _, err := runner.Run(ctx, "sysctl", "-w", "net.ipv4.tcp_congestion_control=bbr"); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	default:
		res.Error = fmt.Sprintf("unsupported change on linux: %s", ch.Kind)
	}
	return res
}

// RestoreSnapshotWithRunner restores Linux network settings from a snapshot.
func RestoreSnapshotWithRunner(ctx context.Context, snap *StateSnapshot, runner CmdRunner) error {
	if snap == nil {
		return fmt.Errorf("nil snapshot")
	}
	if runner == nil {
		runner = DefaultRunner
	}
	var errs []string

	// Restore DNS
	if snap.Backend == "nmcli" && snap.Connection != "" {
		dnsArg := strings.Join(snap.DNSServers, " ")
		ignore := "no"
		if snap.IgnoreAuto {
			ignore = "yes"
		}
		if _, err := runner.Run(ctx, "nmcli", "con", "mod", snap.Connection, "ipv4.dns", dnsArg, "ipv4.ignore-auto-dns", ignore); err != nil {
			errs = append(errs, "nmcli dns: "+err.Error())
		}
		if _, err := runner.Run(ctx, "nmcli", "con", "up", snap.Connection); err != nil {
			errs = append(errs, "nmcli up: "+err.Error())
		}
	} else if snap.Interface != "" {
		if len(snap.DNSServers) > 0 {
			args := append([]string{"dns", snap.Interface}, snap.DNSServers...)
			if _, err := runner.Run(ctx, "resolvectl", args...); err != nil {
				errs = append(errs, "resolvectl dns: "+err.Error())
			}
		} else {
			_, _ = runner.Run(ctx, "resolvectl", "revert", snap.Interface)
		}
	}

	// Restore DoT
	if snap.Interface != "" && snap.DoTMode != "" {
		_, _ = runner.Run(ctx, "resolvectl", "dnsovertls", snap.Interface, snap.DoTMode)
	}
	_, _ = runner.Run(ctx, "resolvectl", "flush-caches")

	// Restore MTU
	if snap.MTU >= 1280 && snap.Interface != "" {
		_, _ = runner.Run(ctx, "ip", "link", "set", "dev", snap.Interface, "mtu", fmt.Sprintf("%d", snap.MTU))
	}

	// Restore Wi-Fi power-save
	if snap.IsWiFi && snap.Interface != "" && (snap.WifiPowerSave == "on" || snap.WifiPowerSave == "off") {
		_, _ = runner.Run(ctx, "iw", "dev", snap.Interface, "set", "power_save", snap.WifiPowerSave)
	}

	// Restore sysctl drop-in
	if snap.LinuxCC != "" || snap.LinuxQdisc != "" {
		if snap.SysctlExisted {
			_ = os.WriteFile(linuxSysctlPath, []byte(snap.SysctlBackup), 0o644)
		} else {
			_ = os.Remove(linuxSysctlPath)
		}
		if snap.LinuxQdisc != "" {
			_, _ = runner.Run(ctx, "sysctl", "-w", "net.core.default_qdisc="+snap.LinuxQdisc)
		}
		if snap.LinuxCC != "" {
			_, _ = runner.Run(ctx, "sysctl", "-w", "net.ipv4.tcp_congestion_control="+snap.LinuxCC)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func isVPNName(name string) bool {
	n := strings.ToLower(name)
	for _, p := range []string{"tun", "tap", "wg", "tailscale", "ppp", "nord", "proton", "mullvad", "zt"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readLinuxBattery() (onBattery, known bool) {
	entries, err := os.ReadDir("/sys/class/power_supply")
	if err != nil {
		return false, false
	}
	hasBat := false
	for _, e := range entries {
		t := readTrim(filepath.Join("/sys/class/power_supply", e.Name(), "type"))
		if t == "Mains" || t == "USB" {
			online := readTrim(filepath.Join("/sys/class/power_supply", e.Name(), "online"))
			if online == "1" {
				return false, true
			}
			if online == "0" {
				onBattery = true
				known = true
			}
		}
		if t == "Battery" {
			hasBat = true
			status := readTrim(filepath.Join("/sys/class/power_supply", e.Name(), "status"))
			if status == "Discharging" {
				return true, true
			}
		}
	}
	if !hasBat {
		return false, true // Desktop on AC
	}
	return onBattery, known
}

func splitList(raw string) []string {
	raw = strings.ReplaceAll(raw, ",", " ")
	var out []string
	for _, p := range strings.Fields(raw) {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
