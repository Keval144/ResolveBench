//go:build windows

package osnet

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// InspectState queries active Windows adapter, gateway, DNS, DoH, MTU, Wi-Fi power-save,
// VPN adapters, battery status, and TCP Auto-Tuning in ONE batched PowerShell JSON call.
func InspectState(ctx context.Context, runner CmdRunner) StateSnapshot {
	if runner == nil {
		runner = DefaultRunner
	}
	s := StateSnapshot{
		OS:      "windows",
		Backend: "windows-ps",
	}

	const psScript = `
$ErrorActionPreference = 'SilentlyContinue'
$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Sort-Object RouteMetric, InterfaceMetric | Select-Object -First 1
$iface = if ($route) { Get-NetAdapter -InterfaceIndex $route.ifIndex } else { $null }
$dns = if ($route) { (Get-DnsClientServerAddress -InterfaceIndex $route.ifIndex -AddressFamily IPv4).ServerAddresses } else { @() }
$ipif = if ($route) { Get-NetIPInterface -InterfaceIndex $route.ifIndex -AddressFamily IPv4 } else { $null }
$vpns = @(Get-NetAdapter | Where-Object { $_.Status -eq 'Up' -and ($_.InterfaceDescription -match 'VPN|TAP|TUN|WireGuard|Tailscale|ZeroTier|Cisco AnyConnect|Wintun') } | Select-Object -ExpandProperty Name)
$bat = Get-CimInstance -ClassName Win32_Battery | Select-Object -First 1
$auto = (netsh interface tcp show global | Select-String 'Receive Window Auto-Tuning Level').ToString()
$autoVal = if ($auto -match ':\s*(\S+)') { $Matches[1] } else { '' }
$isWifi = if ($iface) { ($iface.PhysicalMediaType -match '802.11|Native 802.11' -or $iface.Name -match 'Wi-Fi|Wireless') } else { $false }
$dohCount = @(Get-DnsClientDohServerAddress | Where-Object { $_.AutoUpgrade -eq $true }).Count
@{
  is_elevated = [bool]$isAdmin
  interface = if ($iface) { $iface.Name } else { '' }
  gateway_ip = if ($route) { $route.NextHop } else { '' }
  dns_servers = @($dns)
  mtu = if ($ipif) { [int]$ipif.NlMtu } else { 0 }
  is_wifi = [bool]$isWifi
  vpn_detected = ($vpns.Count -gt 0)
  vpn_interfaces = $vpns
  battery_known = ($null -ne $bat)
  on_battery = if ($bat) { $bat.BatteryStatus -eq 1 } else { $false }
  win_autotuning = $autoVal
  doh_enabled = ($dohCount -gt 0)
} | ConvertTo-Json -Compress
`
	out, err := runner.Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", psScript)
	if err != nil {
		s.Warnings = append(s.Warnings, "Could not inspect Windows network state: "+err.Error())
		return s
	}

	var raw struct {
		IsElevated    bool     `json:"is_elevated"`
		Interface     string   `json:"interface"`
		GatewayIP     string   `json:"gateway_ip"`
		DNSServers    []string `json:"dns_servers"`
		MTU           int      `json:"mtu"`
		IsWiFi        bool     `json:"is_wifi"`
		VPNDetected   bool     `json:"vpn_detected"`
		VPNInterfaces []string `json:"vpn_interfaces"`
		BatteryKnown  bool     `json:"battery_known"`
		OnBattery     bool     `json:"on_battery"`
		WinAutoTuning string   `json:"win_autotuning"`
		DoHEnabled    bool     `json:"doh_enabled"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		s.Warnings = append(s.Warnings, "Could not parse Windows network state JSON")
		return s
	}
	s.IsElevated = raw.IsElevated
	s.Interface = raw.Interface
	s.GatewayIP = raw.GatewayIP
	s.DNSServers = raw.DNSServers
	s.MTU = raw.MTU
	s.IsWiFi = raw.IsWiFi
	s.VPNDetected = raw.VPNDetected
	s.VPNInterfaces = raw.VPNInterfaces
	s.BatteryKnown = raw.BatteryKnown
	s.OnBattery = raw.OnBattery
	s.WinAutoTuning = raw.WinAutoTuning
	s.DoHEnabled = raw.DoHEnabled
	if s.IsWiFi {
		s.WifiPowerSave = "unknown"
	}
	if s.VPNDetected {
		s.Warnings = append(s.Warnings, fmt.Sprintf("Active VPN detected (%s) — DNS changes disabled by default", strings.Join(s.VPNInterfaces, ", ")))
	}
	if !s.IsElevated {
		s.Warnings = append(s.Warnings, "Not running as Administrator — dry-run works now; re-run in elevated terminal to apply")
	}
	return s
}

func applyOneChange(ctx context.Context, snap *StateSnapshot, ch NetworkChange, runner CmdRunner) ChangeResult {
	res := ChangeResult{Kind: ch.Kind, Title: ch.Title}
	iface := escapePS(snap.Interface)

	switch ch.Kind {
	case ChangeDNS:
		var quoted []string
		for _, ip := range ch.DNSServers {
			quoted = append(quoted, fmt.Sprintf("'%s'", escapePS(ip)))
		}
		ps := fmt.Sprintf("Set-DnsClientServerAddress -InterfaceAlias '%s' -ServerAddresses @(%s)", iface, strings.Join(quoted, ","))
		res.Command = ps
		if _, err := runner.Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeDoH:
		if ch.DoHURL == "" || len(ch.DNSServers) == 0 {
			res.Error = "missing DoH URL or DNS IP"
			return res
		}
		var stmts []string
		for _, ip := range ch.DNSServers {
			stmts = append(stmts, fmt.Sprintf(
				"Add-DnsClientDohServerAddress -ServerAddress '%s' -DohTemplate '%s' -AllowFallbackToUdp $true -AutoUpgrade $true -ErrorAction SilentlyContinue",
				escapePS(ip), escapePS(ch.DoHURL),
			))
		}
		ps := strings.Join(stmts, "; ")
		res.Command = ps
		if _, err := runner.Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeFlushCache:
		ps := "Clear-DnsClientCache"
		res.Command = ps
		if _, err := runner.Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeMTU:
		if ch.MTU < 1280 || snap.Interface == "" {
			res.Error = "invalid MTU or adapter"
			return res
		}
		res.Command = fmt.Sprintf("netsh interface ipv4 set subinterface \"%s\" mtu=%d store=persistent", snap.Interface, ch.MTU)
		if _, err := runner.Run(ctx, "netsh", "interface", "ipv4", "set", "subinterface", snap.Interface, fmt.Sprintf("mtu=%d", ch.MTU), "store=persistent"); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeWifiPS:
		ps := fmt.Sprintf("Set-NetAdapterPowerManagement -Name '%s' -DeviceSleepOnDisconnect Disabled -ErrorAction SilentlyContinue; powercfg /setacvalueindex SCHEME_CURRENT 19cbb8fa-5279-450e-9fac-8a3d5fedd0c1 12bbebe6-58d6-4636-95bb-3217ef867c1a 0; powercfg /setactive SCHEME_CURRENT", iface)
		res.Command = ps
		if _, err := runner.Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	case ChangeWinAutoTun:
		res.Command = "netsh interface tcp set global autotuninglevel=normal"
		if _, err := runner.Run(ctx, "netsh", "interface", "tcp", "set", "global", "autotuninglevel=normal"); err != nil {
			res.Error = err.Error()
			return res
		}
		res.Applied = true

	default:
		res.Error = fmt.Sprintf("unsupported change on windows: %s", ch.Kind)
	}
	return res
}

// RestoreSnapshotWithRunner restores Windows adapter DNS, MTU, and TCP autotuning in one batched call.
func RestoreSnapshotWithRunner(ctx context.Context, snap *StateSnapshot, runner CmdRunner) error {
	if snap == nil {
		return fmt.Errorf("nil snapshot")
	}
	if runner == nil {
		runner = DefaultRunner
	}
	iface := escapePS(snap.Interface)
	var stmts []string
	if len(snap.DNSServers) > 0 {
		var quoted []string
		for _, ip := range snap.DNSServers {
			quoted = append(quoted, fmt.Sprintf("'%s'", escapePS(ip)))
		}
		stmts = append(stmts, fmt.Sprintf("Set-DnsClientServerAddress -InterfaceAlias '%s' -ServerAddresses @(%s)", iface, strings.Join(quoted, ",")))
	} else if iface != "" {
		stmts = append(stmts, fmt.Sprintf("Set-DnsClientServerAddress -InterfaceAlias '%s' -ResetServerAddresses", iface))
	}
	stmts = append(stmts, "Clear-DnsClientCache")
	if snap.MTU >= 1280 && iface != "" {
		stmts = append(stmts, fmt.Sprintf("netsh interface ipv4 set subinterface '%s' mtu=%d store=persistent | Out-Null", iface, snap.MTU))
	}
	if snap.WinAutoTuning != "" {
		stmts = append(stmts, fmt.Sprintf("netsh interface tcp set global autotuninglevel=%s | Out-Null", escapePS(snap.WinAutoTuning)))
	}
	ps := strings.Join(stmts, "; ")
	if _, err := runner.Run(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err != nil {
		return err
	}
	return nil
}

func escapePS(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}
