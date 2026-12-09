package peclient

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// ---- SMBIOS ----

// SMBIOSSystem is the system information structure (type 1).
type SMBIOSSystem struct {
	Manufacturer string
	Product      string
	Serial       string
	UUID         string
}

// ParseSMBIOS reads type 1 from the raw table GetSystemFirmwareTable('RSMB')
// returns: an 8-byte header (calling method, major, minor, DMI revision,
// length) followed by the structures.
func ParseSMBIOS(raw []byte) (SMBIOSSystem, error) {
	var out SMBIOSSystem
	if len(raw) < 8 {
		return out, fmt.Errorf("short SMBIOS data")
	}
	major, minor := raw[1], raw[2]
	n := int(binary.LittleEndian.Uint32(raw[4:8]))
	data := raw[8:]
	if n < len(data) {
		data = data[:n]
	}
	for len(data) >= 4 {
		typ, length := data[0], int(data[1])
		if length < 4 || length > len(data) {
			break
		}
		formatted := data[:length]
		// The strings follow, ended by a double NUL.
		rest := data[length:]
		end := 0
		for end+1 < len(rest) && !(rest[end] == 0 && rest[end+1] == 0) {
			end++
		}
		var strs []string
		if end > 0 {
			strs = strings.Split(string(rest[:end]), "\x00")
		}
		str := func(off int) string {
			if off >= len(formatted) {
				return ""
			}
			i := int(formatted[off])
			if i == 0 || i > len(strs) {
				return ""
			}
			return strings.TrimSpace(strs[i-1])
		}
		if typ == 1 {
			out.Manufacturer, out.Product, out.Serial = str(4), str(5), str(7)
			if length >= 0x18 {
				out.UUID = smbiosUUID(formatted[8:24], major, minor)
			}
			return out, nil
		}
		if typ == 127 {
			break
		}
		skip := length + end + 2
		if skip > len(data) {
			break
		}
		data = data[skip:]
	}
	return out, fmt.Errorf("no system information in SMBIOS")
}

// smbiosUUID formats the UUID; from SMBIOS 2.6 the first three fields are
// little-endian, which is what Windows shows.
func smbiosUUID(b []byte, major, minor byte) string {
	allSame := true
	for _, c := range b {
		allSame = allSame && (c == b[0])
	}
	if allSame && (b[0] == 0 || b[0] == 0xff) {
		return ""
	}
	u := make([]byte, 16)
	copy(u, b)
	if major > 2 || (major == 2 && minor >= 6) {
		u[0], u[1], u[2], u[3] = b[3], b[2], b[1], b[0]
		u[4], u[5] = b[5], b[4]
		u[6], u[7] = b[7], b[6]
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

// ---- disks ----

// ChooseDisk picks the target disk: the requested one, or else the first
// fixed internal disk (never USB or removable, never smaller than 30 GB).
func ChooseDisk(disks []osdproto.Disk, want int) (osdproto.Disk, error) {
	if want >= 0 {
		for _, d := range disks {
			if d.Number == want {
				if d.Removable || strings.EqualFold(d.Bus, "usb") {
					return d, fmt.Errorf("disk %d is a USB or removable disk", want)
				}
				return d, nil
			}
		}
		return osdproto.Disk{}, fmt.Errorf("disk %d was not found", want)
	}
	for _, d := range InternalDisks(disks) {
		return d, nil
	}
	return osdproto.Disk{}, fmt.Errorf("no internal disk of at least 30 GB was found; a storage driver may be missing")
}

// InternalDisks are the disks Windows may go on, by number.
func InternalDisks(disks []osdproto.Disk) []osdproto.Disk {
	var out []osdproto.Disk
	for _, d := range disks {
		if d.Removable || strings.EqualFold(d.Bus, "usb") || strings.EqualFold(d.Bus, "sd") || strings.EqualFold(d.Bus, "virtual") || d.SizeBytes < 30<<30 {
			continue
		}
		out = append(out, d)
	}
	return out
}

// DiskpartScript wipes a disk and makes the system and Windows partitions:
// GPT with EFI and MSR partitions on UEFI, MBR with an active system
// partition on BIOS.
func DiskpartScript(disk int, uefi bool, sys, win string) string {
	lines := []string{fmt.Sprintf("select disk %d", disk), "clean"}
	if uefi {
		lines = append(lines,
			"convert gpt",
			"create partition efi size=260",
			`format quick fs=fat32 label="System"`,
			"assign letter="+sys,
			"create partition msr size=16",
			"create partition primary",
			`format quick fs=ntfs label="Windows"`,
			"assign letter="+win,
		)
	} else {
		lines = append(lines,
			"convert mbr",
			"create partition primary size=500",
			`format quick fs=ntfs label="System"`,
			"assign letter="+sys,
			"active",
			"create partition primary",
			`format quick fs=ntfs label="Windows"`,
			"assign letter="+win,
		)
	}
	lines = append(lines, "exit")
	return strings.Join(lines, "\r\n") + "\r\n"
}

// FreeLetters returns two free drive letters from a GetLogicalDrives mask,
// preferring S and W.
func FreeLetters(mask uint32) (string, string, error) {
	free := func(l byte) bool { return mask&(1<<(l-'A')) == 0 }
	var got []string
	for _, l := range []byte("SWTUVRQPONMLKJIHG") {
		if free(l) {
			got = append(got, string(l))
			if len(got) == 2 {
				return got[0], got[1], nil
			}
		}
	}
	return "", "", fmt.Errorf("no free drive letters")
}

var dismPct = regexp.MustCompile(`(\d{1,3})(?:[.,]\d)?%`)

// DismPercent finds the last percentage in a chunk of DISM output.
func DismPercent(s string) (int, bool) {
	m := dismPct.FindAllStringSubmatch(s, -1)
	if len(m) == 0 {
		return 0, false
	}
	v, err := strconv.Atoi(m[len(m)-1][1])
	if err != nil || v > 100 {
		return 0, false
	}
	return v, true
}

// HumanBytes formats a size.
func HumanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n/1024)
}
