package auth

// Role is a FleetWarden role. Roles are fixed; local accounts get one assigned
// directly, Entra accounts get one through role mappings.
type Role string

// Built-in roles, from most to least privileged.
const (
	RoleAdministrator Role = "administrator"
	RoleTechnician    Role = "technician"
	RoleReadOnly      Role = "readonly"
)

// Permission is one capability checked by the API.
type Permission string

// Permissions.
const (
	PermDashboardView  Permission = "dashboard.view"
	PermDevicesView    Permission = "devices.view"
	PermDevicesManage  Permission = "devices.manage"
	PermUsersManage    Permission = "users.manage"
	PermSettingsManage Permission = "settings.manage"
	PermAuditView      Permission = "audit.view"
	PermSystemUpdate   Permission = "system.update"
	PermBackupManage   Permission = "backup.manage"
	PermGroupsManage   Permission = "groups.manage"
	PermAgentsManage   Permission = "agents.manage"   // agent releases and update rings
	PermPatchesManage  Permission = "patches.manage"  // patch policies
	PermPatchesApprove Permission = "patches.approve" // approve or decline updates
	PermSoftwareManage Permission = "software.manage" // the software library
	PermSoftwareDeploy Permission = "software.deploy" // install and uninstall software on devices
	PermRemoteControl  Permission = "remote.control"  // see and control a device's screen
	PermRemoteTerminal Permission = "remote.terminal" // open a terminal (root or SYSTEM shell) on a device
	PermReportsManage  Permission = "reports.manage"  // report schedules, compliance settings and alert rules
	PermAlertsManage   Permission = "alerts.manage"   // acknowledge alerts
	PermConfigManage   Permission = "config.manage"   // configurations: browser policies, registry values, scripts
	PermDriversManage  Permission = "drivers.manage"  // add driver and firmware updates to the repository
	PermSecurityKeys   Permission = "security.keys"   // show and rotate BitLocker recovery keys
	PermBIOSManage     Permission = "bios.manage"     // BIOS password policies; lock, unlock and change BIOS passwords
	PermBIOSPasswords  Permission = "bios.passwords"  // show stored BIOS passwords
	PermPowerControl   Permission = "power.control"   // wake, restart and shut down devices
	PermPowerManage    Permission = "power.manage"    // power schedules and Wake-on-LAN settings
	PermVulnsManage    Permission = "vulns.manage"    // vulnerability sources and accepted risks
	PermRemoteManage   Permission = "remote.manage"   // processes, services, event logs and files without taking over the screen
	PermAssetsManage   Permission = "assets.manage"   // owner, location and warranty of devices, software licences
	// The self-service catalog and its settings; handling the requests of users.
	PermSelfServiceManage Permission = "selfservice.manage"
	PermSelfServiceHandle Permission = "selfservice.handle"
	// OS deployment: Windows sources, boot media, profiles and drivers; and
	// registering machines and approving installs.
	PermOSDManage Permission = "osdeploy.manage"
	PermOSDDeploy Permission = "osdeploy.deploy"
	// Microsoft Intune: read the imported devices and their mapping; change
	// the connection settings and start a sync.
	PermIntuneView   Permission = "intune.view"
	PermIntuneManage Permission = "intune.manage"
	// Register devices in Windows Autopilot, change or remove their
	// registration and export hardware hashes (part 2).
	PermIntuneRegister Permission = "intune.register"
	// Intune remote actions (sync, restart, Autopilot reset, retire, wipe),
	// enrollment in Intune and policy ownership conflicts (part 3). Admin
	// only: most of these wipe or release a device.
	PermIntuneActions Permission = "intune.actions"
)

// Roles lists the roles in order of privilege.
var Roles = []Role{RoleAdministrator, RoleTechnician, RoleReadOnly}

var rolePermissions = map[Role][]Permission{
	RoleAdministrator: {PermDashboardView, PermDevicesView, PermDevicesManage, PermUsersManage, PermSettingsManage, PermAuditView, PermSystemUpdate, PermBackupManage, PermGroupsManage, PermAgentsManage, PermPatchesManage, PermPatchesApprove, PermSoftwareManage, PermSoftwareDeploy, PermRemoteControl, PermRemoteTerminal, PermReportsManage, PermAlertsManage, PermConfigManage, PermDriversManage, PermRemoteManage, PermAssetsManage, PermVulnsManage, PermPowerControl, PermPowerManage, PermSecurityKeys, PermBIOSManage, PermBIOSPasswords, PermSelfServiceManage, PermSelfServiceHandle, PermOSDManage, PermOSDDeploy, PermIntuneView, PermIntuneManage, PermIntuneRegister, PermIntuneActions},
	RoleTechnician:    {PermDashboardView, PermDevicesView, PermDevicesManage, PermPatchesApprove, PermSoftwareDeploy, PermRemoteControl, PermAlertsManage, PermRemoteManage, PermAssetsManage, PermPowerControl, PermSecurityKeys, PermBIOSPasswords, PermSelfServiceHandle, PermOSDDeploy, PermIntuneView, PermIntuneRegister},
	RoleReadOnly:      {PermDashboardView, PermDevicesView, PermIntuneView},
}

// ValidRole reports whether r is a known role.
func ValidRole(r Role) bool {
	_, ok := rolePermissions[r]
	return ok
}

// PermissionsOf returns the permissions of a role.
func PermissionsOf(r Role) []Permission { return rolePermissions[r] }

// Has reports whether role r grants p.
func (r Role) Has(p Permission) bool {
	for _, q := range rolePermissions[r] {
		if q == p {
			return true
		}
	}
	return false
}

// Rank returns the privilege rank: lower is more privileged; unknown roles rank last.
func (r Role) Rank() int {
	for i, q := range Roles {
		if q == r {
			return i
		}
	}
	return len(Roles)
}
