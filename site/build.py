#!/usr/bin/env python3
"""Build the FleetWarden overview site (GitHub Pages) in English and Dutch.

All text lives in CONTENT below; run `python3 site/build.py` after a change and
commit the generated index.html files. The Pages workflow publishes site/.
"""
from html import escape
from pathlib import Path

ROOT = Path(__file__).resolve().parent
REPO = "https://github.com/rhisijmuiden/fleetwarden"
DOCS = REPO + "/blob/test/docs/"
NAME = "Endherd"  # new product name (2026-12-09); repo and code are still called fleetwarden

# Status keys: live = in a release, test = on the test channel,
# building = being built now, designed = design ready, planned = later.
STATUS = {
    "en": {"live": "Released", "test": "Test channel", "building": "In progress",
           "designed": "Designed", "planned": "Planned"},
    "nl": {"live": "Uitgebracht", "test": "Testkanaal", "building": "In aanbouw",
           "designed": "Ontworpen", "planned": "Gepland"},
}

# (module tint, icon, image, doc, {lang: (title, text)})
FEATURES = [
    ("windows-update", "refresh", None, "patching.md", {
        "en": ("Patch management", "Windows Update and Debian/Proxmox apt with policies per group, approvals, maintenance windows, rings and user notifications with deferral."),
        "nl": ("Patchbeheer", "Windows Update en Debian/Proxmox apt met beleid per groep, goedkeuringen, onderhoudsvensters, ringen en meldingen aan de gebruiker met uitstel.")}),
    ("software", "box", None, "software.md", {
        "en": ("Software deployment", "Install from the winget catalog or your own MSI/EXE/DEB packages, keep groups up to date, uninstall from inventory and force browser updates."),
        "nl": ("Software uitrollen", "Installeer uit de winget-catalogus of eigen MSI/EXE/DEB-pakketten, houd groepen bij, verwijder vanuit de inventaris en dwing browserupdates af.")}),
    ("remote", "screen", "terminal", "remote.md", {
        "en": ("Remote control and terminal", "Take over a Windows desktop in the browser (direct WebRTC path with relay fallback), a remote terminal for Linux and Windows, chat with the signed-on user and unattended takeover."),
        "nl": ("Overname en terminal", "Neem een Windows-bureaublad over in de browser (direct via WebRTC, met relay als terugval), een terminal op afstand voor Linux en Windows, chat met de aangemelde gebruiker en onbeheerde overname.")}),
    ("manage", "list", "manage", "manage.md", {
        "en": ("Manage without taking over", "Processes, services, event logs and files on a device, without disturbing the user."),
        "nl": ("Beheren zonder overname", "Processen, services, logboeken en bestanden op een apparaat, zonder de gebruiker te storen.")}),
    ("configurations", "sliders", "configurations", "configurations.md", {
        "en": ("Configurations", "Browser policies, drive and printer mappings, registry, firewall, power, local administrators and scripts, bundled into profiles."),
        "nl": ("Configuraties", "Browserbeleid, netwerkschijven en printers, register, firewall, energie, lokale beheerders en scripts, gebundeld in profielen.")}),
    ("drivers", "chip", "drivers", "drivers.md", {
        "en": ("Drivers and firmware", "Your own approved repository with drivers from Windows Update, Dell, HP and Lenovo, BIOS updates and fwupd."),
        "nl": ("Drivers en firmware", "Een eigen goedgekeurde repository met drivers van Windows Update, Dell, HP en Lenovo, BIOS-updates en fwupd.")}),
    ("security", "shield", "vulnerabilities", "vulnerabilities.md", {
        "en": ("Security and vulnerabilities", "BitLocker recovery keys, Defender, firewall and local admins, plus CVEs from NVD, CISA KEV, Microsoft and Debian with a one-click fix rollout."),
        "nl": ("Beveiliging en kwetsbaarheden", "BitLocker-herstelsleutels, Defender, firewall en lokale beheerders, plus CVE's uit NVD, CISA KEV, Microsoft en Debian met uitrol van de fix in één klik.")}),
    ("power", "bolt", "power", "power.md", {
        "en": ("Power management", "Wake-on-LAN through peer agents, scheduled restarts and shutdowns, and wake-ups before patching."),
        "nl": ("Energiebeheer", "Wake-on-LAN via andere agents in het netwerk, geplande herstarts en afsluitingen, en wekken vóór het patchen.")}),
    ("selfservice", "hand", "selfservice", "selfservice.md", {
        "en": ("Self-service", "From the tray app users install approved software, run updates and send help requests that become tickets."),
        "nl": ("Selfservice", "Vanuit de tray-app installeren gebruikers goedgekeurde software, starten ze updates en sturen ze hulpvragen die tickets worden.")}),
    ("assets", "cube", "assets", "assets.md", {
        "en": ("Asset management", "Owner, location, warranty, purchase data and software licences, with alerts before a warranty or licence ends."),
        "nl": ("Assetbeheer", "Eigenaar, locatie, garantie, aankoopgegevens en softwarelicenties, met meldingen voordat een garantie of licentie afloopt.")}),
    ("endpoint-management", "plug", "integrations", "integrations.md", {
        "en": ("Integrations", "Service desks (TOPdesk, Freshservice, Jira SM, ServiceNow, Zendesk, HaloITSM, Zammad, GLPI) and your own API calls."),
        "nl": ("Koppelingen", "Servicedesks (TOPdesk, Freshservice, Jira SM, ServiceNow, Zendesk, HaloITSM, Zammad, GLPI) en eigen API-koppelingen.")}),
    ("mcp", "spark", "mcp", "mcp.md", {
        "en": ("AI assistants (MCP)", "A built-in MCP server lets assistants such as Claude look up and manage devices, with roles, access levels and a full audit log."),
        "nl": ("AI-assistenten (MCP)", "Een ingebouwde MCP-server laat assistenten zoals Claude apparaten opzoeken en beheren, met rollen, toegangsniveaus en een volledig auditlog.")}),
]

