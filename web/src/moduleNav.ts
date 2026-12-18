// The module bar at the top: one entry per module area, each with a start
// page (/start/<id>) that explains the process step by step, and the pages
// of the module. Texts are under "areas.<id>" in the translations.
import type { LucideIcon } from "lucide-react";
import { CircuitBoard, Cpu, Globe, HardDriveDownload, LifeBuoy, MonitorCog, Server, MonitorPlay, Package, Power, ShieldCheck, ShieldEllipsis, SlidersHorizontal, Boxes } from "lucide-react";
import type { Permission } from "./api";
import { patchModules, type ModuleKey } from "./modules";

export type AreaLink = {
  to: string;
  /** i18n key of the label. */
  label: string;
  perm?: Permission;
  /** Only while this module is on as well (for example the self-service catalog). */
  module?: ModuleKey;
};

export type AreaStep = AreaLink & { id: string };

export type Area = {
  id: string;
  /** The area shows while any of these modules is on. */
  modules: ModuleKey[];
  icon: LucideIcon;
  perm: Permission;
  /** The colour token of the module (--fw-module-<tint>), falling back to the primary colour. */
  tint: string;
  pages: AreaLink[];
  /** The process, in order. Each step links to where you do it. */
  steps: AreaStep[];
};

export const areas: Area[] = [
  {
    id: "updates",
    modules: patchModules,
    icon: ShieldCheck,
    perm: "devices.view",
    tint: "windows-update",
    pages: [
      { to: "/patches", label: "patches.tabs.overview" },
      { to: "/patches?tab=devices", label: "patches.tabs.devices" },
      { to: "/patches?tab=updates", label: "patches.tabs.updates" },
      { to: "/patches?tab=autoApproval", label: "patches.tabs.autoApproval" },
      { to: "/patches?tab=policies", label: "patches.tabs.policies" },
      { to: "/patches?tab=cache", label: "patches.tabs.cache", module: "windows-update" },
      { to: "/patches?tab=settings", label: "patches.tabs.settings", module: "windows-update" },
    ],
    steps: [
      { id: "policy", to: "/patches?tab=policies", label: "", perm: "patches.manage" },
      { id: "groups", to: "/groups", label: "" },
      { id: "scan", to: "/admin/settings", label: "", perm: "settings.manage" },
      { id: "approve", to: "/patches?tab=updates", label: "" },
      { id: "follow", to: "/patches?tab=devices", label: "" },
    ],
  },
  {
    id: "software",
    modules: ["software"],
    icon: Package,
    perm: "devices.view",
    tint: "software",
    pages: [
      { to: "/software", label: "software.tabs.library" },
      { to: "/software?tab=sets", label: "software.tabs.sets" },
      { to: "/deployments", label: "nav.deployments" },
      { to: "/software?tab=installed", label: "software.tabs.installed" },
      { to: "/software?tab=browsers", label: "software.tabs.browsers" },
      { to: "/software/packages/new", label: "software.builder.navNew", perm: "software.manage" },
    ],
    steps: [
      { id: "add", to: "/software/packages/new", label: "", perm: "software.manage" },
      { id: "deploy", to: "/software", label: "", perm: "software.deploy" },
      { id: "follow", to: "/deployments", label: "" },
      { id: "catalog", to: "/selfservice?tab=catalog", label: "", module: "selfservice" },
    ],
  },
  {
    id: "remote",
    modules: ["remote"],
    icon: MonitorPlay,
    perm: "remote.control",
    tint: "remote",
    pages: [
      { to: "/remote", label: "areas.remote.sessions" },
      { to: "/devices", label: "nav.devices" },
    ],
    steps: [
      { id: "consent", to: "/groups", label: "", perm: "groups.manage" },
      { id: "connection", to: "/admin/settings", label: "", perm: "settings.manage" },
      { id: "connect", to: "/devices", label: "" },
      { id: "log", to: "/remote", label: "" },
    ],
  },
  {
    id: "configurations",
    modules: ["configurations"],
    icon: SlidersHorizontal,
    perm: "devices.view",
    tint: "configurations",
    pages: [
      { to: "/configurations", label: "nav.configurations" },
      { to: "/configurations/profiles", label: "areas.configurations.profiles" },
    ],
    steps: [
      { id: "create", to: "/configurations/new", label: "", perm: "config.manage" },
      { id: "profile", to: "/configurations/profiles", label: "" },
      { id: "assign", to: "/configurations/profiles", label: "", perm: "config.manage" },
      { id: "follow", to: "/configurations", label: "" },
    ],
  },
  {
    id: "browsers",
    modules: ["browsers"],
    icon: Globe,
    perm: "devices.view",
    tint: "browsers",
    pages: [{ to: "/browsers", label: "areas.browsers.profiles" }],
    steps: [
      { id: "create", to: "/browsers/profiles/new", label: "", perm: "config.manage" },
      { id: "assign", to: "/browsers", label: "", perm: "config.manage" },
      { id: "follow", to: "/browsers", label: "" },
    ],
  },
  {
    id: "endpoint",
    modules: ["endpoint-management"],
    icon: MonitorCog,
    perm: "devices.view",
    tint: "endpoint-management",
    pages: [{ to: "/endpoint-management", label: "areas.endpoint.policies" }],
    steps: [
      { id: "create", to: "/endpoint-management/new", label: "", perm: "config.manage" },
      { id: "assign", to: "/groups", label: "" },
      { id: "follow", to: "/endpoint-management", label: "" },
    ],
  },
  {
    id: "drivers",
    modules: ["drivers"],
    icon: Cpu,
    perm: "devices.view",
    tint: "drivers",
    pages: [
      { to: "/drivers", label: "drivers.tabs.available" },
      { to: "/drivers?tab=repository", label: "drivers.tabs.repository" },
      { to: "/drivers?tab=uploads", label: "drivers.tabs.uploads" },
      { to: "/drivers?tab=vendors", label: "drivers.tabs.vendors" },
    ],
    steps: [
      { id: "vendors", to: "/drivers?tab=vendors", label: "", perm: "drivers.manage" },
      { id: "approve", to: "/drivers", label: "", perm: "drivers.manage" },
      { id: "policy", to: "/patches?tab=policies", label: "", module: "windows-update" },
      { id: "follow", to: "/drivers?tab=repository", label: "" },
    ],
  },
  {
    id: "devicemgmt",
    modules: ["devicemgmt"],
    icon: CircuitBoard,
    perm: "devices.view",
    tint: "devicemgmt",
    pages: [
      { to: "/device-management", label: "bios.tabs.overview" },
      { to: "/device-management?tab=policies", label: "bios.tabs.policies" },
      { to: "/device-management?tab=settings", label: "bios.tabs.settings" },
      { to: "/device-management?tab=passwords", label: "bios.tabs.passwords", perm: "bios.passwords" },
    ],
    steps: [
      { id: "report", to: "/device-management", label: "" },
      { id: "policy", to: "/device-management?tab=policies", label: "", perm: "bios.manage" },
      { id: "takeover", to: "/device-management?filter=locked", label: "", perm: "bios.manage" },
      { id: "settings", to: "/device-management?tab=settings", label: "", perm: "bios.manage" },
      { id: "passwords", to: "/device-management?tab=passwords", label: "", perm: "bios.passwords" },
    ],
  },
  {
    id: "osdeploy",
    modules: ["osdeploy"],
    icon: HardDriveDownload,
    perm: "devices.view",
    tint: "osdeploy",
    pages: [
      { to: "/os-deployment", label: "osd.tabs.deployments" },
      { to: "/os-deployment?tab=migrations", label: "osd.tabs.migrations" },
      { to: "/os-deployment?tab=registrations", label: "osd.tabs.registrations" },
      { to: "/os-deployment?tab=profiles", label: "osd.tabs.profiles" },
      { to: "/os-deployment?tab=media", label: "osd.tabs.media" },
      { to: "/os-deployment?tab=sources", label: "osd.tabs.sources" },
      { to: "/os-deployment?tab=drivers", label: "osd.tabs.drivers" },
    ],
    steps: [
      { id: "sources", to: "/os-deployment?tab=sources", label: "", perm: "osdeploy.manage" },
      { id: "profiles", to: "/os-deployment?tab=profiles", label: "", perm: "osdeploy.manage" },
      { id: "media", to: "/os-deployment?tab=media", label: "", perm: "osdeploy.manage" },
      { id: "deploy", to: "/os-deployment", label: "", perm: "osdeploy.deploy" },
      { id: "migrate", to: "/os-deployment?tab=migrations", label: "", perm: "osdeploy.deploy" },
    ],
  },
  {
    id: "servers",
    modules: ["windows-server"],
    icon: Server,
    perm: "devices.view",
    tint: "windows-server",
    pages: [
      { to: "/servers", label: "servers.all" },
      { to: "/servers?filter=reboot", label: "servers.tiles.reboot" },
      { to: "/servers?filter=services", label: "servers.tiles.services" },
    ],
    steps: [
      { id: "find", to: "/servers", label: "" },
      { id: "roles", to: "/servers", label: "", perm: "devices.manage" },
      { id: "watch", to: "/servers?filter=services", label: "", perm: "devices.manage" },
      { id: "harden", to: "/endpoint-management/new?template=server", label: "", perm: "config.manage", module: "endpoint-management" },
      { id: "alerts", to: "/alerts?tab=rules", label: "", perm: "alerts.manage" },
    ],
  },
  {
    id: "security",
    modules: ["security"],
    icon: ShieldEllipsis,
    perm: "devices.view",
    tint: "security",
    pages: [
      { to: "/security", label: "security.tabs.overview" },
      { to: "/vulnerabilities", label: "nav.vulnerabilities" },
      { to: "/security?tab=keys", label: "security.tabs.keys" },
      { to: "/vulnerabilities?tab=sources", label: "areas.security.sources" },
    ],
    steps: [
      { id: "status", to: "/security", label: "" },
      { id: "sources", to: "/vulnerabilities?tab=sources", label: "" },
      { id: "fix", to: "/vulnerabilities", label: "", perm: "vulns.manage" },
      { id: "alerts", to: "/alerts?tab=rules", label: "", perm: "alerts.manage" },
    ],
  },
  {
    id: "power",
    modules: ["power"],
    icon: Power,
    perm: "devices.view",
    tint: "power",
    pages: [
      { to: "/power", label: "power.tabs.devices" },
      { to: "/power?tab=schedules", label: "power.tabs.schedules" },
      { to: "/power?tab=history", label: "power.tabs.history" },
      { to: "/power?tab=settings", label: "power.tabs.settings" },
    ],
    steps: [
      { id: "prepare", to: "/power?tab=settings", label: "", perm: "power.manage" },
      { id: "schedule", to: "/power?tab=schedules", label: "", perm: "power.manage" },
      { id: "now", to: "/power", label: "" },
      { id: "history", to: "/power?tab=history", label: "" },
    ],
  },
  {
    id: "assets",
    modules: ["assets"],
    icon: Boxes,
    perm: "devices.view",
    tint: "assets",
    pages: [
      { to: "/asset-management", label: "assets.tabs.devices" },
      { to: "/asset-management?tab=licenses", label: "assets.tabs.licenses" },
    ],
    steps: [
      { id: "data", to: "/asset-management", label: "" },
      { id: "licences", to: "/asset-management?tab=licenses", label: "", perm: "assets.manage" },
      { id: "alerts", to: "/alerts?tab=rules", label: "", perm: "alerts.manage" },
    ],
  },
  {
    id: "selfservice",
    modules: ["selfservice"],
    icon: LifeBuoy,
    perm: "devices.view",
    tint: "selfservice",
    pages: [
      { to: "/selfservice", label: "selfservice.tabs.requests" },
      { to: "/selfservice?tab=help", label: "selfservice.tabs.help" },
      { to: "/selfservice?tab=catalog", label: "selfservice.tabs.catalog" },
      { to: "/selfservice?tab=settings", label: "selfservice.tabs.settings", perm: "selfservice.manage" },
    ],
    steps: [
      { id: "settings", to: "/selfservice?tab=settings", label: "", perm: "selfservice.manage" },
      { id: "catalog", to: "/selfservice?tab=catalog", label: "" },
      { id: "integrate", to: "/admin/integrations", label: "", perm: "settings.manage" },
      { id: "handle", to: "/selfservice?tab=help", label: "" },
    ],
  },
];

