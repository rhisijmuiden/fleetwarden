package peclient

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// System is the machine: WinPE on Windows, a fake in tests.
type System interface {
	// LoadDrivers loads the medium's WinPE drivers and (re)starts the network.
	LoadDrivers(ctx context.Context) (int, error)
	// WaitNetwork waits until an adapter has an address.
	WaitNetwork(ctx context.Context) error
	Hardware(ctx context.Context) (osdproto.Hardware, error)
	// Partition wipes the disk and returns the roots of the system and
	// Windows partitions (S:\ and W:\ on Windows).
	Partition(ctx context.Context, disk int, uefi bool) (sysRoot, winRoot string, err error)
	ApplyImage(ctx context.Context, image string, index int, winRoot string, progress func(pct int)) error
	ExtractCab(ctx context.Context, cab, dir string) error
	AddDrivers(ctx context.Context, winRoot, dir string) error
	MakeBootable(ctx context.Context, winRoot, sysRoot string, uefi bool) error
	Reboot() error
	Shell() error
}

// UI is the screen.
type UI interface {
	Header(cfg osdproto.Config, hw osdproto.Hardware, code string)
	Status(title, detail string)
	Progress(step string, pct int, detail string)
	ChooseProfile(profiles []osdproto.ProfileChoice) (int, bool)
	AskHostname(suggest string) string
	ChooseDisk(disks []osdproto.Disk) (int, bool)
	ConfirmErase(d osdproto.Disk, hostname string) bool
	// Countdown shows msg for secs seconds; false when the user cancelled.
	Countdown(msg string, secs int) bool
	// Failure shows an error and returns "retry", "shell" or "reboot".
	Failure(msg string) string
	T(key string, args ...any) string
}

// Runner carries out one boot.
type Runner struct {
	Cfg    osdproto.Config
	Client *Client
	Sys    System
	UI     UI
	// SelfUpdate replaces the running client when the server ships another
	// one; it returns only when no update was done.
	SelfUpdate func(ctx context.Context, sha string) error
	Poll       time.Duration
}

// ErrCanceled ends a run the user stopped.
var ErrCanceled = errors.New("canceled")