BASICS = {
    "en": [
        ("Inventory", "Hardware, software, disks, users; groups with role-based access per group."),
        ("Reports and alerts", "PDF/CSV reports, scheduled report mails, alerts for offline devices and full disks."),
        ("Secure gateway", "A DMZ relay for agents on the internet, and distribution servers for branch offices."),
        ("Backup and restore", "Full and incremental backups to FTP, FTPS, SCP or OneDrive, restore from the UI."),
        ("Own mail server", "Your own SMTP server with STARTTLS/TLS and modern authentication."),
        ("Updates from the UI", "Server and agent updates with a production and a test channel, agent versions by approval."),
        ("Sign-in", "Local accounts with optional 2FA, or Microsoft Entra ID single sign-on."),
        ("Two languages, white-label", "English and Dutch everywhere; your own logo and colours."),
    ],
    "nl": [
        ("Inventaris", "Hardware, software, schijven, gebruikers; groepen met rechten per rol en groep."),
        ("Rapporten en meldingen", "PDF/CSV-rapporten, geplande rapportmails, meldingen bij offline apparaten en volle schijven."),
        ("Beveiligde gateway", "Een DMZ-relay voor agents op internet, en distributieservers voor nevenvestigingen."),
        ("Back-up en herstel", "Volledige en incrementele back-ups naar FTP, FTPS, SCP of OneDrive, herstel vanuit de UI."),
        ("Eigen mailserver", "Je eigen SMTP-server met STARTTLS/TLS en moderne authenticatie."),
        ("Updates vanuit de UI", "Server- en agentupdates met een productie- en een testkanaal, agentversies via goedkeuring."),
        ("Aanmelden", "Lokale accounts met optionele 2FA, of Microsoft Entra ID single sign-on."),
        ("Twee talen, white-label", "Overal Engels en Nederlands; je eigen logo en kleuren."),
    ],
}

