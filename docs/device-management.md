# Device management (BIOS)

*Nederlands: [device-management.nl.md](device-management.nl.md)*

Open **Device management** in the menu to see, for every device, whether its
BIOS can be managed from Windows, whether a BIOS administrator password is set
and whether FleetWarden knows it. Each device also has a **BIOS** tab with the
password state, the stored passwords and the BIOS settings the firmware reports.

FleetWarden uses the management interface the vendor builds into the firmware.
No vendor tool needs to be installed.

| Vendor | Interface | Supported models | First password from Windows |
|---|---|---|---|
| Dell | WMI `root\dcim\sysman` | business models released from 2018 (Latitude, OptiPlex, Precision, Pro) | yes |
| HP | WMI `root\HP\InstrumentedBIOS` | business models (EliteBook, ProBook, EliteDesk, Z) | yes, unless HP Sure Admin is on |
| Lenovo | WMI `root\wmi` (`Lenovo_*`) | ThinkPad, ThinkCentre, ThinkStation | **no**: change and remove only |

Virtual machines, consumer models and other vendors show **Not supported**.
Linux is not supported yet.

The agent reads the BIOS after every inventory and when you click **Read now**.

## States

- **Locked**: an administrator password is set and FleetWarden has it.
- **Open**: no administrator password.
- **Unknown password**: a password is set that FleetWarden does not have
  (set by hand in the BIOS setup, or before FleetWarden managed the device).
- **Not supported**: no management interface was found.

## Actions

Needs the **bios.manage** permission (administrators).

- **Lock**: sets a BIOS administrator password.
- **Change password**: replaces the password in use.
- **Unlock**: removes the password.
- **Take over password**: you enter the password the device has now, once.
  FleetWarden uses it to replace it with a password it manages. Use this for
  devices with an unknown password, and for Lenovo devices: Lenovo only allows
  the first supervisor password to be set in the BIOS setup (F1 at start-up).

The new password follows the group's policy: the group password when the group
has one, otherwise a unique random password. An action for an offline device
waits until it connects (up to 7 days).

## Password policy per device group

Under **Device management > Password policies** every device group gets one of:

| Policy | What FleetWarden does |
|---|---|
| Not managed | Nothing. You can still lock and unlock devices by hand. |
| Unique per device | Every device gets its own random password of 12 characters (letters and digits that read and type without doubt on QWERTY, QWERTZ and AZERTY). Optionally changed every N days. |
| Shared group password | All devices get the password you enter (8 to 32 characters). Changing it puts the new one on every device. |
| Open | The passwords FleetWarden knows are removed. |

FleetWarden checks every minute and changes online devices that do not match,
50 at a time. It never touches a device with an unknown password or a Lenovo
without a first password: take those over by hand. After a failed change it
waits a day before trying that device again.

## Passwords

Passwords are stored encrypted with the server's secret key (like BitLocker
recovery keys) and are sent to a device only inside an action, over the signed
agent connection. On Windows the agent gives them to PowerShell on standard
input, so they never appear on a command line. Agents never send a password
back.

**Device management > Passwords** lists the stored passwords. Showing one needs
the **bios.passwords** permission (administrators and technicians), asks for a
reason and is written to the audit log. A shared group password is only visible
to users of the group it belongs to, also after the device moved.

A new password is stored *before* it goes to the device, as **Being set**. When
the device confirms, it becomes **In use** and the previous one **Replaced**.
If the outcome never arrives (the device restarted during the change), the
action shows **Outcome unknown** and both passwords stay available: try the one
in use first, then the one being set, and take the device over with the one
that works.

## Limits

- HP Sure Admin (Enhanced BIOS Authentication) blocks password changes from
  Windows; the action fails with *access denied*.
- Lenovo returns *System busy* when earlier BIOS changes wait for a restart.
- BIOS settings are shown read-only. Enforcing settings per group and flashing
  a BIOS that has a password are planned next.
