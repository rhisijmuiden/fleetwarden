# OS deployment

FleetWarden installs Windows 10, Windows 11 and Windows Server on new or wiped machines from a boot medium (USB stick, ISO or PXE). It is not a PXE server: the boot medium already knows which FleetWarden server to use, so it works on any network that reaches the server over HTTPS, including through the reverse proxy.

Every installed machine gets the FleetWarden agent at once, enrolls itself in the right group and shows up under Devices.

*Nederlands: [osdeploy.nl.md](osdeploy.nl.md)*

## How it works

1. **Upload a Windows ISO** (*OS deployment > Windows images*). FleetWarden takes two things from it: WinPE (`sources/boot.wim`) for the boot medium, and the install image (`install.wim` or `install.esd`) with its editions. Microsoft does not allow WinPE to be shipped with other software, so it always comes from your own ISO.
2. **Make a profile** (*Profiles*): edition, language, regional format, keyboard, time zone, workgroup or domain (with OU), the local administrator, the FleetWarden group, and the drivers to add.
3. **Make a boot medium** (*Boot media*) and download it as an ISO or a ZIP.
4. **Boot a machine** from it. WinPE starts, loads the medium's network and storage drivers, and connects to the server.
   - A **registered machine** (MAC address, serial number or SMBIOS UUID, see *Registered machines*) installs unattended with its host name, profile and group.
   - **Any other machine** shows a wizard: choose a profile, type the host name, confirm the disk. It then waits for approval in *Deployments* with the code on its screen, unless the medium approves requests itself.
5. The client wipes the disk (GPT/UEFI or MBR/BIOS), downloads and applies the image, injects the drivers, writes `unattend.xml` and the agent installer, makes the disk bootable and restarts.
6. Windows setup runs unattended. In the specialize pass the FleetWarden agent is installed with a one-time enrollment token for the group. When the agent enrolls, the deployment is *completed*.

## Server requirements

The server builds boot media itself on Linux, with no Windows machine:

```
apt install wimtools xorriso 7zip cabextract
```

The Debian package recommends these, so a normal install has them. The page shows a warning when one is missing.

Windows ISOs are big (5-7 GB). The browser uploads them in resumable chunks of 64 MB, so a reverse proxy with a body limit of at least 64 MB is enough. Otherwise copy the ISO to `/var/lib/fleetwarden/osdeploy/import/` (scp, USB disk) and choose *Import from server folder*.

Windows images and boot media are kept in `/var/lib/fleetwarden/osdeploy/` and are **not** in backups: upload the ISO again after a restore and click *Rebuild* on each medium. Driver packages (`osdeploy-drivers/`) and all settings are backed up.

## Boot media

- **ISO**: write it to a stick with Rufus or Ventoy, attach it to a VM, or boot it over the network with iPXE and wimboot (`bootmgr`, `boot/bcd`, `boot/boot.sdi`, `sources/boot.wim` from the ISO).
- **ZIP**: unzip onto a USB stick formatted FAT32; it boots on UEFI machines.

A medium holds the server address (HTTPS only) and a **boot key**. The key is the medium's only credential: revoke a lost medium in *Boot media*, and it stops working at once. Settings per medium:

| Setting | Meaning |
|---|---|
| Registered machines install unattended | On by default. Off: every machine waits for approval. |
| Wizard | Unregistered machines can choose a profile at the machine. Off: they wait for a technician, who picks everything in the web interface. |
| Approve automatically | Requests from the wizard start without approval. Only for a lab: anyone with the stick can then install any profile. |
| Expires after | Days until the medium stops working. |
| Command prompt on the error screen | Off by default. |
| WinPE drivers | Network and storage drivers (Intel RST/VMD, RAID, NVMe, NICs) built into the medium, loaded with `drvload` at start. |
| Extra CA certificates | For a server behind an internal certificate authority. Public roots are built in. |

Only users without a group restriction can make or download media, because a key reaches every profile.

The client on the medium updates itself: when the server ships a newer client, the medium downloads and runs it. After a server update a medium keeps working without a rebuild; rebuild it to change drivers or the address.

## Profiles

- **Windows image and edition.** Windows Server editions are marked. For them the built-in Administrator gets the same password as the local administrator. Roles and features listed in the profile are installed by the Windows Server module (with management tools) after the new server's first inventory; the deployment shows "server roles and features queued". This needs the Windows Server module on; if no inventory arrives within 7 days the roles are dropped and the deployment says so.
- **Host name template**, filled in for the wizard: `{serial}`, `{mac}` (last six hex digits), `{model}`, `{rand}` (four characters), for example `LT-{serial}`. Names are cut to 15 characters.
- **Domain join.** FQDN, optional OU (`OU=Laptops,DC=corp,DC=example,DC=com`) and a join account (`CORP\joiner` or `joiner@corp.example.com`). **Use an account that may only create computer objects in that OU.** The password travels to the machine in `unattend.xml`. Windows wipes it during setup, and FleetWarden deletes the answer file afterwards.
- **Local administrator.** *Random per machine* (recommended): every machine gets its own password, which you can show under *Deployments* (needs the *security.keys* permission, like BitLocker keys). Or one *fixed* password.
- **Product key.** Optional; leave it empty for a firmware (OEM) key or KMS.
- **Windows drivers** that are always added.

Secrets (domain password, administrator password, product key) are stored encrypted and never shown again.

## Drivers

Upload `.zip` or `.cab` packages that contain `.inf` drivers, such as the driver packs of Dell, HP and Lenovo.