# (date, {lang: text})
CHANGES = [
    ("2026-11", {"en": "AI assistants through the built-in MCP server (tokens, OAuth for claude.ai, audit log).",
                 "nl": "AI-assistenten via de ingebouwde MCP-server (tokens, OAuth voor claude.ai, auditlog)."}),
    ("2026-11", {"en": "One-line installer for Debian 13 and a ready-made Proxmox LXC template.",
                 "nl": "Installatie in één regel voor Debian 13 en een kant-en-klaar Proxmox LXC-template."}),
    ("2026-11", {"en": "Agent updates by approving one of the five latest versions.",
                 "nl": "Agentupdates door een van de vijf nieuwste versies goed te keuren."}),
    ("2026-11", {"en": "Chat with the signed-on user and unattended takeover.",
                 "nl": "Chatten met de aangemelde gebruiker en onbeheerde overname."}),
    ("2026-11", {"en": "Tickets from the tray app and service desk integrations.",
                 "nl": "Tickets vanuit de tray-app en koppelingen met servicedesks."}),
    ("2026-11", {"en": "Distribution servers that cache installers, drivers and agent updates in branch offices.",
                 "nl": "Distributieservers die installers, drivers en agentupdates cachen in nevenvestigingen."}),
    ("2026-11", {"en": "Direct WebRTC path for remote desktop sessions, plus many reverse proxy fixes.",
                 "nl": "Directe WebRTC-verbinding voor overnamesessies, plus veel reverse-proxyfixes."}),
    ("2026-11-09", {"en": "Version 1.0.0 released: security review, load test with 2,000 agents, full documentation.",
                    "nl": "Versie 1.0.0 uitgebracht: securityreview, loadtest met 2.000 agents, volledige documentatie."}),
]

# (status, tint, image, {lang: (title, text)})
ROADMAP = [
    ("building", "endpoint-management", "modules", {
        "en": ("Modular " + NAME, "Switch each part on or off. Only want remote takeover? Turn the rest off and the menus, agent jobs and workers follow."),
        "nl": ("Modulair " + NAME, "Zet elk onderdeel aan of uit. Alleen overname nodig? Zet de rest uit en menu's, agenttaken en achtergrondtaken volgen.")}),
    ("designed", "windows-update", "windows-update", {
        "en": ("Windows Update takeover", "Take over Windows Update from WSUS or Intune, pause per group, and a server cache so updates download once per site."),
        "nl": ("Windows Update overnemen", "Neem Windows Update over van WSUS of Intune, pauzeer per groep, en een servercache zodat updates één keer per locatie worden gedownload.")}),
    ("designed", "software", "m365", {
        "en": ("Software templates and Microsoft 365", "Package builder with templates, software sets, and Microsoft 365 Apps through the Office Deployment Tool."),
        "nl": ("Softwaresjablonen en Microsoft 365", "Pakketbouwer met sjablonen, softwaresets, en Microsoft 365 Apps via de Office Deployment Tool.")}),
    ("building", "security", "twofa", {
        "en": ("Security", "A second security review with dependency updates, and optional two-factor sign-in that an admin can require."),
        "nl": ("Beveiliging", "Een tweede securityreview met updates van afhankelijkheden, en optionele tweestapsverificatie die een beheerder kan verplichten.")}),
    ("building", "browsers", "browsers", {
        "en": ("Browser management", "Policies, extensions and settings for Edge and Chrome, next to the forced updates that already exist."),
        "nl": ("Browserbeheer", "Beleid, extensies en instellingen voor Edge en Chrome, naast de geforceerde updates die er al zijn.")}),
    ("building", "devicemgmt", "devicemgmt", {
        "en": ("Device management", "BIOS passwords per group (none, unique or shared) on Dell, HP and Lenovo, lock and open, BIOS settings and flashing."),
        "nl": ("Apparaatbeheer", "BIOS-wachtwoorden per groep (geen, uniek of gedeeld) op Dell, HP en Lenovo, vergrendelen en openen, BIOS-instellingen en flashen.")}),
    ("building", "endpoint-management", None, {
        "en": ("Endpoint Management policies", "Wizards that turn common goals (BitLocker, hardening, updates) into ready policies per group."),
        "nl": ("Endpoint Management-beleid", "Wizards die veelvoorkomende doelen (BitLocker, hardening, updates) omzetten in kant-en-klaar beleid per groep.")}),
    ("building", "osdeploy", "osdeploy", {
        "en": ("OS deployment", "Install Windows and Windows Server from a WinPE ISO with profiles, approval and the agent installed afterwards."),
        "nl": ("OS-installatie", "Installeer Windows en Windows Server vanaf een WinPE-ISO met profielen, goedkeuring en daarna automatisch de agent.")}),
    ("designed", "macos", None, {
        "en": ("macOS", "A signed macOS agent first (updates, software, remote control), built-in MDM later."),
        "nl": ("macOS", "Eerst een ondertekende macOS-agent (updates, software, overname), later ingebouwde MDM.")}),
    ("designed", "windows-server", None, {
        "en": ("Windows Server", "Roles and features, watched services, server policies and patching in maintenance windows."),
        "nl": ("Windows Server", "Rollen en onderdelen, bewaakte services, serverbeleid en patchen binnen onderhoudsvensters.")}),
    ("building", "remote", "pulse-devices", {
        "en": ("New look: Pulse", "A fresh default theme with a dark control-panel sidebar, a tint per module and light and dark mode."),
        "nl": ("Nieuwe look: Pulse", "Een fris standaardthema met een donkere zijbalk, een eigen kleur per module en een lichte en donkere modus.")}),
]

