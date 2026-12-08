package ups

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// USBDevice is a USB device that looks like a UPS.
type USBDevice struct {
	VendorID  string `json:"vendorId"`
	ProductID string `json:"productId"`
	Maker     string `json:"maker"`
	Product   string `json:"product"`
	Serial    string `json:"serial,omitempty"`
	Driver    string `json:"driver"` // the NUT driver to try
}

// upsVendors are USB vendor ids of UPS makers, with the NUT driver that
// usually fits. A few generic chips (Cypress, ST) are only counted when the
// product name says UPS.
var upsVendors = map[string]struct{ maker, driver string }{
	"051d": {"APC", "usbhid-ups"},
	"0764": {"CyberPower", "usbhid-ups"},
	"0463": {"Eaton / MGE", "usbhid-ups"},
	"09ae": {"Tripp Lite", "usbhid-ups"},
	"050d": {"Belkin", "usbhid-ups"},
	"10af": {"Liebert", "usbhid-ups"},
	"0d9f": {"Powercom", "usbhid-ups"},
	"06da": {"Phoenixtec", "usbhid-ups"},
	"2b2d": {"Salicru", "usbhid-ups"},
	"0001": {"Fry's / Megatec", "nutdrv_qx"},
	"0665": {"Megatec (INNO TECH)", "nutdrv_qx"},
	"0592": {"Powerware", "bcmxcp_usb"},
	"04d8": {"Riello", "riello_usb"},
}

// generic chips that need "UPS" in the product name.
var genericVendors = map[string]string{"04b4": "nutdrv_qx", "0483": "usbhid-ups", "2341": "usbhid-ups"}

// DetectUSB lists UPS-like devices under sysRoot (/sys/bus/usb/devices).
func DetectUSB(sysRoot string) []USBDevice {
	ents, _ := os.ReadDir(sysRoot)
	var res []USBDevice
	seen := map[string]bool{}
	for _, e := range ents {
		dir := filepath.Join(sysRoot, e.Name())
		vid := strings.ToLower(readTrim(filepath.Join(dir, "idVendor")))
		pid := strings.ToLower(readTrim(filepath.Join(dir, "idProduct")))
		if vid == "" || pid == "" {
			continue // an interface, not a device
		}
		d := USBDevice{VendorID: vid, ProductID: pid, Maker: readTrim(filepath.Join(dir, "manufacturer")),
			Product: readTrim(filepath.Join(dir, "product")), Serial: readTrim(filepath.Join(dir, "serial"))}
		if v, ok := upsVendors[vid]; ok {
			d.Driver = v.driver
			if d.Maker == "" {
				d.Maker = v.maker
			}
		} else if drv, ok := genericVendors[vid]; ok && looksLikeUPS(d.Product) {
			d.Driver = drv
		} else if looksLikeUPS(d.Product) || looksLikeUPS(d.Maker) {
			d.Driver = "usbhid-ups"
		} else {
			continue
		}
		key := vid + ":" + pid + ":" + d.Serial
		if seen[key] {
			continue
		}
		seen[key] = true
		res = append(res, d)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].VendorID+res[i].ProductID < res[j].VendorID+res[j].ProductID })
	return res
}

func looksLikeUPS(s string) bool {
	u := " " + strings.ToUpper(s) + " "
	for _, w := range []string{" UPS", "UPS ", "BACK-UPS", "SMART-UPS", "UNINTERRUPTIBLE", "POWER SUPPLY"} {
		if strings.Contains(u, w) {
			return true
		}
	}
	return false
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
