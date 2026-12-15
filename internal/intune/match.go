package intune

import (
	"sort"
	"strings"
	"time"
)

// Device is one row of the import: an Intune managed device and/or an
// Autopilot identity with the same serial number, and the FleetWarden
// device it matches. The JSON form is the API contract.
type Device struct {
	ID int64 `json:"id"`
	// Key identifies the row between syncs: the normalized serial number, or
	// "intune:<id>" / "autopilot:<id>" when the serial number is unusable.
	Key               string     `json:"-"`
	Serial            string     `json:"serial"`
	IntuneID          string     `json:"intuneId"`
	AutopilotID       string     `json:"autopilotId"`
	AzureADDeviceID   string     `json:"azureAdDeviceId"`
	DeviceName        string     `json:"deviceName"`
	Manufacturer      string     `json:"manufacturer"`
	Model             string     `json:"model"`
	OSVersion         string     `json:"osVersion"`
	ComplianceState   string     `json:"complianceState"`
	ManagementAgent   string     `json:"managementAgent"`
	UserPrincipalName string     `json:"userPrincipalName"`
	LastSyncDateTime  *time.Time `json:"lastSyncDateTime"`
	EnrolledDateTime  *time.Time `json:"enrolledDateTime"`
	GroupTag          string     `json:"groupTag"`
	EnrollmentState   string     `json:"enrollmentState"`
	// AssignedUser is the user assigned in Autopilot (part 2).
	AssignedUser  string `json:"assignedUser"`
	FleetDeviceID string `json:"fleetDeviceId"`
}

// junkSerials are placeholders that firmware reports instead of a serial.
var junkSerials = map[string]bool{
	"":                       true,
	"0":                      true,
	"DEFAULT STRING":         true,
	"TO BE FILLED BY O.E.M.": true,
	"SYSTEM SERIAL NUMBER":   true,
}

// NormalSerial returns the serial number in the form used for matching
// (ASCII whitespace trimmed, ASCII upper case), or "" when it is a
// placeholder. The database function intune_serial_key (migration 0057)
// computes the same for FleetWarden devices; keep the two in step.
// Only ASCII is folded so the database result does not depend on its locale.
func NormalSerial(s string) string {
	s = strings.Trim(s, " \t\n\v\f\r")
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	s = string(b)
	if junkSerials[s] {
		return ""
	}
	return s
}

// realTime drops Graph's "never" value (0001-01-01).
func realTime(t *time.Time) *time.Time {
	if t == nil || t.Year() <= 1 {
		return nil
	}
	return t
}

func newer(a, b *time.Time) bool {
	if a == nil {
		return false
	}
	return b == nil || a.After(*b)
}

// Merge combines managed devices and Autopilot identities into one row per
// serial number. When Intune has several managed devices with the same
// serial (re-enrolments), the one that synced last wins.
func Merge(managed []ManagedDevice, autopilot []AutopilotDevice) []Device {
	rows := map[string]*Device{}
	for _, m := range managed {
		key := NormalSerial(m.SerialNumber)
		if key == "" {
			key = "intune:" + m.ID
		}
		last := realTime(m.LastSyncDateTime)
		if cur, ok := rows[key]; ok && !newer(last, cur.LastSyncDateTime) {
			continue
		}
		rows[key] = &Device{
			Key: key, Serial: strings.TrimSpace(m.SerialNumber), IntuneID: m.ID, AzureADDeviceID: m.AzureADDeviceID,
			DeviceName: m.DeviceName, Manufacturer: m.Manufacturer, Model: m.Model, OSVersion: m.OSVersion,
			ComplianceState: m.ComplianceState, ManagementAgent: m.ManagementAgent, UserPrincipalName: m.UserPrincipalName,
			LastSyncDateTime: last, EnrolledDateTime: realTime(m.EnrolledDateTime),
		}
	}
	for _, a := range autopilot {
		key := NormalSerial(a.SerialNumber)
		if key == "" {
			key = "autopilot:" + a.ID
		}
		d, ok := rows[key]
		if !ok {
			d = &Device{Key: key, Serial: strings.TrimSpace(a.SerialNumber), Manufacturer: a.Manufacturer, Model: a.Model,
				AzureADDeviceID: a.AzureActiveDirectoryDeviceID}
			rows[key] = d
		}
		d.AutopilotID, d.GroupTag, d.EnrollmentState, d.AssignedUser = a.ID, a.GroupTag, a.EnrollmentState, a.UserPrincipalName
		if d.AzureADDeviceID == "" {
			d.AzureADDeviceID = a.AzureActiveDirectoryDeviceID
		}
	}
	out := make([]Device, 0, len(rows))
	for _, d := range rows {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Matching to FleetWarden devices happens in the database when rows are
// read (store.ListIntuneDevices and friends): a row belongs to the device
// whose intune_serial_key(serial) equals its Key; when several devices share
// a serial, the one seen most recently wins (then the lowest id). Part 2:
// a row no device matches by serial matches the device whose Entra device ID
// (reported by the agent) equals the row's AzureADDeviceID.