GALLERY = ["agent-updates", "distribution", "chat", "vuln-rollout"]

T = {
    "en": {
        "lang": "en", "other": "nl/", "other_label": "Nederlands", "root": "",
        "title": NAME + " · Self-hosted endpoint management",
        "desc": "Self-hosted, agent-based endpoint management for Windows and Linux: patching, software, remote control, security, CVEs and more.",
        "nav": [("#features", "Features"), ("#status", "Status"), ("#roadmap", "Roadmap"), ("#install", "Install")],
        "eyebrow": "New name, formerly FleetWarden · 1.0 released · 1.1 on test",
        "h1": "Herd your endpoints.<br><span class=\"grad\">From a server you own.</span>",
        "lead": "A free, self-hosted alternative to Action1 and ManageEngine. Patch, deploy, take over, secure and report on Windows, Linux and Proxmox from your own Debian server.",
        "cta1": "Install in one line", "cta2": "View on GitHub",
        "stats": [("2,000", "agents in the load test"), ("12", "built-in modules"), ("EN · NL", "every screen"), ("AGPLv3", "+ Commons Clause")],
        "feat_h": "What it does today", "feat_p": "Everything below is built, tested in CI and available on the test channel. Each card links to its documentation.",
        "docs": "Documentation",
        "basics_h": "And all the basics",
        "status_h": "Where we are now",
        "status_p": "Version 1.0.0 is on the production channel since 9 November 2026. New work lands on the test channel first, as 1.1.0-test builds, and moves to production after approval.",
        "status_cards": [("1.0.0", "Production", "Stable release with a security review and a 2,000-agent load test."),
                         ("1.1.0-test", "Test channel", "Everything new below, updated with each merged change."),
                         ("10", "Modules being built", "Running in parallel right now; see the roadmap.")],
        "changes_h": "Latest changes", "changelog": "Full changelog",
        "gallery_h": "More screens",
        "road_h": "What's coming", "road_p": "These are being built now or are designed and waiting to start. Screens are from designs and test builds and may still change.",
        "mockup": "Design",
        "install_h": "Install in one line",
        "install_p": "On a clean Debian 13 (amd64) VM or server. Add <code>-s -- --channel test</code> for the latest test build, or use the Proxmox LXC template.",
        "install_req": [("Server", "Debian 13, 4 vCPU and 8 GB RAM for up to 1,000 endpoints"),
                        ("Network", "A reverse proxy with TLS: Zoraxy, nginx, Caddy or Traefik"),
                        ("Agents", "Windows 10/11, Windows Server 2016+, Debian, Ubuntu, Proxmox VE")],
        "install_doc": "Installation guide",
        "license": "Licensed under AGPL v3.0 with the Commons Clause: free to use and self-host, not to resell.",
        "made": NAME + " was called FleetWarden until December 2026; the code, repository and screenshots still use that name. Screenshots come from test builds with sample data.",
    },
    "nl": {
        "lang": "nl", "other": "../", "other_label": "English", "root": "../",
        "title": NAME + " · Endpointbeheer in eigen beheer",
        "desc": "Agentgebaseerd endpointbeheer voor Windows en Linux op je eigen server: patchen, software, overname, beveiliging, CVE's en meer.",
        "nav": [("#features", "Functies"), ("#status", "Status"), ("#roadmap", "Roadmap"), ("#install", "Installeren")],
        "eyebrow": "Nieuwe naam, voorheen FleetWarden · 1.0 uit · 1.1 op test",
        "h1": "Hoed je endpoints.<br><span class=\"grad\">Op je eigen server.</span>",
        "lead": "Een gratis alternatief voor Action1 en ManageEngine dat je zelf host. Patch, rol uit, neem over, beveilig en rapporteer over Windows, Linux en Proxmox vanaf je eigen Debian-server.",
        "cta1": "Installeer in één regel", "cta2": "Bekijk op GitHub",
        "stats": [("2.000", "agents in de loadtest"), ("12", "ingebouwde modules"), ("EN · NL", "elk scherm"), ("AGPLv3", "+ Commons Clause")],
        "feat_h": "Wat het nu al kan", "feat_p": "Alles hieronder is gebouwd, getest in CI en beschikbaar op het testkanaal. Elke kaart linkt naar de documentatie.",
        "docs": "Documentatie",
        "basics_h": "En alle basis",
        "status_h": "Waar we nu staan",
        "status_p": "Versie 1.0.0 staat sinds 9 november 2026 op het productiekanaal. Nieuw werk komt eerst op het testkanaal als 1.1.0-test-builds en gaat na goedkeuring naar productie.",
        "status_cards": [("1.0.0", "Productie", "Stabiele release met securityreview en een loadtest met 2.000 agents."),
                         ("1.1.0-test", "Testkanaal", "Alles wat hieronder nieuw is, bijgewerkt bij elke wijziging."),
                         ("10", "Modules in aanbouw", "Worden nu tegelijk gebouwd; zie de roadmap.")],
        "changes_h": "Laatste wijzigingen", "changelog": "Volledige changelog",
        "gallery_h": "Meer schermen",
        "road_h": "Wat eraan komt", "road_p": "Deze onderdelen worden nu gebouwd of zijn ontworpen en wachten op de start. Schermen komen uit ontwerpen en testbuilds en kunnen nog veranderen.",
        "mockup": "Ontwerp",
        "install_h": "Installeer in één regel",
        "install_p": "Op een schone Debian 13 (amd64) VM of server. Voeg <code>-s -- --channel test</code> toe voor de nieuwste testbuild, of gebruik het Proxmox LXC-template.",
        "install_req": [("Server", "Debian 13, 4 vCPU en 8 GB RAM voor maximaal 1.000 endpoints"),
                        ("Netwerk", "Een reverse proxy met TLS: Zoraxy, nginx, Caddy of Traefik"),
                        ("Agents", "Windows 10/11, Windows Server 2016+, Debian, Ubuntu, Proxmox VE")],
        "install_doc": "Installatiehandleiding",
        "license": "Licentie AGPL v3.0 met Commons Clause: gratis te gebruiken en zelf te hosten, niet door te verkopen.",
        "made": NAME + " heette tot december 2026 FleetWarden; de code, repository en schermafbeeldingen gebruiken die naam nog. Schermafbeeldingen komen uit testbuilds met voorbeelddata.",
    },
}

