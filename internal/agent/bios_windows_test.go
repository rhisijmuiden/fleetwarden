//go:build windows

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// TestBIOSWindows runs the real BIOS scripts. GitHub's runners are virtual
// machines without a vendor interface, so this checks that the scripts run
// and answer "no interface" instead of failing, and that the password
// script reads its input from standard input.
func TestBIOSWindows(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rep, err := collectBIOS(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("vendor %q interface %q admin %v settings %d errors %v", rep.Vendor, rep.Interface, rep.AdminPassword, len(rep.Settings), rep.Errors)
	if rep.Interface == "" && rep.AdminPassword != nil {
		t.Errorf("password state without an interface: %+v", rep)
	}
	if rep.Interface != "" {
		// Never touch the password of a real managed BIOS from a test.
		t.Skip("this machine has a BIOS management interface")
	}
	res := runBIOSAction(ctx, agentproto.BIOSAction{ID: 1, Action: agentproto.BIOSSetPassword, New: "bcdf2345ghjk"})
	t.Logf("set password: %+v", res)
	if res.OK || res.Code != agentproto.BIOSCodeNoInterface {
		t.Errorf("set password on a machine without an interface: %+v", res)
	}
	res = runBIOSAction(ctx, agentproto.BIOSAction{ID: 2, Action: agentproto.BIOSSetSettings,
		Settings: []agentproto.BIOSSettingValue{{Name: "UsbBootSupport", Value: "Disabled"}}})
	t.Logf("set settings: %+v", res)
	if res.OK || res.Code != agentproto.BIOSCodeNoInterface {
		t.Errorf("set settings on a machine without an interface: %+v", res)
	}
}
