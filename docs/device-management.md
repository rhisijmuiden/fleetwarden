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

On **Linux** the agent uses `/sys/class/firmware-attributes`, which the kernel
drivers `dell-wmi-sysman` (Dell), `thinklmi` (Lenovo) and `hp-bioscfg` (HP)
provide on the same business models (Dell from kernel 5.11, Lenovo 5.14, HP 6.6). The
interface shows as *Linux firmware-attributes*. Lenovo cannot set a first
password from Linux either.

Virtual machines, consumer models and other vendors show **Not supported**.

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

## BIOS settings per group

Under **Device management > BIOS settings** you list, per device group, the
BIOS settings its devices should have. Names and values differ between
vendors, so every setting belongs to Dell, HP or Lenovo; the editor suggests
the names and values the group's devices report, and you can type others.

FleetWarden compares every device with its group: *In line*, *Differs*, *Not
on this device*, *Read only* or *Value not offered*. Names match regardless of
case, spaces and underscores, so the Windows and Linux spellings both work.

- **Apply settings** on a device's BIOS tab changes the settings that differ.
- With **Change devices that differ automatically** on, FleetWarden does that by
  itself for online devices, at most once a day per device.

A device with a BIOS password needs FleetWarden to know it (take it over
first). The outcome is shown per setting in the device's history. Most vendors
apply changes at the next restart. Values with commas, semicolons or colons
(such as a boot order) cannot be set.

## BIOS updates on locked devices

BIOS updates (Drivers > vendor catalogs) install on devices with a BIOS
password when FleetWarden knows the password:

- **Dell**: the update package gets the password (`/p=`).
- **HP**: the agent makes HP's encrypted password file with the `HpqPswd` tool
  from the SoftPaq and passes it to the flash tool (`-p`). A SoftPaq without
  that tool fails with a clear message.
- **Lenovo**: the flash tool does not take a password. Set
  `BIOSUpdateByEndUsers` to `Enable` as a group setting, so updates install
  while the supervisor password stays.

The password only travels inside the patch job to that device; the agent
never stores or logs it. Dell's and HP's tools only take it on their command
line, so it can show up in process auditing (event 4688 with command lines,
Sysmon, EDR). Every hand-over is in the audit log (*bios.password.update*);
change the password afterwards if your EDR keeps command lines.

A settings change stops at the first refused password, and automatic repair
waits until the password changed (take it over), so a wrong password is not
tried again and again.

## Limits

- HP Sure Admin (Enhanced BIOS Authentication) blocks password changes from
  Windows; the action fails with *access denied*.
- Lenovo returns *System busy* when earlier BIOS changes wait for a restart.
- Dell, HP and Lenovo only; real BIOS changes cannot be tested in CI (the
  Windows test runner is a virtual machine without a vendor interface).