ICONS = {  # 24x24 stroke paths (Lucide-style)
    "refresh": '<path d="M21 12a9 9 0 0 1-15.5 6.2L3 16"/><path d="M3 12a9 9 0 0 1 15.5-6.2L21 8"/><path d="M21 3v5h-5M3 21v-5h5"/>',
    "box": '<path d="M21 8 12 3 3 8v8l9 5 9-5z"/><path d="m3 8 9 5 9-5M12 13v8"/>',
    "screen": '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/>',
    "list": '<path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/>',
    "sliders": '<path d="M4 21v-7M4 10V3M12 21v-9M12 8V3M20 21v-5M20 12V3M1 14h6M9 8h6M17 16h6"/>',
    "chip": '<rect x="6" y="6" width="12" height="12" rx="2"/><path d="M9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4"/>',
    "shield": '<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/>',
    "bolt": '<path d="M13 2 3 14h9l-1 8 10-12h-9z"/>',
    "hand": '<path d="M7 11V5a2 2 0 0 1 4 0v5M11 10V4a2 2 0 0 1 4 0v6M15 10V6a2 2 0 0 1 4 0v8a8 8 0 0 1-8 8h-1a7 7 0 0 1-6-3l-2-4a2 2 0 0 1 3-2l2 2"/>',
    "cube": '<path d="M12 2 3 7v10l9 5 9-5V7z"/><path d="m3 7 9 5 9-5M12 12v10"/>',
    "plug": '<path d="M9 2v6M15 2v6M6 8h12v4a6 6 0 0 1-12 0zM12 18v4"/>',
    "spark": '<path d="M12 3v4M12 17v4M3 12h4M17 12h4M6 6l2.5 2.5M15.5 15.5 18 18M6 18l2.5-2.5M15.5 8.5 18 6"/>',
    "check": '<path d="m5 12 5 5 9-10"/>',
    "github": '<path d="M15 22v-4a4.8 4.8 0 0 0-1-3.5c3 0 6-2 6-5.5.1-1.3-.3-2.5-1-3.5.3-1.2.3-2.4 0-3.5 0 0-1 0-3 1.5-2.6-.5-5.4-.5-8 0C6 2 5 2 5 2c-.3 1.2-.3 2.4 0 3.5A5.4 5.4 0 0 0 4 9c0 3.5 3 5.5 6 5.5-.4.5-.7 1-.8 1.7-.2.6-.2 1.2-.2 1.8v4"/><path d="M9 18c-4.5 2-5-2-7-2"/>',
    "arrow": '<path d="M5 12h14M13 6l6 6-6 6"/>',
}


