// Package gpu detects GPUs that can be handed to containers.
package gpu

import (
	"os"
	"os/exec"
	"path/filepath"
)

// Info describes which GPU vendors are usable on this host.
type Info struct {
	Nvidia        bool `json:"nvidia"`
	NvidiaRuntime bool `json:"nvidiaRuntime"` // nvidia-container-toolkit installed
	DRI           bool `json:"dri"`           // /dev/dri exists (Intel QuickSync / AMD VAAPI)
	AMDCompute    bool `json:"amdCompute"`    // /dev/kfd exists (ROCm)
}

// Detect inspects the host.
func Detect() Info {
	var i Info
	if _, err := exec.LookPath("nvidia-smi"); err == nil {
		i.Nvidia = true
	} else if m, _ := filepath.Glob("/dev/nvidia[0-9]*"); len(m) > 0 {
		i.Nvidia = true
	}
	if _, err := exec.LookPath("nvidia-container-runtime"); err == nil {
		i.NvidiaRuntime = true
	} else if _, err := exec.LookPath("nvidia-ctk"); err == nil {
		i.NvidiaRuntime = true
	}
	if _, err := os.Stat("/dev/dri"); err == nil {
		i.DRI = true
	}
	if _, err := os.Stat("/dev/kfd"); err == nil {
		i.AMDCompute = true
	}
	return i
}
