//go:build windows

package peclient

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// WinPE is the System on a real machine.
type WinPE struct {
	// DriverDir holds the medium's WinPE drivers (X:\fleetwarden\drivers).
	DriverDir string
	// Work is a writable folder in the RAM disk.
	Work string
	Log  io.Writer
}

var (
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemFirmwareTable  = kernel32.NewProc("GetSystemFirmwareTable")
	procGetFirmwareType         = kernel32.NewProc("GetFirmwareType")
	procGlobalMemoryStatusEx    = kernel32.NewProc("GlobalMemoryStatusEx")
	errNoAddress                = errors.New("no network address yet")
	sys32                       = filepath.Join(os.Getenv("SystemRoot"), "System32")
	ioctlDiskGetLengthInfo      = uint32(0x7405C)
	ioctlStorageQueryProperty   = uint32(0x2D1400)
	firmwareTableProviderRSMB   = uint32('R')<<24 | uint32('S')<<16 | uint32('M')<<8 | uint32('B')
	firmwareTypeUEFI            = uint32(2)
	storageDeviceProperty       = uint32(0)
	propertyStandardQuery       = uint32(0)
	storageDeviceDescriptorSize = 1024
)

func (w *WinPE) run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if w.Log != nil {
		fmt.Fprintf(w.Log, "> %s %s\n%s\n", name, strings.Join(args, " "), out.String())
	}
	if err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 800 {
			msg = "..." + msg[len(msg)-800:]
		}
		return out.String(), fmt.Errorf("%s: %w\n%s", filepath.Base(name), err, msg)
	}
	return out.String(), nil
}

// LoadDrivers loads every .inf under DriverDir with drvload, then starts the
// network again so a network driver that just arrived gets an address.
func (w *WinPE) LoadDrivers(ctx context.Context) (int, error) {
	var infs []string
	_ = filepath.WalkDir(w.DriverDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.EqualFold(filepath.Ext(p), ".inf") {
			infs = append(infs, p)
		}
		return nil
	})
	loaded := 0
	for _, inf := range infs {
		if _, err := w.run(ctx, filepath.Join(sys32, "drvload.exe"), inf); err == nil {
			loaded++
		}
	}
	_, _ = w.run(ctx, filepath.Join(sys32, "wpeutil.exe"), "InitializeNetwork")
	return loaded, nil
}

// WaitNetwork waits up to two minutes for an IPv4 address that is not
// link-local.
func (w *WinPE) WaitNetwork(ctx context.Context) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		if hasAddress() {
			return nil
		}
		if time.Now().After(deadline) {
			return errNoAddress
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func hasAddress() bool {
	ifs, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if ip4 := ipn.IP.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() {
					return true
				}
			}
		}
	}
	return false
}

// Hardware reads SMBIOS, the network adapters, the firmware type, memory and disks.
func (w *WinPE) Hardware(ctx context.Context) (osdproto.Hardware, error) {
	hw := osdproto.Hardware{Firmware: "bios"}
	if sm, err := readSMBIOS(); err == nil {
		hw.Manufacturer, hw.Model, hw.Serial, hw.UUID = sm.Manufacturer, sm.Product, sm.Serial, sm.UUID
	}
	var ft uint32
	if r, _, _ := procGetFirmwareType.Call(uintptr(unsafe.Pointer(&ft))); r != 0 && ft == firmwareTypeUEFI {
		hw.Firmware = "uefi"
	}
	hw.MACs = physicalMACs()
	hw.MemoryBytes = totalMemory()
	hw.Disks = listDisks()
	return hw, nil
}

func readSMBIOS() (SMBIOSSystem, error) {
	n, _, _ := procGetSystemFirmwareTable.Call(uintptr(firmwareTableProviderRSMB), 0, 0, 0)
	if n == 0 {
		return SMBIOSSystem{}, errors.New("no SMBIOS table")
	}
	buf := make([]byte, n)
	got, _, _ := procGetSystemFirmwareTable.Call(uintptr(firmwareTableProviderRSMB), 0, uintptr(unsafe.Pointer(&buf[0])), n)
	if got == 0 || got > n {
		return SMBIOSSystem{}, errors.New("reading SMBIOS failed")
	}
	return ParseSMBIOS(buf[:got])
}

