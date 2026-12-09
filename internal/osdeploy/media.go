package osdeploy

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Tools are the external programs. Tests may point them elsewhere.
type Tools struct {
	Wimlib     string // wimlib-imagex (Debian package wimtools)
	Xorriso    string // xorriso
	SevenZip   string // 7z (Debian package 7zip or p7zip-full)
	Cabextract string // cabextract
}

// DefaultTools finds the programs on PATH.
func DefaultTools() Tools {
	t := Tools{Wimlib: "wimlib-imagex", Xorriso: "xorriso", SevenZip: "7z", Cabextract: "cabextract"}
	if _, err := exec.LookPath("7z"); err != nil {
		if _, err := exec.LookPath("7zz"); err == nil {
			t.SevenZip = "7zz"
		}
	}
	return t
}

// Missing lists the programs that are not installed.
func (t Tools) Missing() []string {
	var out []string
	for name, bin := range map[string]string{"wimtools": t.Wimlib, "xorriso": t.Xorriso, "7zip": t.SevenZip, "cabextract": t.Cabextract} {
		if _, err := exec.LookPath(bin); err != nil {
			out = append(out, name)
		}
	}
	return out
}

func run(ctx context.Context, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if len(msg) > 600 {
			msg = "..." + msg[len(msg)-600:]
		}
		return out.String(), fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, msg)
	}
	return out.String(), nil
}

// ---- importing a Windows ISO ----

// Source layout inside a source directory.
const (
	BootWIM = "sources/boot.wim"
)

// bootFiles are the parts of a Windows ISO a boot medium needs, besides boot.wim.
var bootFiles = []string{"bootmgr", "bootmgr.efi", "boot", "efi"}

// ImportResult describes an unpacked Windows ISO.
type ImportResult struct {
	ImageFile string // sources/install.wim or sources/install.esd, relative
	ImageSize int64
	SHA256    string
	Editions  []store.OSDEdition
	Arch      string
	Build     string
}

// ImportISO unpacks the boot files, boot.wim and the install image of a
// Windows ISO into dir and reads the editions.
func (t Tools) ImportISO(ctx context.Context, iso, dir string) (ImportResult, error) {
	var res ImportResult
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return res, err
	}
	args := []string{"x", "-y", "-bd", "-o" + dir, iso}
	args = append(args, bootFiles...)
	args = append(args, "sources/boot.wim", "sources/install.wim", "sources/install.esd")
	if _, err := run(ctx, t.SevenZip, args...); err != nil {
		return res, err
	}
	// A crafted ISO must not leave links that point outside the folder.
	if err := onlyPlainFiles(dir); err != nil {
		return res, err
	}
	// 7-Zip keeps the case of the ISO; some ISOs use upper case names.
	if err := normalizeCase(dir); err != nil {
		return res, err
	}
	if _, err := os.Stat(filepath.Join(dir, BootWIM)); err != nil {
		return res, errors.New("this ISO has no sources/boot.wim; use a Windows 10, 11 or Server installation ISO")
	}
	for _, name := range []string{"sources/install.wim", "sources/install.esd"} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil {
			res.ImageFile, res.ImageSize = name, fi.Size()
			break
		}
	}
	if res.ImageFile == "" {
		return res, errors.New("this ISO has no sources/install.wim or install.esd (a split install.swm is not supported)")
	}
	eds, err := t.Editions(ctx, filepath.Join(dir, res.ImageFile))
	if err != nil {
		return res, err
	}
	if len(eds) == 0 {
		return res, errors.New("the install image has no editions")
	}
	res.Editions, res.Arch, res.Build = eds, eds[0].Arch, eds[0].Build
	sum, err := fileSHA256(filepath.Join(dir, res.ImageFile))
	if err != nil {
		return res, err
	}
	res.SHA256 = sum
	return res, nil
}

// onlyPlainFiles fails when dir holds anything but regular files and folders.
func onlyPlainFiles(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return fmt.Errorf("the ISO contains a link or special file (%s); use an original Windows ISO", filepath.Base(p))
		}
		return nil
	})
}

