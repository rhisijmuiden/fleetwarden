package agentproto

import "time"

// Windows Autopilot (Intune part 2): the agent reads the hardware hash that
// registers a device in Autopilot and sends it with the inventory. The hash
// identifies the hardware; the server keeps it out of every JSON answer.

// TypeAutopilotRequest (server -> agent) asks for a new reading of the
// hardware hash now, in the next inventory, regardless of the daily limit.
// It is the job kind of the contract, named like the other "read it now"
// messages (bios.request, security.request, server.request). Part 1 had no
// such message, so no released agent knows another name; an agent without
// part 2 ignores it like any unknown type.
const TypeAutopilotRequest = "autopilot.request"

// AutopilotInfo is one reading of the Autopilot data of a Windows device.
type AutopilotInfo struct {
	// Hash is DeviceHardwareData of MDM_DevDetail_Ext01 (base64), empty
	// when it could not be read.
	Hash string `json:"hash,omitempty"`
	// ProductID is the Windows product ID (Win32_OperatingSystem.SerialNumber).
	ProductID string `json:"productId,omitempty"`
	// EntraDeviceID is the device ID in Microsoft Entra, empty when the
	// device is not joined.
	EntraDeviceID string    `json:"entraDeviceId,omitempty"`
	CollectedAt   time.Time `json:"collectedAt"`
	// Error says in plain words why the hash is missing.
	Error string `json:"error,omitempty"`
}