def icon(name, cls="ic"):
    return f'<svg class="{cls}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">{ICONS[name]}</svg>'


LOGO = ('<svg class="logo" viewBox="0 0 40 40" aria-hidden="true"><defs><linearGradient id="lg" x1="0" y1="0" x2="1" y2="1">'
        '<stop offset="0" stop-color="#2e5bff"/><stop offset="1" stop-color="#13c2e3"/></linearGradient></defs>'
        '<rect width="40" height="40" rx="11" fill="url(#lg)"/><path d="M20 8.5 11 12v7c0 6.2 4 10.3 9 12.5 5-2.2 9-6.3 9-12.5v-7z" fill="none" stroke="#fff" stroke-width="2.2" stroke-linejoin="round"/>'
        '<path d="M13.5 20h3.5l2-4 2.5 8 2-4h3" fill="none" stroke="#b6f23a" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/></svg>')


def img(name, lang, alt, root, cls="shot"):
    p = ROOT / "assets" / "img"
    f = f"{name}-{lang}.webp" if (p / f"{name}-{lang}.webp").exists() else f"{name}.webp"
    return f'<img class="{cls}" src="{root}assets/img/{f}" alt="{escape(alt)}" loading="lazy" decoding="async">'


def page(lang):
    t = T[lang]
    r = t["root"]
    st = STATUS[lang]
    out = []
    w = out.append
    w(f'''<!DOCTYPE html>
<html lang="{lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{escape(t["title"])}</title>
<meta name="description" content="{escape(t["desc"])}">
<meta property="og:title" content="{escape(t["title"])}">
<meta property="og:description" content="{escape(t["desc"])}">
<meta property="og:image" content="{r}assets/img/hero-en.webp">
<meta name="theme-color" content="#0a1122">
<link rel="icon" href="{r}assets/favicon.svg" type="image/svg+xml">
<link rel="alternate" hreflang="en" href="https://rhisijmuiden.github.io/fleetwarden/">
<link rel="alternate" hreflang="nl" href="https://rhisijmuiden.github.io/fleetwarden/nl/">
<link rel="stylesheet" href="{r}assets/site.css">
</head>
<body>
<header class="top"><div class="wrap topin">
<a class="brand" href="./">{LOGO}<span>{NAME}</span></a>
<nav class="nav">''')
    for href, label in t["nav"]:
        w(f'<a href="{href}">{escape(label)}</a>')
    w(f'''</nav>
<div class="topr"><a class="pill" href="{t["other"]}" hreflang="{"nl" if lang == "en" else "en"}">{t["other_label"]}</a>
<a class="pill gh" href="{REPO}">{icon("github")}<span>GitHub</span></a></div>
</div></header>

<section class="hero"><div class="glow"></div><div class="wrap">
<p class="eyebrow"><span class="dot"></span>{escape(t["eyebrow"])}</p>
<h1>{t["h1"]}</h1>
<p class="lead">{escape(t["lead"])}</p>
<div class="ctas"><a class="btn primary" href="#install">{escape(t["cta1"])}{icon("arrow")}</a>
<a class="btn ghost" href="{REPO}">{icon("github")}{escape(t["cta2"])}</a></div>
<div class="frame">{img("hero", lang, "Dashboard", r, "shot hero-shot")}</div>
<dl class="stats">''')
    for v, k in t["stats"]:
        w(f"<div><dt>{escape(v)}</dt><dd>{escape(k)}</dd></div>")
    w(f'''</dl></div></section>

<section id="features" class="sec"><div class="wrap">
<h2>{escape(t["feat_h"])}</h2><p class="sub">{escape(t["feat_p"])}</p>
<div class="feats">''')
    for tint, ic, im, doc, txt in FEATURES:
        title, text = txt[lang]
        d = doc.replace(".md", ".nl.md") if lang == "nl" else doc
        w(f'<article class="feat" style="--tint:var(--fw-module-{tint})">')
        w(f'<div class="fi">{icon(ic)}</div><h3>{escape(title)}</h3><p>{escape(text)}</p>')
        w(f'<div class="thumb">{img(im, lang, title, r)}</div>' if im else f'<div class="thumb"><div class="ph">{icon(ic, "ic big")}</div></div>')
        w(f'<a class="more" href="{DOCS}{d}">{escape(t["docs"])}{icon("arrow")}</a></article>')
    w(f'''</div>
<h3 class="h3">{escape(t["basics_h"])}</h3><ul class="basics">''')
    for title, text in BASICS[lang]:
        w(f'<li>{icon("check")}<div><strong>{escape(title)}</strong><span>{escape(text)}</span></div></li>')
    w(f'''</ul></div></section>

<section id="status" class="sec alt"><div class="wrap">
<h2>{escape(t["status_h"])}</h2><p class="sub">{escape(t["status_p"])}</p>
<div class="scards">''')
    for v, k, d in t["status_cards"]:
        w(f'<div class="scard"><span class="sv">{escape(v)}</span><strong>{escape(k)}</strong><p>{escape(d)}</p></div>')
    w(f'''</div>
<div class="split"><div><h3 class="h3">{escape(t["changes_h"])}</h3><ol class="timeline">''')
    for date, txt in CHANGES:
        w(f'<li><time>{date}</time><span>{escape(txt[lang])}</span></li>')
    cl = "CHANGELOG.nl.md" if lang == "nl" else "CHANGELOG.md"
    w(f'''</ol><a class="more" href="{REPO}/blob/test/{cl}">{escape(t["changelog"])}{icon("arrow")}</a></div>
<div><h3 class="h3">{escape(t["gallery_h"])}</h3><div class="gallery">''')
    for g in GALLERY:
        w(f'<a href="{r}assets/img/{g}.webp">{img(g, lang, g.replace("-", " "), r)}</a>')
    w(f'''</div></div></div></div></section>

<section id="roadmap" class="sec"><div class="wrap">
<h2>{escape(t["road_h"])}</h2><p class="sub">{escape(t["road_p"])}</p>
<div class="road">''')
    for status, tint, im, txt in ROADMAP:
        ric = {"endpoint-management": "sliders", "macos": "screen", "windows-server": "chip"}.get(tint, "box")
        title, text = txt[lang]
        w(f'<article class="ritem" style="--tint:var(--fw-module-{tint})">')
        w(f'<div class="rthumb">{img(im, lang, title, r)}</div>' if im else f'<div class="rthumb"><div class="ph">{icon(ric, "ic big")}</div></div>')
        w(f'<div class="rbody"><span class="badge {status}">{escape(st[status])}</span><h3>{escape(title)}</h3><p>{escape(text)}</p></div></article>')
    w(f'''</div></div></section>

<section id="install" class="sec dark"><div class="wrap">
<h2>{escape(t["install_h"])}</h2><p class="sub">{t["install_p"]}</p>
<pre class="code"><code><span class="pr">$</span> curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh | sudo bash</code></pre>
<div class="reqs">''')
    for k, v in t["install_req"]:
        w(f'<div><strong>{escape(k)}</strong><span>{escape(v)}</span></div>')
    inst = "install.nl.md" if lang == "nl" else "install.md"
    w(f'''</div><a class="btn primary" href="{DOCS}{inst}">{escape(t["install_doc"])}{icon("arrow")}</a>
</div></section>

<footer class="foot"><div class="wrap footin">
<a class="brand" href="./">{LOGO}<span>{NAME}</span></a>
<p>{escape(t["license"])}<br>{escape(t["made"])}</p>
<a class="pill" href="{t["other"]}">{t["other_label"]}</a>
</div></footer>
</body>
</html>
''')
    return "\n".join(out)


def main():
    (ROOT / "index.html").write_text(page("en"), encoding="utf-8")
    (ROOT / "nl").mkdir(exist_ok=True)
    (ROOT / "nl" / "index.html").write_text(page("nl"), encoding="utf-8")
    (ROOT / "assets" / "favicon.svg").write_text(LOGO.replace('class="logo" ', 'xmlns="http://www.w3.org/2000/svg" '), encoding="utf-8")


if __name__ == "__main__":
    main()