/** The paths (without query) that belong to an area, for the active state. */
export function areaPaths(a: Area): string[] {
  const own: Record<string, string[]> = {
    updates: ["/patches"],
    software: ["/software", "/deployments"],
    remote: ["/remote"],
    configurations: ["/configurations"],
    browsers: ["/browsers"],
    endpoint: ["/endpoint-management"],
    drivers: ["/drivers"],
    devicemgmt: ["/device-management"],
    osdeploy: ["/os-deployment"],
    servers: ["/servers"],
    security: ["/security", "/vulnerabilities"],
    power: ["/power"],
    assets: ["/asset-management"],
    selfservice: ["/selfservice"],
  };
  return [`/start/${a.id}`, ...(own[a.id] ?? [])];
}

/** Whether a path (without query) belongs to an area: its start page or one of its pages. */
export function inArea(a: Area, path: string): boolean {
  return areaPaths(a).some((p) => path === p || path.startsWith(p + "/"));
}

/**
 * The link of a menu that matches the current page best: the link with the same path and query,
 * otherwise the longest link without a query whose path holds the page (for detail pages).
 */
export function bestMatch(links: string[], pathname: string, search: string): string | undefined {
  const here = pathname + search;
  if (links.includes(here)) return here;
  const tab = new URLSearchParams(search).get("tab");
  let best: string | undefined;
  for (const to of links) {
    if (to.includes("?")) continue;
    const hit = to === "/" ? pathname === "/" : pathname === to || pathname.startsWith(to + "/");
    // A page with a tab that has no link of its own still lights up its page, but an exact
    // link for the same page without a tab only wins when no tab is open.
    if (hit && (!best || to.length > best.length) && !(tab && pathname === to && links.some((l) => l.startsWith(to + "?")))) best = to;
  }
  return best;
}
