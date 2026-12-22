package telco

import (
	"fmt"
	"slices"

	"github.com/dyprodg/hotline-platform/internal/telco/api"
)

// Fault codes of the simulated network.
const (
	FaultOpticalLowRX          = "OPTICAL_LOW_RX"
	FaultWiFiChannelCongestion = "WIFI_CHANNEL_CONGESTION"
	FaultTVBoxStreamStall      = "TV_BOX_STREAM_STALL"
	FaultSIMRoamingBarred      = "SIM_ROAMING_BARRED"
	FaultProvisioningMismatch  = "PROVISIONING_MISMATCH"
	FaultRouterMemoryLeak      = "ROUTER_MEMORY_LEAK"
)

// Fault describes what fixes a fault: a remote action, or a change that
// needs a draft or a level-2 decision.
type Fault struct {
	Code       string
	DeviceKind string
	Fix        string // a remote action or a change kind
	Summary    string
}

var faults = map[string]Fault{
	FaultOpticalLowRX: {Code: FaultOpticalLowRX, DeviceKind: "router", Fix: string(api.ChangeOpticalDispatch),
		Summary: "the optical signal is too weak; a technician has to clean or replace the fibre connector"},
	FaultWiFiChannelCongestion: {Code: FaultWiFiChannelCongestion, DeviceKind: "router", Fix: api.ActionOptimizeWiFi,
		Summary: "the Wi-Fi channel is crowded by neighbouring networks"},
	FaultTVBoxStreamStall: {Code: FaultTVBoxStreamStall, DeviceKind: "tv_box", Fix: api.ActionResetTVBox,
		Summary: "the TV-Box decoder buffer is stuck and live TV stalls"},
	FaultSIMRoamingBarred: {Code: FaultSIMRoamingBarred, DeviceKind: "sim", Fix: string(api.ChangeAddOption),
		Summary: "roaming is barred because the subscription has no roaming option"},
	FaultProvisioningMismatch: {Code: FaultProvisioningMismatch, DeviceKind: "router", Fix: api.ActionRebootRouter,
		Summary: "the router still runs the profile of the previous, slower subscription"},
	FaultRouterMemoryLeak: {Code: FaultRouterMemoryLeak, DeviceKind: "router", Fix: api.ActionRebootRouter,
		Summary: "the router firmware leaks memory and drops connections"},
}

// actionDevice is the device kind each remote action works on.
var actionDevice = map[string]string{
	api.ActionRebootRouter: "router",
	api.ActionOptimizeWiFi: "router",
	api.ActionResetTVBox:   "tv_box",
}

// opticalMinTenths is the lowest healthy receive level (-27.0 dBm).
const opticalMinTenths = -270

func dBm(tenths int) string {
	sign := ""
	if tenths < 0 {
		sign, tenths = "-", -tenths
	}
	return fmt.Sprintf("%s%d.%d dBm", sign, tenths/10, tenths%10)
}

