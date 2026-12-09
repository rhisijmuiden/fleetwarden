package osdeploy

import (
	"archive/zip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWindowsISO builds a small ISO with the layout of a Windows ISO: boot
// files, a boot.wim with two images and an install.wim with two editions.
func fakeWindowsISO(t *testing.T, tools Tools) string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "iso")
	for _, f := range []string{"bootmgr", "bootmgr.efi", "boot/etfsboot.com", "boot/bcd", "boot/bootfix.bin", "boot/boot.sdi",
		"efi/boot/bootx64.efi", "efi/microsoft/boot/bcd", "efi/microsoft/boot/efisys.bin", "efi/microsoft/boot/efisys_noprompt.bin", "setup.exe"} {
		p := filepath.Join(src, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		data := []byte("fake " + f)
		if strings.HasSuffix(f, ".bin") || strings.HasSuffix(f, ".com") {
			data = make([]byte, 4096) // El Torito images need a real size
		}
		os.WriteFile(p, data, 0o644)
	}
	pe := filepath.Join(root, "pe")
	os.MkdirAll(filepath.Join(pe, "Windows", "System32"), 0o755)
	os.WriteFile(filepath.Join(pe, "Windows", "System32", "startnet.cmd"), []byte("wpeinit"), 0o644)
	os.MkdirAll(filepath.Join(src, "sources"), 0o755)
	mustRun(t, tools.Wimlib, "capture", pe, filepath.Join(src, "sources", "boot.wim"), "Microsoft Windows PE")
	mustRun(t, tools.Wimlib, "append", pe, filepath.Join(src, "sources", "boot.wim"), "Microsoft Windows Setup")
	win := filepath.Join(root, "win")
	os.MkdirAll(filepath.Join(win, "Windows"), 0o755)
	os.WriteFile(filepath.Join(win, "Windows", "explorer.exe"), []byte("x"), 0o644)
	mustRun(t, tools.Wimlib, "capture", win, filepath.Join(src, "sources", "install.wim"), "Windows 11 Pro", "--flags=Professional")
	mustRun(t, tools.Wimlib, "append", win, filepath.Join(src, "sources", "install.wim"), "Windows 11 Enterprise", "--flags=Enterprise")
	iso := filepath.Join(root, "win.iso")
	_, err := run(ctx, tools.Xorriso, "-as", "mkisofs", "-J", "-joliet-long", "-o", iso, src)
	if err != nil {
		t.Fatal(err)
	}
	return iso
}

func mustRun(t *testing.T, bin string, args ...string) {
	t.Helper()
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", bin, args, err, out)
	}
}

func TestImportAndBuildMedia(t *testing.T) {
	tools := DefaultTools()
	if m := tools.Missing(); len(m) > 0 {
		t.Skipf("missing tools: %v", m)
	}
	ctx := context.Background()
	iso := fakeWindowsISO(t, tools)
	dir := filepath.Join(t.TempDir(), "source")
	res, err := tools.ImportISO(ctx, iso, dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.ImageFile != "sources/install.wim" || len(res.Editions) != 2 || res.Editions[1].Name != "Windows 11 Enterprise" || len(res.SHA256) != 64 {
		t.Fatalf("import: %+v", res)
	}

	// A WinPE driver package.
	drvZip := filepath.Join(t.TempDir(), "nic.zip")
	f, _ := os.Create(drvZip)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("nic/e1d.inf")
	w.Write([]byte("[Version]"))
	zw.Close()
	f.Close()

	client := filepath.Join(t.TempDir(), "fleetwarden-pe.exe")
	os.WriteFile(client, []byte("MZ client"), 0o644)
	out := t.TempDir()
	in := MediaInput{SourceDir: dir, Client: client, Config: []byte(`{"server":"https://fw.example"}`), WorkDir: filepath.Join(t.TempDir(), "work"),
		ISO: filepath.Join(out, "boot.iso"), ZIP: filepath.Join(out, "boot.zip"), Drivers: []DriverPackage{{ID: 7, FileName: "nic.zip", Path: drvZip}}}
	if err := tools.BuildMedia(ctx, in); err != nil {
		t.Fatal(err)
	}
	// The ISO holds the new boot.wim and the boot files, but no install image.
	ls, err := run(ctx, tools.Xorriso, "-indev", in.ISO, "-find", "/", "-type", "f")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/sources/boot.wim", "/bootmgr", "/efi/microsoft/boot/efisys_noprompt.bin"} {
		if !strings.Contains(ls, want) {
			t.Errorf("ISO lacks %s:\n%s", want, ls)
		}
	}
	for _, bad := range []string{"install.wim", "bootfix.bin", "setup.exe"} {
		if strings.Contains(ls, bad) {
			t.Errorf("ISO contains %s", bad)
		}
	}
	// boot.wim: one bootable image with the client, config, shell and driver.
	info, _ := run(ctx, tools.Wimlib, "info", filepath.Join(t.TempDir(), "x"))
	_ = info
	tmpWim := filepath.Join(t.TempDir(), "boot.wim")
	unzipOne(t, in.ZIP, "sources/boot.wim", tmpWim)
	dirOut, err := run(ctx, tools.Wimlib, "dir", tmpWim, "1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/fleetwarden/fleetwarden-pe.exe", "/fleetwarden/config.json", "/Windows/System32/winpeshl.ini",
		"/fleetwarden/drivers/7/nic/e1d.inf", "/Windows/System32/startnet.cmd"} {
		if !strings.Contains(dirOut, want) {
			t.Errorf("boot.wim lacks %s:\n%s", want, dirOut)
		}
	}
	wi, _ := run(ctx, tools.Wimlib, "info", tmpWim)
	if !strings.Contains(wi, "Boot Index:     1") || !strings.Contains(wi, "Microsoft Windows Setup") {
		t.Errorf("boot.wim info:\n%s", wi)
	}
}

func unzipOne(t *testing.T, zipPath, name, dst string) {
	t.Helper()
	z, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name == name {
			rc, _ := f.Open()
			out, _ := os.Create(dst)
			defer out.Close()
			if _, err := out.ReadFrom(rc); err != nil {
				t.Fatal(err)
			}
			rc.Close()
			return
		}
	}
	t.Fatalf("%s not in zip", name)
}

func TestUnzipRefusesTraversal(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../evil.inf")
	w.Write([]byte("x"))
	zw.Close()
	f.Close()
	if err := unzip(p, t.TempDir(), 1<<20); err == nil {
		t.Fatal("traversal accepted")
	}
}
