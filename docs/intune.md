# Microsoft Intune

[Nederlands](intune.nl.md)

The Intune integration is **optional** and **off by default**. When you turn it
on, FleetWarden reads the Windows devices that Microsoft Intune manages and the
Windows Autopilot records of your tenant through Microsoft Graph, and links
each of them to a FleetWarden device with the same serial number. You then see
in one place:

- which devices are in Intune, in Autopilot, in FleetWarden, or in several;
- the Intune compliance state, last Intune check-in, primary user and
  Autopilot group tag, as a column in the device list and a tab on the device;
- devices that are in Intune or Autopilot but have no FleetWarden agent yet.

FleetWarden **only reads**. Nothing changes in Intune or Autopilot. (Later
versions add registering Autopilot devices and device actions; those need extra
permissions that are listed below but not needed now.)

You need: a Global Administrator, Application Administrator or Cloud
Application Administrator role in Entra ID to register the app, and a Global
Administrator or Privileged Role Administrator to grant admin consent.

## 1. Turn the module on

In FleetWarden, open **Administration > Modules** and switch on
**Microsoft Intune**. The **Intune** page appears in the menu. Only
administrators can change its settings; technicians and read-only users can
view it. A user limited to some device groups sees only the Intune devices
that are linked to a FleetWarden device in those groups; devices that exist
only in Intune or Autopilot are shown to users with access to all groups.

## 2. Register the application in Entra

Use a separate app registration for Intune; do not reuse the one for sign-in.

1. Go to <https://entra.microsoft.com> > **Applications > App registrations > New registration**.
2. Name: `FleetWarden Intune`.
3. Supported account types: **Accounts in this organizational directory only (Single tenant)**.
4. Redirect URI: leave empty (the app signs in as itself, not as a user).
5. Click **Register**.
6. On the overview page, copy the **Application (client) ID** and the
   **Directory (tenant) ID**.

## 3. Grant the permissions

1. **API permissions > Add a permission > Microsoft Graph > Application permissions**.
2. Add:

   | Permission | Needed for |
   | --- | --- |
   | `DeviceManagementManagedDevices.Read.All` | Reading the Intune managed devices (required). |
   | `DeviceManagementServiceConfig.Read.All` | Reading the Windows Autopilot records (recommended). |

3. Click **Grant admin consent for <your organization>** and confirm. The status
   column must show a green check for both permissions.
4. You can remove the default delegated permission `User.Read`; it is not used.

Do **not** add these yet; later versions of the integration use them and the
test in FleetWarden shows them as "not checked":
`DeviceManagementServiceConfig.ReadWrite.All` (register Autopilot devices) and
`DeviceManagementManagedDevices.PrivilegedOperations.All` (device actions).

Without `DeviceManagementServiceConfig.Read.All` the sync still imports the
Intune devices and shows a warning; Autopilot records are then left out.

## 4. Choose a credential: certificate or client secret

A **certificate** is recommended: the private key never leaves the FleetWarden
server and cannot be copied from a screen or a password manager.

### Option A (recommended): certificate made by FleetWarden

1. In FleetWarden, open the **Intune** page settings, pick **Certificate** and
   click **Generate certificate**. FleetWarden makes a certificate valid for
   two years and keeps the private key encrypted on the server. Download the
   certificate (`.cer`).
2. In Entra: **Certificates & secrets > Certificates > Upload certificate**,
   choose the downloaded file, description `FleetWarden`, **Add**.
3. Check that the **Thumbprint** in Entra is the same as the one FleetWarden shows.

You can also upload your own certificate and RSA private key (PEM) in
FleetWarden instead of generating one. Put a reminder in your calendar to renew
the certificate before the expiry date FleetWarden shows.

### Option B: client secret

1. **Certificates & secrets > Client secrets > New client secret**.
2. Description `FleetWarden Intune`, expiry e.g. 24 months. Put a reminder in
   your calendar to renew it before it expires.
3. Copy the **Value** right away (not the Secret ID); it is shown only once.

FleetWarden stores the secret and the private key encrypted and never shows
them again; the settings only say whether one is set.

## 5. Configure FleetWarden

1. On the **Intune** page settings, fill in the tenant ID and client ID, and
   either the client secret or the certificate from step 4.
2. Pick how often to sync: every 5 minutes up to once a day (default 15 minutes).
3. Click **Test connection**. FleetWarden fetches a token and checks each read
   permission with a small Graph request. A permission marked as missing usually
   means the admin consent from step 3 is missing.
4. Turn on **Enable** and click **Save**. The first sync starts within a minute;
   **Sync now** starts one right away.

## How devices are linked

- Intune devices and Autopilot records with the same serial number become one
  row. Only Windows devices are read from Intune.
- A row is linked to the FleetWarden device with the same serial number
  (case and spaces do not matter). Placeholder serial numbers such as
  `Default string`, `To be filled by O.E.M.`, `System Serial Number` and `0`
  never link (typical for virtual machines and home-built PCs).
- If several FleetWarden devices have the same serial number, the one seen most
  recently wins.
- Devices removed from Intune and Autopilot disappear from the list at the next
  sync. Nothing is removed from FleetWarden.

## Turning it off

Switch off **Microsoft Intune** under **Administration > Modules**: the sync
stops and the Intune page, column and device tab disappear. The settings and
the imported list are kept, so switching it on again brings everything back.
To remove access completely, delete the app registration in Entra.

## Troubleshooting

| Message | Cause |
| --- | --- |
| `invalid_client` / AADSTS7000215 | Wrong or expired client secret, or you copied the Secret ID instead of the Value. |
| `invalid_client` / AADSTS700027 | The certificate in Entra does not match the one in FleetWarden; upload the certificate again and compare the thumbprints. |
| AADSTS700016 | The client ID is wrong or the app is in another tenant. |
| AADSTS90002 | The tenant ID is wrong. |
| A permission shows as missing | Admin consent was not granted, or the permission was added as *Delegated* instead of *Application*. Changes can take a few minutes to take effect. |
| Devices are not linked | The serial number in Intune differs from the one the FleetWarden agent reports, or it is a placeholder. Compare both on the Intune page. |

Changes to the settings and every manual sync are recorded in the audit log
(`intune.settings`, `intune.sync`).