// normalizeCase renames the top levels the medium builder looks for to lower case.
func normalizeCase(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		low := strings.ToLower(e.Name())
		if low != e.Name() {
			if err := os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, low)); err != nil {
				return err
			}
		}
		if e.IsDir() && low == "sources" {
			if err := normalizeCase(filepath.Join(dir, low)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Editions lists the images of a WIM or ESD.
func (t Tools) Editions(ctx context.Context, wim string) ([]store.OSDEdition, error) {
	out, err := run(ctx, t.Wimlib, "info", wim)
	if err != nil {
		return nil, err
	}
	return ParseWimInfo(out), nil
}

// ParseWimInfo reads the "Available Images" part of wimlib-imagex info.
func ParseWimInfo(out string) []store.OSDEdition {
	var eds []store.OSDEdition
	var cur *store.OSDEdition
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if key == "Index" {
			n, err := strconv.Atoi(val)
			if err != nil {
				continue
			}
			eds = append(eds, store.OSDEdition{Index: n})
			cur = &eds[len(eds)-1]
			continue
		}
		if cur == nil {
			continue
		}
		switch key {
		case "Name":
			cur.Name = val
		case "Description":
			cur.Description = val
		case "Edition ID":
			cur.Edition = val
		case "Architecture":
			cur.Arch = val
		case "Build":
			cur.Build = val
		case "Languages":
			cur.Languages = val
		case "Total Bytes":
			cur.Size, _ = strconv.ParseInt(val, 10, 64)
		}
	}
	return eds
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- building a boot medium ----

// DriverPackage is a .zip or .cab with .inf drivers for WinPE.
type DriverPackage struct {
	ID       int64
	FileName string
	Path     string
}

// MediaInput is what goes into a boot medium.
type MediaInput struct {
	SourceDir string // an imported source: boot files and sources/boot.wim
	Client    string // fleetwarden-pe.exe
	Config    []byte // config.json
	Drivers   []DriverPackage
	WorkDir   string // scratch space, removed afterwards
	ISO       string // output .iso
	ZIP       string // output .zip (for a FAT32 USB stick)
	VolumeID  string
}

// WinPEShell is winpeshl.ini: WinPE starts the network stack and then the
// client instead of a command prompt.
const WinPEShell = "[LaunchApps]\r\n%SYSTEMROOT%\\System32\\wpeinit.exe\r\nX:\\fleetwarden\\fleetwarden-pe.exe\r\n"

// BuildMedia makes the ISO and the ZIP.
func (t Tools) BuildMedia(ctx context.Context, in MediaInput) error {
	stage := filepath.Join(in.WorkDir, "stage")
	overlay := filepath.Join(in.WorkDir, "overlay")
	defer os.RemoveAll(in.WorkDir)
	for _, d := range []string{stage, overlay} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	for _, name := range bootFiles {
		src := filepath.Join(in.SourceDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := copyTree(src, filepath.Join(stage, name)); err != nil {
			return err
		}
	}
	// bootfix.bin makes BIOS machines ask "press any key to boot from CD".
	_ = os.Remove(filepath.Join(stage, "boot", "bootfix.bin"))
	if _, err := os.Stat(filepath.Join(stage, "efi", "microsoft", "boot", "bcd")); err != nil {
		if _, err := os.Stat(filepath.Join(stage, "boot", "bcd")); err != nil {
			return errors.New("the source has no boot configuration (boot/bcd)")
		}
	}

	// WinPE: index 2 of boot.wim is "Windows Setup" (WinPE with the setup
	// components, which brings more drivers and tools); index 1 is plain WinPE.
	if err := os.MkdirAll(filepath.Join(stage, "sources"), 0o750); err != nil {
		return err
	}
	srcWim := filepath.Join(in.SourceDir, BootWIM)
	eds, err := t.Editions(ctx, srcWim)
	if err != nil {
		return err
	}
	index := "1"
	if len(eds) >= 2 {
		index = "2"
	}
	dstWim := filepath.Join(stage, BootWIM)
	if _, err := run(ctx, t.Wimlib, "export", srcWim, index, dstWim, "--boot"); err != nil {
		return err
	}

	// The overlay: client, configuration, shell and WinPE drivers.
	fw := filepath.Join(overlay, "fleetwarden")
	if err := os.MkdirAll(filepath.Join(fw, "drivers"), 0o750); err != nil {
		return err
	}
	if err := copyFile(in.Client, filepath.Join(fw, "fleetwarden-pe.exe")); err != nil {
		return fmt.Errorf("the WinPE client: %w", err)
	}
	if err := os.WriteFile(filepath.Join(fw, "config.json"), in.Config, 0o640); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(overlay, "Windows", "System32"), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(overlay, "Windows", "System32", "winpeshl.ini"), []byte(WinPEShell), 0o640); err != nil {
		return err
	}
	for _, d := range in.Drivers {
		if err := t.ExtractDriver(ctx, d.Path, d.FileName, filepath.Join(fw, "drivers", strconv.FormatInt(d.ID, 10))); err != nil {
			return fmt.Errorf("driver %s: %w", d.FileName, err)
		}
	}
	// "add" merges the overlay into the image root.
	if _, err := run(ctx, t.Wimlib, "update", dstWim, "1", "--command=add '"+overlay+"' /"); err != nil {
		return err
	}

	// The ISO boots on BIOS (El Torito etfsboot.com) and UEFI (efisys image).
	vol := in.VolumeID
	if vol == "" {
		vol = "FLEETWARDEN"
	}
	args := []string{"-as", "mkisofs", "-iso-level", "3", "-full-iso9660-filenames", "-J", "-joliet-long", "-volid", vol}
	if fileExists(filepath.Join(stage, "boot", "etfsboot.com")) {
		args = append(args, "-b", "boot/etfsboot.com", "-no-emul-boot", "-boot-load-size", "8", "-hide", "boot.catalog")
	}
	if efi := pickEFIImage(stage); efi != "" {
		args = append(args, "-eltorito-alt-boot", "-e", efi, "-no-emul-boot")
	}
	args = append(args, "-o", in.ISO, stage)
	if in.ISO != "" {
		if _, err := run(ctx, t.Xorriso, args...); err != nil {
			return err
		}
	}
	if in.ZIP != "" {
		if err := zipTree(stage, in.ZIP); err != nil {
			return err
		}
	}
	return nil
}

// pickEFIImage returns the UEFI El Torito image, preferring the one that
// boots without "press any key".
func pickEFIImage(stage string) string {
	for _, name := range []string{"efisys_noprompt_ex.bin", "efisys_noprompt.bin", "efisys_ex.bin", "efisys.bin"} {
		rel := "efi/microsoft/boot/" + name
		if fileExists(filepath.Join(stage, rel)) {
			return rel
		}
	}
	return ""
}

// ExtractDriver unpacks a .zip or .cab driver package into dir.
func (t Tools) ExtractDriver(ctx context.Context, path, name, dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".zip":
		return unzip(path, dir, 4<<30)
	case ".cab":
		_, err := run(ctx, t.Cabextract, "-q", "-d", dir, path)
		return err
	}
	return fmt.Errorf("unsupported driver package %s", name)
}

// unzip extracts a zip, refusing paths outside dir and more than limit bytes.
func unzip(path, dir string, limit int64) error {
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	var total int64
	root, _ := filepath.Abs(dir)
	for _, f := range z.File {
		name := filepath.FromSlash(strings.ReplaceAll(f.Name, `\`, "/"))
		dst := filepath.Join(root, name)
		if !strings.HasPrefix(dst, root+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe path %q in the zip", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o750); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(rc, limit-total+1))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		total += n
		if total > limit {
			return errors.New("the zip unpacks to more than the limit")
		}
	}
	return nil
}

func zipTree(root, dst string) error {
	f, err := os.Create(dst + ".tmp")
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		hdr := &zip.FileHeader{Name: filepath.ToSlash(rel), Method: zip.Deflate}
		if strings.HasSuffix(strings.ToLower(rel), ".wim") {
			hdr.Method = zip.Store // already compressed
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := os.Open(p)
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(w, src)
		return err
	})
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst + ".tmp")
		return err
	}
	return os.Rename(dst+".tmp", dst)
}

func copyTree(src, dst string) error {
	fi, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return copyFile(src, dst)
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// FileSHA256 hashes a file.
func FileSHA256(path string) (string, error) { return fileSHA256(path) }