// diagnose reads a device's telemetry. It changes nothing.
func diagnose(d *Device) api.DiagnosticsResult {
	t := d.Telemetry
	check := func(name, result, detail string) api.DiagnosticCheck {
		return api.DiagnosticCheck{Name: name, Result: result, Detail: detail}
	}
	var checks []api.DiagnosticCheck
	if d.Status == "offline" {
		checks = append(checks, check("power", api.CheckFail, "The device has not answered since "+d.LastSeen+"."))
	} else {
		checks = append(checks, check("power", api.CheckPass, "The device is powered and reachable."))
	}
	firmware := func() {
		switch {
		case slices.Contains(d.Faults, FaultRouterMemoryLeak):
			checks = append(checks, check("firmware", api.CheckWarn, "Firmware "+d.Firmware+" has a known memory leak; a restart clears it."))
		case t.LatestFirmware != "" && t.LatestFirmware != d.Firmware:
			checks = append(checks, check("firmware", api.CheckWarn, "Firmware "+d.Firmware+"; "+t.LatestFirmware+" is available and installs on the next restart."))
		default:
			checks = append(checks, check("firmware", api.CheckPass, "Firmware "+d.Firmware+" is current."))
		}
	}
	switch d.Kind {
	case "router", "ont":
		if t.RxDBmTenths != 0 {
			if t.RxDBmTenths < opticalMinTenths {
				checks = append(checks, check("optical_signal", api.CheckFail,
					"Receive level "+dBm(t.RxDBmTenths)+", below the minimum of "+dBm(opticalMinTenths)+": dirty or damaged fibre connector."))
			} else {
				checks = append(checks, check("optical_signal", api.CheckPass, "Receive level "+dBm(t.RxDBmTenths)+", within range."))
			}
		}
		if d.Kind == "router" {
			if t.WiFiNeighbours > 12 {
				checks = append(checks, check("wifi_channel", api.CheckWarn,
					fmt.Sprintf("2.4 GHz channel %d shared with %d neighbouring networks.", t.WiFiChannel, t.WiFiNeighbours)))
			} else {
				checks = append(checks, check("wifi_channel", api.CheckPass,
					fmt.Sprintf("Channel %d with %d neighbouring networks.", t.WiFiChannel, t.WiFiNeighbours)))
			}
			if t.ContractMbit > 0 && t.ProvisionedMbit != t.ContractMbit {
				checks = append(checks, check("provisioning", api.CheckFail,
					fmt.Sprintf("Router provisioned for %d Mbit/s, the contract has %d Mbit/s.", t.ProvisionedMbit, t.ContractMbit)))
			} else if t.ContractMbit > 0 {
				checks = append(checks, check("provisioning", api.CheckPass,
					fmt.Sprintf("Profile matches the contract (%d Mbit/s).", t.ContractMbit)))
			}
			firmware()
		}
	case "tv_box":
		if t.StallsLastHour > 0 {
			checks = append(checks, check("stream", api.CheckFail,
				fmt.Sprintf("%d playback stalls in the last hour; the decoder buffer is stuck.", t.StallsLastHour)))
		} else {
			checks = append(checks, check("stream", api.CheckPass, "Live TV plays without stalls."))
		}
		firmware()
	case "sim":
		checks = append(checks, check("network_registration", api.CheckPass, "Registered on the "+t.Network+" network."))
		if slices.Contains(d.Faults, FaultSIMRoamingBarred) {
			checks = append(checks, check("roaming", api.CheckFail, "Roaming barred: the subscription has no roaming option."))
		} else {
			checks = append(checks, check("roaming", api.CheckPass, "Roaming allowed."))
		}
	}
	res := api.DiagnosticsResult{DeviceID: d.ID, Status: d.Status, Checks: checks}
	if len(d.Faults) > 0 {
		res.Fault = d.Faults[0]
		res.RecommendedAction = faults[d.Faults[0]].Fix
	}
	return res
}

// resolve removes a fault and puts the telemetry back to healthy values.
func resolve(d *Device, code string, at string) {
	i := slices.Index(d.Faults, code)
	if i < 0 {
		return
	}
	d.Faults = slices.Delete(d.Faults, i, i+1)
	t := &d.Telemetry
	switch code {
	case FaultOpticalLowRX:
		t.RxDBmTenths = -192
	case FaultWiFiChannelCongestion:
		t.WiFiChannel, t.WiFiNeighbours = 36, 3
	case FaultTVBoxStreamStall:
		t.StallsLastHour = 0
	case FaultProvisioningMismatch:
		t.ProvisionedMbit = t.ContractMbit
	}
	if len(d.Faults) == 0 && d.Status != "offline" {
		d.Status = "online"
	}
	d.LastSeen = at
}

// faultsFixedBy lists the device's faults an action resolves.
func faultsFixedBy(d *Device, action string) []string {
	var out []string
	for _, f := range d.Faults {
		if faults[f].Fix == action {
			out = append(out, f)
		}
	}
	return out
}
