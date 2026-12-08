package storage

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Health is the S.M.A.R.T. summary shown on each disk card.
type Health struct {
	// Status is ok, warning, failing, standby (spun down, not woken to
	// check) or unknown (smartctl missing or the disk doesn't report).
	Status       string   `json:"status"`
	Temp         int      `json:"temp,omitempty"` // °C, 0 = unknown
	PowerOnHours int64    `json:"powerOnHours,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	Error        string   `json:"error,omitempty"`
}

// Attr is one ATA S.M.A.R.T. attribute.
type Attr struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Value      int    `json:"value"`
	Worst      int    `json:"worst"`
	Thresh     int    `json:"thresh"`
	Raw        string `json:"raw"`
	Prefailure bool   `json:"prefailure"`
	WhenFailed string `json:"whenFailed,omitempty"` // "", now, past
	Watch      bool   `json:"watch"`                // a key health attribute
}

// SelfTest is one entry of the self-test log.
type SelfTest struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Passed bool   `json:"passed"`
	Hours  int64  `json:"hours"`
}

// SmartReport is the full S.M.A.R.T. view of one disk.
type SmartReport struct {
	Health
	Model        string      `json:"model,omitempty"`
	Serial       string      `json:"serial,omitempty"`
	Firmware     string      `json:"firmware,omitempty"`
	Protocol     string      `json:"protocol,omitempty"` // ATA, NVMe, SCSI
	RotationRate int         `json:"rotationRate,omitempty"`
	PowerCycles  int64       `json:"powerCycles,omitempty"`
	Attributes   []Attr      `json:"attributes,omitempty"`
	NVMe         []NVMeField `json:"nvme,omitempty"`
	SelfTests    []SelfTest  `json:"selfTests,omitempty"`
	TestRunning  string      `json:"testRunning,omitempty"`
	Remaining    int         `json:"remaining,omitempty"` // % left of the running test
	Messages     []string    `json:"messages,omitempty"`
}

// NVMeField is one NVMe health log value, already formatted.
type NVMeField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Bad   bool   `json:"bad,omitempty"`
}

// watchAttrs are the ATA attributes whose raw value should stay at zero.
// They are the ones Backblaze found best predict failure.
var watchAttrs = map[int]string{
	5:   "reallocated sectors",
	187: "reported uncorrectable errors",
	188: "command timeouts",
	197: "pending sectors",
	198: "offline uncorrectable sectors",
}

type smartJSON struct {
	Smartctl struct {
		ExitStatus int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName       string `json:"model_name"`
	SerialNumber    string `json:"serial_number"`
	FirmwareVersion string `json:"firmware_version"`
	RotationRate    int    `json:"rotation_rate"`
	SmartStatus     *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature struct {
		Current int `json:"current"`
	} `json:"temperature"`
	PowerOnTime struct {
		Hours int64 `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount int64 `json:"power_cycle_count"`
	AtaAttrs        struct {
		Table []struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Value      int    `json:"value"`
			Worst      int    `json:"worst"`
			Thresh     int    `json:"thresh"`
			WhenFailed string `json:"when_failed"`
			Flags      struct {
				Prefailure bool `json:"prefailure"`
			} `json:"flags"`
			Raw struct {
				Value  int64  `json:"value"`
				String string `json:"string"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	AtaData struct {
		SelfTest struct {
			Status struct {
				Value            int    `json:"value"`
				String           string `json:"string"`
				RemainingPercent int    `json:"remaining_percent"`
			} `json:"status"`
		} `json:"self_test"`
	} `json:"ata_smart_data"`
	AtaSelfTestLog struct {
		Standard struct {
			Table []struct {
				Type struct {
					String string `json:"string"`
				} `json:"type"`
				Status struct {
					String string `json:"string"`
					Passed *bool  `json:"passed"`
				} `json:"status"`
				LifetimeHours int64 `json:"lifetime_hours"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	NVMeLog *struct {
		CriticalWarning      int     `json:"critical_warning"`
		Temperature          int     `json:"temperature"`
		AvailableSpare       int     `json:"available_spare"`
		AvailableSpareThresh int     `json:"available_spare_threshold"`
		PercentageUsed       int     `json:"percentage_used"`
		DataUnitsRead        float64 `json:"data_units_read"`
		DataUnitsWritten     float64 `json:"data_units_written"`
		PowerCycles          int64   `json:"power_cycles"`
		PowerOnHours         int64   `json:"power_on_hours"`
		UnsafeShutdowns      int64   `json:"unsafe_shutdowns"`
		MediaErrors          int64   `json:"media_errors"`
		NumErrLogEntries     int64   `json:"num_err_log_entries"`
	} `json:"nvme_smart_health_information_log"`
	NVMeSelfTestLog struct {
		Current struct {
			Value  int    `json:"value"`
			String string `json:"string"`
		} `json:"current_self_test_operation"`
		Completion int `json:"current_self_test_completion_percent"`
		Table      []struct {
			Code struct {
				String string `json:"string"`
			} `json:"self_test_code"`
			Result struct {
				Value  int    `json:"value"`
				String string `json:"string"`
			} `json:"self_test_result"`
			PowerOnHours int64 `json:"power_on_hours"`
		} `json:"table"`
	} `json:"nvme_self_test_log"`
}

// ParseSmart reads `smartctl -j` output. smartctl's exit status is a bit
// mask where most bits report disk problems, not command failures, so the
// JSON is read whatever the exit status was.
func ParseSmart(b []byte) (SmartReport, error) {
	var j smartJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return SmartReport{}, fmt.Errorf("reading smartctl output: %w", err)
	}
	r := SmartReport{
		Model: j.ModelName, Serial: j.SerialNumber, Firmware: j.FirmwareVersion,
		Protocol: j.Device.Protocol, RotationRate: j.RotationRate, PowerCycles: j.PowerCycleCount,
	}
	for _, m := range j.Smartctl.Messages {
		r.Messages = append(r.Messages, m.String)
		up := strings.ToUpper(m.String)
		if strings.Contains(up, "STANDBY") || strings.Contains(up, "SLEEP") {
			r.Status = "standby"
		}
	}
	if r.Status == "standby" {
		return r, nil
	}
	// Bit 0 or 1: the command line was bad or the device couldn't be opened.
	if j.Smartctl.ExitStatus&3 != 0 {
		r.Status = "unknown"
		r.Error = strings.Join(r.Messages, " ")
		if r.Error == "" {
			r.Error = "smartctl couldn't read this disk"
		}
		return r, nil
	}
	r.Temp = j.Temperature.Current
	r.PowerOnHours = j.PowerOnTime.Hours
	failing := j.SmartStatus != nil && !j.SmartStatus.Passed

	for _, a := range j.AtaAttrs.Table {
		raw := a.Raw.String
		if raw == "" {
			raw = fmt.Sprint(a.Raw.Value)
		}
		_, watch := watchAttrs[a.ID]
		r.Attributes = append(r.Attributes, Attr{
			ID: a.ID, Name: strings.ReplaceAll(a.Name, "_", " "), Value: a.Value, Worst: a.Worst, Thresh: a.Thresh,
			Raw: raw, Prefailure: a.Flags.Prefailure, WhenFailed: a.WhenFailed, Watch: watch,
		})
		if watch && a.Raw.Value > 0 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%d %s", a.Raw.Value, watchAttrs[a.ID]))
		}
		if a.WhenFailed == "now" && a.Flags.Prefailure {
			failing = true
			r.Warnings = append(r.Warnings, strings.ReplaceAll(a.Name, "_", " ")+" is below its failure threshold")
		}
	}
	if s := j.AtaData.SelfTest.Status; s.Value>>4 == 0xF {
		// Upper nibble 15 means a self-test is in progress.
		r.TestRunning = s.String
		r.Remaining = s.RemainingPercent
	}
	for i, t := range j.AtaSelfTestLog.Standard.Table {
		if i == 5 {
			break
		}
		passed := t.Status.Passed != nil && *t.Status.Passed
		r.SelfTests = append(r.SelfTests, SelfTest{Type: t.Type.String, Status: t.Status.String, Passed: passed, Hours: t.LifetimeHours})
	}

	if n := j.NVMeLog; n != nil {
		if r.Temp == 0 {
			r.Temp = n.Temperature
		}
		if r.PowerOnHours == 0 {
			r.PowerOnHours = n.PowerOnHours
		}
		if r.PowerCycles == 0 {
			r.PowerCycles = n.PowerCycles
		}
		spareLow := n.AvailableSpareThresh > 0 && n.AvailableSpare <= n.AvailableSpareThresh
		r.NVMe = []NVMeField{
			{Name: "Critical warning", Value: fmt.Sprintf("0x%02x", n.CriticalWarning), Bad: n.CriticalWarning != 0},
			{Name: "Available spare", Value: fmt.Sprintf("%d%% (threshold %d%%)", n.AvailableSpare, n.AvailableSpareThresh), Bad: spareLow},
			{Name: "Wear (percentage used)", Value: fmt.Sprintf("%d%%", n.PercentageUsed), Bad: n.PercentageUsed >= 90},
			{Name: "Data read", Value: tb(n.DataUnitsRead)},
			{Name: "Data written", Value: tb(n.DataUnitsWritten)},
			{Name: "Unsafe shutdowns", Value: fmt.Sprint(n.UnsafeShutdowns)},
			{Name: "Media errors", Value: fmt.Sprint(n.MediaErrors), Bad: n.MediaErrors > 0},
			{Name: "Error log entries", Value: fmt.Sprint(n.NumErrLogEntries)},
		}
		if n.CriticalWarning != 0 {
			failing = true
			r.Warnings = append(r.Warnings, "the drive reports a critical warning")
		}
		if n.MediaErrors > 0 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%d media errors", n.MediaErrors))
		}
		if spareLow {
			r.Warnings = append(r.Warnings, "spare capacity is at or below its threshold")
		}
		if n.PercentageUsed >= 90 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%d%% of rated wear used", n.PercentageUsed))
		}
		if op := j.NVMeSelfTestLog.Current; op.Value != 0 {
			r.TestRunning = op.String
			r.Remaining = 100 - j.NVMeSelfTestLog.Completion
		}
		for i, t := range j.NVMeSelfTestLog.Table {
			if i == 5 {
				break
			}
			r.SelfTests = append(r.SelfTests, SelfTest{Type: t.Code.String, Status: t.Result.String, Passed: t.Result.Value == 0, Hours: t.PowerOnHours})
		}
	}

	switch {
	case failing:
		r.Status = "failing"
	case len(r.Warnings) > 0:
		r.Status = "warning"
	case j.SmartStatus != nil:
		r.Status = "ok"
	default:
		r.Status = "unknown"
		if r.Error == "" {
			r.Error = "This disk doesn't report S.M.A.R.T. health (common for virtual disks and some USB enclosures)."
		}
	}
	return r, nil
}

// tb formats NVMe data units (1000 × 512 bytes each).
func tb(units float64) string {
	b := units * 512000
	switch {
	case b >= 1e12:
		return fmt.Sprintf("%.2f TB", b/1e12)
	default:
		return fmt.Sprintf("%.1f GB", b/1e9)
	}
}