- **WinPE drivers** go into a boot medium; pick them when you make or rebuild one. Use them when WinPE does not see the network card or the disk.
- **Windows drivers** are injected with DISM after the image is applied. A machine gets:
  - the profile's drivers,
  - its registration's drivers,
  - every Windows driver whose manufacturer and model match. Patterns are case-insensitive and allow `*`, for example `LENOVO` / `21AH*`. `HP` also matches `Hewlett-Packard`.

  A package with no manufacturer and no model is only used when it is linked to a profile or a registration.

## Registered machines

Register machines in advance with their MAC address, serial number or SMBIOS UUID (at least one), host name, profile and an optional group. *Import CSV* takes a header row with `hostname`, `mac`, `serial`, `uuid`, `profile`, `group`, `notes` (profile and group by name). *Only the next install* uses the registration up once the machine is installed. From a deployment you can *Register this machine* in one click.

The serial number of a machine is on its sticker and in the BIOS. WinPE reports the same values FleetWarden shows.

## Deployments

Every machine that boots a medium appears in *Deployments* with its code, hardware, state and progress: partition, download, apply, drivers, finish, reboot. Waiting machines can be approved, possibly with another host name, profile, group or disk; rejected; or registered. Machines that wait for more than a day are canceled. Installs that stop reporting for a week fail.

A machine that boots the stick again right after its install (the stick was left in) does not reinstall on its own: it waits for approval.

## Profile migration

Reinstall a Windows PC and give the user their profile back: files, desktop, AppData and, for domain and Entra ID accounts, their settings.

1. Open *OS deployment > Profile migration* and choose *Reinstall with profile migration*, or use the button of that name on the page of a Windows device. The PC must be online.
2. Pick the user profile. FleetWarden asks the agent which profiles the PC has and selects the main user (the most recently used real account). You see whether the user is signed in, is an administrator, the account type, when the profile was last used and an estimate of its size.
3. Choose the OS deployment profile, the computer name (by default the current name) and optionally a device group.
4. Set what is copied:
   - *Leave OneDrive folders out* (on by default): OneDrive puts these files back when the user signs in.
   - *Leave the Outlook cache out* (`.ost`, on by default): Outlook downloads the mailbox again.
   - *Recreate a local account*: for local accounts only. The account is made again with a one-time password the user must change at the first sign-in. *Restore administrator rights* puts it back in Administrators when it was a member.
   - *Size limit* (default 100 GB) and *Leave these folders out too*: one path per line relative to the profile folder, such as `Downloads` or `AppData/Local/Spotify`; `*` and `?` are wildcards.
5. *Copy profile and register* copies the profile now (with a shadow copy, so the user can keep working) and registers the machine for its next install.
6. Boot the PC from a FleetWarden medium. The install waits until the copy is done (*Waiting for the profile backup* under *Deployments*) and then starts by itself. Cancel the profile migration to install without it.
7. When the new Windows enrolls, its agent puts the profile back. It waits while the user is signed in, while Windows setup is not finished, or until the PC knows the account (joined to the domain or Entra ID); the reason is shown in the list.

**Registry settings come back only for domain and Entra ID accounts**, because they keep the same identity (SID). A recreated local account gets a new SID, so only its files and AppData return.

The list shows each migration from old PC via the server to the new PC, with progress, what was left out (cloud-only files, OneDrive, Outlook cache, excluded, too large, locked) and how long the copy is kept. Actions: *Copy again* after a failed or canceled copy, *Restore to device…* (for example to a replacement laptop), cancel and delete. With the *security.keys* permission you can view the *Temporary password* of a recreated local account; every view is in the audit log.

The copy is stored encrypted on the server and removed 7 days after the restore, 30 days after the copy when nothing restored it, or when you cancel or delete the migration.

## Security

- Media use HTTPS only. The client trusts the built-in public roots and the medium's own CA certificates, never the (empty) WinPE store.
- The boot key opens a session per boot. Hellos are rate-limited per address. Files (image, drivers, agent) are only served to an approved deployment.
- A registered machine is recognised by identifiers the machine reports, which are not secret. **Keep boot media safe and revoke lost ones.** Anyone holding a medium and a registered serial number can get that machine's install, including the domain join. Turn off *Registered machines install unattended* when that risk is too high.
- The enrollment token is single-use, valid for 7 days, and revoked when the deployment is canceled or times out.
- The answer file, the install script and the agent installer are removed after setup, by `SetupComplete.cmd` and by a startup task for machines where Windows skips `SetupComplete.cmd` (OEM product keys).
- Every step is in the audit log (`osdeploy.*`).

## Troubleshooting

| Symptom | Cause |
|---|---|
| "No network connection" | WinPE has no driver for the NIC: add it as a WinPE driver and rebuild the medium. |
| "No internal disk was found" | Storage driver missing (Intel VMD/RST on many new laptops): add it as a WinPE driver, or switch the controller to AHCI in the BIOS. |
| "This boot medium was revoked or has expired" | Make a new medium. |
| The medium does not boot with Secure Boot | Use a current Windows ISO; boot files come from it unchanged. |
| Setup stops at OOBE | Check the profile's language: the UI language must exist in the image. |

Client logs are at `X:\Windows\Temp\fleetwarden-pe.log` in WinPE. Setup logs are at `C:\Windows\Panther\` and `C:\Windows\Temp\fleetwarden-deploy.log` on the installed machine.