// physicalMACs lists Ethernet and Wi-Fi adapters, wired first.
func physicalMACs() []string {
	size := uint32(15000)
	var buf []byte
	var first *windows.IpAdapterAddresses
	for i := 0; i < 3; i++ {
		buf = make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_ALL_INTERFACES, 0, first, &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
		first = nil
	}
	var wired, wifi []string
	for a := first; a != nil; a = a.Next {
		if a.PhysicalAddressLength != 6 {
			continue
		}
		mac := net.HardwareAddr(a.PhysicalAddress[:6]).String()
		switch a.IfType {
		case windows.IF_TYPE_ETHERNET_CSMACD:
			wired = append(wired, mac)
		case windows.IF_TYPE_IEEE80211:
			wifi = append(wifi, mac)
		}
	}
	return append(wired, wifi...)
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func totalMemory() int64 {
	m := memoryStatusEx{Length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0
	}
	return int64(m.TotalPhys)
}

var busNames = map[uint32]string{1: "SCSI", 2: "ATAPI", 3: "ATA", 7: "USB", 8: "RAID", 9: "iSCSI", 10: "SAS", 11: "SATA",
	12: "SD", 13: "MMC", 14: "Virtual", 15: "Virtual", 16: "Spaces", 17: "NVMe", 18: "SCM", 19: "UFS"}

func listDisks() []osdproto.Disk {
	var out []osdproto.Disk
	for n := 0; n < 32; n++ {
		path, _ := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\PhysicalDrive%d`, n))
		h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			continue
		}
		d := osdproto.Disk{Number: n}
		var length int64
		var ret uint32
		if windows.DeviceIoControl(h, ioctlDiskGetLengthInfo, nil, 0, (*byte)(unsafe.Pointer(&length)), 8, &ret, nil) == nil {
			d.SizeBytes = length
		}
		query := make([]byte, 12)
		binary.LittleEndian.PutUint32(query[0:], storageDeviceProperty)
		binary.LittleEndian.PutUint32(query[4:], propertyStandardQuery)
		desc := make([]byte, storageDeviceDescriptorSize)
		if windows.DeviceIoControl(h, ioctlStorageQueryProperty, &query[0], uint32(len(query)), &desc[0], uint32(len(desc)), &ret, nil) == nil && ret >= 32 {
			d.Removable = desc[10] != 0
			d.Bus = busNames[binary.LittleEndian.Uint32(desc[28:])]
			str := func(off uint32) string {
				if off == 0 || int(off) >= int(ret) {
					return ""
				}
				end := bytes.IndexByte(desc[off:ret], 0)
				if end < 0 {
					end = int(ret - off)
				}
				return strings.TrimSpace(string(desc[off : int(off)+end]))
			}
			d.Model = strings.TrimSpace(str(binary.LittleEndian.Uint32(desc[12:])) + " " + str(binary.LittleEndian.Uint32(desc[16:])))
		}
		windows.CloseHandle(h)
		out = append(out, d)
	}
	return out
}

// Partition wipes the disk with diskpart.
func (w *WinPE) Partition(ctx context.Context, disk int, uefi bool) (string, string, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return "", "", err
	}
	sys, win, err := FreeLetters(mask)
	if err != nil {
		return "", "", err
	}
	script := filepath.Join(w.Work, "diskpart.txt")
	if err := os.WriteFile(script, []byte(DiskpartScript(disk, uefi, sys, win)), 0o600); err != nil {
		return "", "", err
	}
	if _, err := w.run(ctx, filepath.Join(sys32, "diskpart.exe"), "/s", script); err != nil {
		return "", "", err
	}
	return sys + `:\`, win + `:\`, nil
}

// ApplyImage runs DISM and follows its percentages.
func (w *WinPE) ApplyImage(ctx context.Context, image string, index int, winRoot string, progress func(int)) error {
	cmd := exec.CommandContext(ctx, filepath.Join(sys32, "dism.exe"), "/Apply-Image", "/ImageFile:"+image,
		fmt.Sprintf("/Index:%d", index), "/ApplyDir:"+winRoot)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	var tail bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, err := pr.Read(buf)
			if n > 0 {
				chunk := string(buf[:n])
				tail.WriteString(chunk)
				if tail.Len() > 8192 {
					tail.Next(tail.Len() - 4096)
				}
				if pct, ok := DismPercent(chunk); ok {
					progress(pct)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	err := cmd.Run()
	pw.Close()
	<-done
	if err != nil {
		return fmt.Errorf("dism: %w\n%s", err, strings.TrimSpace(tail.String()))
	}
	return nil
}

// ExtractCab unpacks a cabinet with expand.exe.
func (w *WinPE) ExtractCab(ctx context.Context, cab, dir string) error {
	_, err := w.run(ctx, filepath.Join(sys32, "expand.exe"), "-F:*", cab, dir)
	return err
}

// AddDrivers injects the .inf drivers under dir into the applied image.
func (w *WinPE) AddDrivers(ctx context.Context, winRoot, dir string) error {
	_, err := w.run(ctx, filepath.Join(sys32, "dism.exe"), "/Image:"+winRoot, "/Add-Driver", "/Driver:"+dir, "/Recurse")
	return err
}

// MakeBootable writes the boot files to the system partition.
func (w *WinPE) MakeBootable(ctx context.Context, winRoot, sysRoot string, uefi bool) error {
	fw := "BIOS"
	if uefi {
		fw = "UEFI"
	}
	_, err := w.run(ctx, filepath.Join(sys32, "bcdboot.exe"), filepath.Join(winRoot, "Windows"), "/s", strings.TrimSuffix(sysRoot, `\`), "/f", fw)
	return err
}

// Reboot restarts the machine.
func (w *WinPE) Reboot() error {
	_, err := w.run(context.Background(), filepath.Join(sys32, "wpeutil.exe"), "reboot")
	return err
}

// Shell opens a command prompt in the console until it is closed with exit.
func (w *WinPE) Shell() error {
	cmd := exec.Command(filepath.Join(sys32, "cmd.exe"))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// EnableVT turns on ANSI escape sequences in the console.
func EnableVT() {
	for _, h := range []windows.Handle{windows.Stdout, windows.Stderr} {
		var mode uint32
		if windows.GetConsoleMode(h, &mode) == nil {
			_ = windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
		}
	}
	_ = windows.SetConsoleOutputCP(65001)
}
