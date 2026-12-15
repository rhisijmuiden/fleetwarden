package intune

// Intune remote actions on a managed device (part 3). Every action needs the
// application permission DeviceManagementManagedDevices.PrivilegedOperations.All
// and answers 204 (learn.microsoft.com, "managedDevice resource type",
// v1.0: syncDevice, rebootNow, retire, wipe).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Remote actions.
const (
	ActionSync           = "sync"
	ActionReboot         = "reboot"
	ActionAutopilotReset = "autopilotReset"
	ActionRetire         = "retire"
	ActionWipe           = "wipe"
)

// ValidAction reports whether a is a remote action.
func ValidAction(a string) bool {
	switch a {
	case ActionSync, ActionReboot, ActionAutopilotReset, ActionRetire, ActionWipe:
		return true
	}
	return false
}

// DestructiveAction reports whether an action removes data or the device
// from management, so it must be confirmed.
func DestructiveAction(a string) bool {
	return a == ActionAutopilotReset || a == ActionRetire || a == ActionWipe
}

// wipeBody is the body of the wipe action. keepEnrollmentData keeps the
// provisioning data (RemoteWipe doWipePersistProvisionedData): with
// keepUserData false that is the Autopilot reset of the Intune admin center.
type wipeBody struct {
	KeepEnrollmentData bool `json:"keepEnrollmentData"`
	KeepUserData       bool `json:"keepUserData"`
}

// DeviceAction runs a remote action on a managed device.
func (c *Client) DeviceAction(ctx context.Context, managedDeviceID, action string) error {
	seg, err := segment(managedDeviceID)
	if err != nil {
		return err
	}
	var path string
	var body []byte
	switch action {
	case ActionSync:
		path = "/syncDevice"
	case ActionReboot:
		path = "/rebootNow"
	case ActionRetire:
		path = "/retire"
	case ActionWipe:
		path = "/wipe"
		body, _ = json.Marshal(wipeBody{})
	case ActionAutopilotReset:
		path = "/wipe"
		body, _ = json.Marshal(wipeBody{KeepEnrollmentData: true})
	default:
		return fmt.Errorf("unknown Intune action %q", action)
	}
	_, err = c.do(ctx, http.MethodPost, c.graph+managedDevicesPath+"/"+seg+path, body)
	return err
}
