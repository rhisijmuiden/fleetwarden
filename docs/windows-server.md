# Windows Server

Dutch version: [windows-server.nl.md](windows-server.nl.md).

The **Windows Server** module (Administration > Modules) adds a **Servers**
page and a **Server** tab on every device that reports Windows Server as its
operating system (Windows Server 2016, 2019, 2022 and 2025, Server Core
included). It uses the normal Windows agent; nothing extra is installed.

## What you see

- **Servers** lists every Windows Server with its edition and build, the
  installed roles, whether Windows waits for a restart, the state of the
  watched services and when it last started. The tiles filter on servers
  waiting for a restart, servers with a watched service down and servers
  without a status yet. Search finds servers by name, domain or role.
- The **Server** tab shows the same for one server, the full list of roles,
  role services and features (what `Get-WindowsFeature` returns), the watched
  services and the changes made from FleetWarden.

The agent sends the status after every inventory, after every change and
when you press **Refresh**. A restart counts as pending when Component Based
Servicing or Windows Update asks for one, when files wait to be replaced at
the next start, or when the computer was renamed.

## Installing and removing roles and features

Select roles or features on the Server tab and choose **Install** or
**Remove**. The agent runs `Install-WindowsFeature` or
`Uninstall-WindowsFeature`:

- **Include management tools** adds the consoles and PowerShell modules of a
  role (`-IncludeManagementTools`). On by default.
- **Restart when needed** lets Windows restart the server right away
  (`-Restart`). Off by default: the server then shows *Restart pending* until
  you restart it, for example with a power schedule in its maintenance window.

One change runs per server at a time. A server that is offline gets the
change when it connects; a change that waits more than a day, or runs longer
than three hours, is marked failed. Every change is in the audit log
(`server.features.install`, `server.features.remove`).

Required permission: *devices.manage* (administrator, technician).

## Watched services

Add services by their service name (`NTDS`, `DNS`, `DHCPServer`, `W3SVC`,
`Spooler`, `vmms`; `sc query` shows the names). The agent checks them every
minute:

- With **Restart automatically** on, a stopped service is started again. After
  three failed starts in a row the agent waits until the service runs again.
- With it off, a stop is only reported.
- A disabled service is never started; the stop is reported once.

The built-in alert rule **Watched service down** (Alerts > Rules) opens one
alert per service that is stopped, failed to start or is not installed, and
closes it when the service runs again. Starts, stops and failures are in the
audit log (`server.service.*`).

## Server policies

Server settings are policies in Endpoint Management: choose *Servers* as the
type of device, or start from *Windows Server baseline*. The *Server
hardening* block (SMB signing, NTLMv2 only, no anonymous access, no old TLS,
Remote Desktop with NLA, Print Spooler off) is only offered there and needs
this module. See docs/endpoint-management.md.

## OS deployment

Once the OS deployment module is available, it can install roles on a new
server: after the agent
enrolled and sent its first inventory, the server queues the roles of the
install profile as a normal change (requested by *system*, management tools
included).

## Switching the module off

The Servers page and the Server tab disappear, the API answers 404 and agents
stop watching services. Reports, watched services and the change history are
kept and come back when the module is switched on again.
