import type { LucideIcon } from "lucide-react";
import type { Permission } from "./api";
import type { ModuleKey } from "./modules";
import {
  Bell,
  Blocks,
  Bot,
  Cloud,
  ScrollText,
  DatabaseBackup,
  FileBarChart,
  FolderTree,
  KeyRound,
  LayoutDashboard,
  MapPin,
  Mail,
  Network,
  Monitor,
  Palette,
  Plug,
  RefreshCw,
  Server,
  Settings,
  ShieldHalf,
  SatelliteDish,
  Users,
} from "lucide-react";

export type NavItem = {
  path: string;
  label: string; // i18n key
  icon: LucideIcon;
  phase?: number; // planned phase while not built yet
  perm?: Permission; // hidden for users without this permission
  badge?: "alerts" | "selfservice"; // shows a live count
  module?: ModuleKey | ModuleKey[]; // hidden while the module (all of them) is off
};

export type NavGroup = { label: string; items: NavItem[] };

// The pages of the Fleet area (dashboard, endpoints, insights): the first item
// of the dock in the top bar. Its pages show in the menu on the left while you
// are in it. The modules (patching, software, remote control, ...) are the
// other dock items, see moduleNav.ts.
export const fleetNav: NavGroup[] = [
  {
    label: "nav.overview",
    items: [{ path: "/", label: "nav.dashboard", icon: LayoutDashboard }],
  },
  {
    label: "nav.endpoints",
    items: [
      { path: "/devices", label: "nav.devices", icon: Monitor, perm: "devices.view" },
      { path: "/groups", label: "nav.groups", icon: FolderTree, perm: "devices.view" },
      { path: "/intune", label: "nav.intune", icon: Cloud, perm: "intune.view", module: "intune" },
    ],
  },
  {
    label: "nav.insights",
    items: [
      { path: "/reports", label: "nav.reports", icon: FileBarChart, perm: "devices.view" },
      { path: "/alerts", label: "nav.alerts", icon: Bell, perm: "devices.view", badge: "alerts" },
    ],
  },
];

// The administration pages: always at the bottom of the menu on the left.
export const adminNav: NavGroup = {
  label: "nav.administration",
  items: [
    { path: "/admin/modules", label: "nav.modules", icon: Blocks, perm: "settings.manage" },
    { path: "/admin/users", label: "nav.users", icon: Users, perm: "users.manage" },
    { path: "/admin/authentication", label: "nav.authentication", icon: KeyRound, perm: "settings.manage" },
    { path: "/admin/mail", label: "nav.mail", icon: Mail, perm: "settings.manage" },
    { path: "/admin/integrations", label: "nav.integrations", icon: Plug, perm: "settings.manage" },
    { path: "/admin/mcp", label: "nav.mcp", icon: Bot, perm: "settings.manage", module: "mcp" },
    { path: "/admin/backup", label: "nav.backup", icon: DatabaseBackup, perm: "backup.manage" },
    { path: "/admin/appliance", label: "nav.appliance", icon: Server, perm: "system.update" },
    { path: "/admin/agent-updates", label: "nav.agentUpdates", icon: RefreshCw, perm: "agents.manage" },
    { path: "/admin/gateways", label: "nav.gateways", icon: ShieldHalf, perm: "settings.manage" },
    { path: "/admin/sites", label: "nav.sites", icon: MapPin, perm: "settings.manage" },
    { path: "/admin/distribution", label: "nav.distribution", icon: SatelliteDish, perm: "settings.manage" },
    { path: "/admin/reverse-proxy", label: "nav.reverseProxy", icon: Network, perm: "settings.manage" },
    { path: "/admin/branding", label: "nav.branding", icon: Palette, perm: "settings.manage" },
    { path: "/admin/audit", label: "nav.audit", icon: ScrollText, perm: "audit.view" },
    { path: "/admin/settings", label: "nav.settings", icon: Settings, perm: "settings.manage" },
  ],
};

// Every page of the menu on the left (Fleet and administration).
export const navigation: NavGroup[] = [...fleetNav, adminNav];

/** Whether a path belongs to the Fleet area (its pages and their detail pages). */
export function isFleetPath(path: string): boolean {
  return fleetNav.some((g) => g.items.some((i) => (i.path === "/" ? path === "/" : path === i.path || path.startsWith(i.path + "/"))));
}
