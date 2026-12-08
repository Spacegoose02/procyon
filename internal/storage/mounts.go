package storage

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Mount is one mounted filesystem from /proc/self/mounts.
type Mount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	FSType   string `json:"fstype"`
	ReadOnly bool   `json:"readOnly"`
	Usage    *Usage `json:"usage,omitempty"`
	System   bool   `json:"system"`  // part of the OS, can't be unmounted here
	Managed  bool   `json:"managed"` // mounted by Procyon under MountRoot
	AtBoot   bool   `json:"atBoot"`  // has a Procyon line in fstab
	Device   string `json:"device"`  // partition name (sdb1) when it's a block device
	// Unmountable is set for mounts under /mnt or /media that aren't system mounts.
	Unmountable bool `json:"unmountable"`
	// Pool names the pool role (disk1, parity1, the merged pool) if any.
	Pool string `json:"pool,omitempty"`
}

// realFS are the filesystem types listed on the Mounts tab. Pseudo
// filesystems (proc, cgroup, overlay, tmpfs, ...) are left out.
var realFS = []string{
	"ext2", "ext3", "ext4", "xfs", "btrfs", "zfs", "vfat", "exfat", "ntfs", "ntfs3", "fuseblk", "f2fs", "jfs", "reiserfs",
	"iso9660", "udf", "fuse.mergerfs", "nfs", "nfs4", "cifs", "smb3", "fuse.sshfs", "fuse.rclone",
}

// unescapeMount decodes the octal escapes the kernel uses in mount paths.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var v int
			if _, err := fmt.Sscanf(s[i+1:i+4], "%3o", &v); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ParseMounts reads /proc/self/mounts content and keeps real filesystems.
// Docker's bind mounts of the same device show up once per target, which is
// fine: each target is a separate place on disk.
func ParseMounts(content string) []Mount {
	var out []Mount
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || !slices.Contains(realFS, f[2]) {
			continue
		}
		target := unescapeMount(f[1])
		// Container and snap internals.
		if strings.HasPrefix(target, "/var/lib/docker/") || strings.HasPrefix(target, "/snap/") || strings.HasPrefix(target, "/run/") {
			continue
		}
		opts := strings.Split(f[3], ",")
		out = append(out, Mount{
			Source: unescapeMount(f[0]), Target: target, FSType: f[2],
			ReadOnly: slices.Contains(opts, "ro"), System: isSystemMount(target),
		})
	}
	return out
}

var (
	reMountName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	reUUID      = regexp.MustCompile(`^[A-Za-z0-9-]{4,64}$`)
)

// ValidMountName checks the folder name used under MountRoot.
func ValidMountName(n string) error {
	if !reMountName.MatchString(n) || n == "." || n == ".." {
		return errors.New("mount name must be 1-64 letters, digits, _ . - and start with a letter or digit")
	}
	return nil
}

// fstabTag marks the lines Procyon owns in /etc/fstab. Other lines are
// never touched.
const fstabTag = "# procyon"

// fstabLine renders a Procyon fstab line. nofail keeps the server booting
// when the disk is missing, and fsck pass 0 skips boot-time checks.
func fstabLine(uuid, target string) string {
	return fmt.Sprintf("UUID=%s %s auto defaults,nofail,x-systemd.device-timeout=15s 0 0 %s", uuid, escapeFstab(target), fstabTag)
}

func escapeFstab(s string) string {
	r := strings.NewReplacer(" ", `\040`, "\t", `\011`, `\`, `\134`)
	return r.Replace(s)
}

// FstabSet returns content with Procyon's line for target replaced (or
// removed when uuid is empty). Lines not tagged by Procyon are kept as is.
func FstabSet(content, target, uuid string) string {
	line := ""
	if uuid != "" {
		line = fstabLine(uuid, target)
	}
	return FstabSetLine(content, target, line)
}

// FstabSetLine replaces Procyon's line for target with line (which must end
// in fstabTag), or removes it when line is empty.
func FstabSetLine(content, target, line string) string {
	var lines []string
	if strings.TrimSpace(content) == "" {
		content = ""
	}
	for _, l := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if content == "" {
			break
		}
		if strings.HasSuffix(strings.TrimSpace(l), fstabTag) {
			f := strings.Fields(l)
			if len(f) > 1 && unescapeMount(f[1]) == target {
				continue
			}
		}
		lines = append(lines, l)
	}
	if line != "" {
		lines = append(lines, line)
	}
	out := strings.Join(lines, "\n")
	if out != "" {
		out += "\n"
	}
	return out
}

// FstabTargets lists the mountpoints that have a Procyon line.
func FstabTargets(content string) []string {
	var out []string
	for _, l := range strings.Split(content, "\n") {
		if strings.HasSuffix(strings.TrimSpace(l), fstabTag) {
			if f := strings.Fields(l); len(f) > 1 {
				out = append(out, unescapeMount(f[1]))
			}
		}
	}
	return out
}

// writeAtomic writes a file through a temp file and rename, keeping mode.
func writeAtomic(path string, b []byte, mode os.FileMode) error {
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".procyon-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