// Run does the whole boot and returns when the machine should restart.
func (r *Runner) Run(ctx context.Context) error {
	if r.Poll == 0 {
		r.Poll = 5 * time.Second
	}
	ui := r.UI
	ui.Status(ui.T("starting"), "")
	if n, err := r.Sys.LoadDrivers(ctx); err == nil && n > 0 {
		ui.Status(ui.T("starting"), ui.T("driversLoaded", n))
	}
	var hw osdproto.Hardware
	var hello osdproto.HelloResponse
	err := r.retry(ctx, func() error {
		ui.Status(ui.T("network"), "")
		if err := r.Sys.WaitNetwork(ctx); err != nil {
			return fmt.Errorf("%s: %w", ui.T("noNetwork"), err)
		}
		var err error
		if hw, err = r.Sys.Hardware(ctx); err != nil {
			return err
		}
		ui.Status(ui.T("connecting"), r.Cfg.Server)
		hello, err = r.Client.Hello(ctx, r.Cfg.BootKey, hw)
		if err != nil {
			var api *APIError
			if errors.As(err, &api) && api.Code == "invalid_boot_key" {
				return errors.New(ui.T("invalidKey"))
			}
			return fmt.Errorf("%s: %w", ui.T("serverUnreachable"), err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if r.SelfUpdate != nil && hello.ClientSHA256 != "" {
		if err := r.SelfUpdate(ctx, hello.ClientSHA256); err != nil {
			ui.Status(ui.T("updateFailed"), err.Error())
		}
	}
	ui.Header(r.Cfg, hw, hello.Code)

	st := osdproto.StatusResponse{State: hello.State, Message: hello.Message, Plan: hello.Plan}
	if st.State == osdproto.StateWizard {
		if st, err = r.wizard(ctx, hello, hw); err != nil {
			return err
		}
	}
	for {
		switch st.State {
		case osdproto.StateApproved, osdproto.StateInstalling:
			if st.Plan == nil {
				break
			}
			if hello.Known {
				if !ui.Countdown(ui.T("knownStart", st.Plan.Hostname), 15) {
					return ErrCanceled
				}
			}
			return r.retry(ctx, func() error { return r.install(ctx, st.Plan, hw) })
		case osdproto.StatePending, osdproto.StateWizard:
			msg := ui.T("waitApproval", hello.Code)
			if st.Message != "" {
				msg += "\n" + st.Message
			}
			ui.Status(ui.T("waiting"), msg)
		case osdproto.StateRejected, osdproto.StateCanceled:
			ui.Failure(ui.T("rejected"))
			return ErrCanceled
		case osdproto.StateCompleted, osdproto.StateRebooting:
			ui.Status(ui.T("done"), ui.T("removeMedium"))
			return nil
		default:
			msg := st.Message
			if msg == "" {
				msg = st.State
			}
			if ui.Failure(msg) == "shell" && r.Cfg.AllowShell {
				_ = r.Sys.Shell()
			}
			return errors.New(msg)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.Poll):
		}
		next, err := r.Client.Status(ctx)
		if err != nil {
			var api *APIError
			if errors.As(err, &api) && api.Status == 401 {
				ui.Failure(ui.T("sessionEnded"))
				return err
			}
			continue // the network may come back
		}
		st = next
	}
}

// retry runs fn until it succeeds or the user chooses to restart.
func (r *Runner) retry(ctx context.Context, fn func() error) error {
	for {
		err := fn()
		if err == nil || errors.Is(err, ErrCanceled) || ctx.Err() != nil {
			return err
		}
		switch r.UI.Failure(err.Error()) {
		case "retry":
			continue
		case "shell":
			if r.Cfg.AllowShell {
				_ = r.Sys.Shell()
			}
			continue
		default:
			return err
		}
	}
}

func (r *Runner) wizard(ctx context.Context, hello osdproto.HelloResponse, hw osdproto.Hardware) (osdproto.StatusResponse, error) {
	ui := r.UI
	for {
		i, ok := ui.ChooseProfile(hello.Profiles)
		if !ok {
			return osdproto.StatusResponse{}, ErrCanceled
		}
		p := hello.Profiles[i]
		name := ui.AskHostname(p.SuggestedHostname)
		if name == "" {
			continue
		}
		disks := InternalDisks(hw.Disks)
		if len(disks) == 0 {
			ui.Failure(ui.T("noDisk"))
			return osdproto.StatusResponse{}, ErrCanceled
		}
		disk := disks[0]
		if len(disks) > 1 {
			n, ok := ui.ChooseDisk(disks)
			if !ok {
				continue
			}
			disk = disks[n]
		}
		if !ui.ConfirmErase(disk, name) {
			continue
		}
		st, err := r.Client.Request(ctx, osdproto.InstallRequest{ProfileID: p.ID, Hostname: strings.ToUpper(name), DiskNum: disk.Number})
		if err != nil {
			var api *APIError
			if errors.As(err, &api) && api.Code == "invalid_hostname" {
				ui.Failure(ui.T("badHostname"))
				continue
			}
			if ui.Failure(err.Error()) == "retry" {
				continue
			}
			return st, err
		}
		return st, nil
	}
}

func (r *Runner) report(ctx context.Context, p osdproto.Progress) {
	_ = r.Client.Progress(ctx, p)
	r.UI.Progress(p.Step, p.Percent, p.Message)
}

// install carries out a plan.
func (r *Runner) install(ctx context.Context, plan *osdproto.Plan, hw osdproto.Hardware) (err error) {
	ui := r.UI
	step := "partition"
	defer func() {
		if err != nil {
			_ = r.Client.Progress(ctx, osdproto.Progress{Step: step, Error: err.Error()})
		}
	}()
	disk, err := ChooseDisk(hw.Disks, plan.Disk)
	if err != nil {
		return err
	}
	uefi := hw.Firmware != "bios"
	r.report(ctx, osdproto.Progress{Step: step, Message: ui.T("partitioning", disk.Number, HumanBytes(disk.SizeBytes))})
	sysRoot, winRoot, err := r.Sys.Partition(ctx, disk.Number, uefi)
	if err != nil {
		return err
	}
	work := filepath.Join(winRoot, "fwdeploy")
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}

	step = "download"
	image := filepath.Join(work, safeName(plan.Image.Name, "install.wim"))
	lastPct := -1
	err = r.Client.Download(ctx, plan.Image, image, func(done, total int64) {
		pct := 0
		if total > 0 {
			pct = int(done * 100 / total)
		}
		if pct != lastPct {
			lastPct = pct
			r.report(ctx, osdproto.Progress{Step: step, Percent: pct, Message: HumanBytes(done) + " / " + HumanBytes(total)})
		}
	})
	if err != nil {
		return err
	}

	step = "apply"
	r.report(ctx, osdproto.Progress{Step: step, Message: ui.T("applying")})
	lastPct = -1
	if err := r.Sys.ApplyImage(ctx, image, plan.ImageIndex, winRoot, func(pct int) {
		if pct != lastPct {
			lastPct = pct
			r.report(ctx, osdproto.Progress{Step: step, Percent: pct})
		}
	}); err != nil {
		return err
	}
	os.Remove(image)

	step = "drivers"
	for i, d := range plan.Drivers {
		r.report(ctx, osdproto.Progress{Step: step, Percent: i * 100 / len(plan.Drivers), Message: d.Name})
		pkg := filepath.Join(work, "drv-"+strconv.Itoa(i)+strings.ToLower(filepath.Ext(d.Name)))
		if err := r.Client.Download(ctx, d, pkg, nil); err != nil {
			return err
		}
		dir := filepath.Join(work, "drivers", strconv.Itoa(i))
		if strings.EqualFold(filepath.Ext(d.Name), ".cab") {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			err = r.Sys.ExtractCab(ctx, pkg, dir)
		} else {
			err = Unzip(pkg, dir, 8<<30)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
		if err := r.Sys.AddDrivers(ctx, winRoot, dir); err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
	}

	step = "finish"
	r.report(ctx, osdproto.Progress{Step: step, Message: ui.T("finishing")})
	scripts := filepath.Join(winRoot, "Windows", "Setup", "Scripts")
	panther := filepath.Join(winRoot, "Windows", "Panther")
	for _, d := range []string{scripts, panther} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := r.Client.Download(ctx, plan.AgentMSI, filepath.Join(scripts, safeName(plan.AgentMSI.Name, "fleetwarden-agent.msi")), nil); err != nil {
		return err
	}
	files := map[string]string{
		filepath.Join(panther, "unattend.xml"):              plan.Unattend,
		filepath.Join(scripts, "fleetwarden-install.cmd"):   plan.InstallScript,
		filepath.Join(scripts, "SetupComplete.cmd"):         plan.SetupComplete,
		filepath.Join(winRoot, "Windows", "fleetwarden.id"): hw.Serial + "\r\n",
	}
	for path, data := range files {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			return err
		}
	}
	if err := r.Sys.MakeBootable(ctx, winRoot, sysRoot, uefi); err != nil {
		return err
	}
	os.RemoveAll(work)

	step = "reboot"
	r.report(ctx, osdproto.Progress{Step: step, Percent: 100, Done: true})
	ui.Countdown(ui.T("restarting"), 10)
	return nil
}

// safeName keeps a file name from the server inside its folder.
func safeName(name, def string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == ".." || name == "/" || name == "" || strings.ContainsAny(name, `:/\`) {
		return def
	}
	return name
}

// Unzip extracts a zip, refusing paths outside dir and more than limit bytes.
func Unzip(path, dir string, limit int64) error {
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	var total int64
	for _, f := range z.File {
		name := filepath.FromSlash(strings.ReplaceAll(f.Name, `\`, "/"))
		dst := filepath.Join(root, name)
		if !strings.HasPrefix(dst, root+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe path %q in the zip", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(dst)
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
		if total += n; total > limit {
			return errors.New("the zip unpacks to more than the limit")
		}
	}
	return nil
}
