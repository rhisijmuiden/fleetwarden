package agentproto

import "time"

// Microsoft Intune (part 3): enrollment in Intune, the MDM state the agent
// reports and the policy areas Intune takes over from FleetWarden.

// Policy areas. FleetWarden and Intune can both enforce them; the server
// decides per area who does (report, fleetwarden or intune).
const (
	AreaWindowsUpdate  = "windowsUpdate"
	AreaBitLocker      = "bitlocker"
	AreaDefender       = "defender"
	AreaFirewall       = "firewall"
	AreaConfigurations = "configurations" // every other configuration type
	AreaBrowsers       = "browsers"
)

// IntuneAreas lists the policy areas in display order.
var IntuneAreas = []string{AreaWindowsUpdate, AreaBitLocker, AreaDefender, AreaFirewall, AreaConfigurations, AreaBrowsers}

// ValidIntuneArea reports whether a is a known policy area.
func ValidIntuneArea(a string) bool {
	for _, v := range IntuneAreas {
		if v == a {
			return true
		}
	}
	return false
}

// MDMInfo is the MDM enrollment of a Windows device, sent with the
// inventory while the module intune is on.
type MDMInfo struct {
	// Enrolled: an enrollment of the provider "MS DM Server" (Intune).
	Enrolled   bool       `json:"enrolled"`
	Provider   string     `json:"provider,omitempty"`
	UPN        string     `json:"upn,omitempty"`
	EnrolledAt *time.Time `json:"enrolledAt,omitempty"`
	// PolicyAreas are the areas for which MDM policies are present
	// (PolicyManager current\device providers).
	PolicyAreas []string `json:"policyAreas,omitempty"`
	// Enforced are the areas FleetWarden configures on this device (also
	// while they are paused because Intune owns them); the server shows a
	// conflict where they meet PolicyAreas.
	Enforced []string `json:"enforced,omitempty"`
}

// Messages of the enrollment.
const (
	// TypeIntuneEnroll (server -> agent) starts an enrollment job.
	TypeIntuneEnroll = "intune.enroll"
	// TypeIntuneEnrollStatus (agent -> server) reports its progress.
	TypeIntuneEnrollStatus = "intune.enroll.status"
)

// Enrollment methods the agent carries out.
const (
	EnrollMDM            = "mdm"             // automatic MDM enrollment of an Entra joined device
	EnrollAutopilotReset = "autopilot-reset" // reset Windows, Autopilot takes over in OOBE
)

// Enrollment steps and states.
const (
	EnrollStepPolicySet = "policy-set"
	EnrollStepEnrolling = "enrolling"
	EnrollStepEnrolled  = "enrolled"
	EnrollStepWiping    = "wiping"

	EnrollRunning  = "running"
	EnrollEnrolled = "enrolled"
	EnrollError    = "error"
)

// IntuneEnroll asks the agent to run an enrollment job.
type IntuneEnroll struct {
	JobID  int64  `json:"jobId"`
	Method string `json:"method"`
}

// IntuneEnrollStatus is the progress of a job. Error is in plain words; with
// Status running it is a passing problem (no user signed in yet). ErrorCode
// is a stable code next to it (EnrollErr...), for the UI to translate.
type IntuneEnrollStatus struct {
	JobID     int64  `json:"jobId"`
	Status    string `json:"status"`
	Step      string `json:"step"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
}

// Error codes of an enrollment job. The agent sends the first group; the
// server sets the others.
const (
	EnrollErrUnsupported     = "unsupported_platform" // no enrollment on this system
	EnrollErrJobRunning      = "job_running"          // another job runs on the device
	EnrollErrUnknownMethod   = "unknown_method"
	EnrollErrNotEntraJoined  = "not_entra_joined"
	EnrollErrPolicy          = "policy_failed" // could not set the MDM enrollment policy
	EnrollErrStart           = "start_failed"  // could not start the enrollment task
	EnrollErrAgentTimeout    = "enroll_timeout"
	EnrollErrNoUser          = "no_user"               // event 76, 0x82aa0008: no Entra user signed in
	EnrollErrUserScope       = "user_scope"            // 0x8018002b: MDM user scope or UPN
	EnrollErrRestricted      = "enrollment_restricted" // 0x80180014: enrollment restriction
	EnrollErrOtherMDM        = "other_mdm"             // 0x8018000a: enrolled in another MDM
	EnrollErrBlocked         = "mdm_blocked"           // 0x80180026: MDM enrollment blocked
	EnrollErrFailed          = "enroll_failed"         // another automatic enrollment failure
	EnrollErrWipeDenied      = "wipe_access_denied"
	EnrollErrWipeUnavailable = "wipe_unavailable"
	EnrollErrWipeFailed      = "wipe_failed"

	EnrollErrOffline         = "offline" // the device went offline before the job reached it
	EnrollErrTimeout         = "timeout" // the server gave up on the job
	EnrollErrNoSerial        = "no_serial"
	EnrollErrHostname        = "invalid_hostname"
	EnrollErrOSDRegistered   = "osd_registration_exists"
	EnrollErrOSDRegistration = "osd_registration_failed"
)

// ValidEnrollErrorCode reports whether c is "" or a known error code.
func ValidEnrollErrorCode(c string) bool {
	switch c {
	case "", EnrollErrUnsupported, EnrollErrJobRunning, EnrollErrUnknownMethod, EnrollErrNotEntraJoined, EnrollErrPolicy,
		EnrollErrStart, EnrollErrAgentTimeout, EnrollErrNoUser, EnrollErrUserScope, EnrollErrRestricted, EnrollErrOtherMDM,
		EnrollErrBlocked, EnrollErrFailed, EnrollErrWipeDenied, EnrollErrWipeUnavailable, EnrollErrWipeFailed,
		EnrollErrOffline, EnrollErrTimeout, EnrollErrNoSerial, EnrollErrHostname, EnrollErrOSDRegistered, EnrollErrOSDRegistration:
		return true
	}
	return false
}
