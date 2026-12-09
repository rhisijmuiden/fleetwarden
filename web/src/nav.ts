import type { LucideIcon } from "lucide-react";
import type { Permission } from "./api";
import { patchModules, type ModuleKey } from "./modules";
import {
  Bell,
  Blocks,
  Bot,
  Boxes,
  Bug,
  Cpu,
  ScrollText,
  DatabaseBackup,
  FileBarChart,
  FolderTree,
  HardDriveDownload,
  KeyRound,
  LayoutDashboard,
  LifeBuoy,
  Mail,
  Network,
  Monitor,
  MonitorCog,
  MonitorPlay,
  Package,
  Palette,
  Plug,
  Power,
  RefreshCw,
  Rocket,
  Settings,
  SlidersHorizontal,
  ShieldCheck,
  ShieldEllipsis,
  ShieldHalf,
  Users,
  Warehouse,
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

// Menu grouped by task: what you look at, what you manage, what you learn, how you configure.
export const navigation: NavGroup[] = [
  {
    label: "nav.overview",
    items: [{ path: "/", label: "nav.dashboard", icon: LayoutDashboard }],
  },
  {
    label: "nav.endpoints",
    items: [
      { path: "/devices", label: "nav.devices", icon: Monitor, perm: "devices.view" },
      { path: "/groups", label: "nav.groups", icon: FolderTree, perm: "devices.view" },
      { path: "/asset-management", label: "nav.assets", icon: Boxes, perm: "devices.view", module: "assets" },
    ],
  },
  {
    label: "nav.management",
    items: [
      { path: "/patches", label: "nav.patches", icon: ShieldCheck, perm: "devices.view", module: patchModules },
      { path: "/vulnerabilities", label: "nav.vulnerabilities", icon: Bug, perm: "devices.view", module: "security" },
      { path: "/drivers", label: "nav.drivers", icon: Cpu, perm: "devices.view", module: "drivers" },
      { path: "/software", label: "nav.software", icon: Package, perm: "devices.view", module: "software" },
      { path: "/deployments", label: "nav.deployments", icon: Rocket, perm: "devices.view", module: "software" },
      { path: "/endpoint-management", label: "nav.endpointManagement", icon: MonitorCog, perm: "devices.view", module: "endpoint-management" },
      { path: "/configurations", label: "nav.configurations", icon: SlidersHorizontal, perm: "devices.view", module: "configurations" },
      { path: "/os-deployment", label: "nav.osdeploy", icon: HardDriveDownload, perm: "devices.view", module: "osdeploy" },
      { path: "/power", label: "nav.power", icon: Power, perm: "devices.view", module: "power" },
      { path: "/remote", label: "nav.remote", icon: MonitorPlay, perm: "remote.control", module: "remote" },
      { path: "/selfservice", label: "nav.selfservice", icon: LifeBuoy, perm: "devices.view", badge: "selfservice", module: "selfservice" },
    ],
  },
  {
    label: "nav.insights",
    items: [
      { path: "/reports", label: "nav.reports", icon: FileBarChart, perm: "devices.view" },
      { path: "/alerts", label: "nav.alerts", icon: Bell, perm: "devices.view", badge: "alerts" },
      { path: "/security", label: "nav.security", icon: ShieldEllipsis, perm: "devices.view", module: "security" },
    ],
  },
  {
    label: "nav.administration",
    items: [
      { path: "/admin/modules", label: "nav.modules", icon: Blocks, perm: "settings.manage" },
      { path: "/admin/users", label: "nav.users", icon: Users, perm: "users.manage" },
      { path: "/admin/authentication", label: "nav.authentication", icon: KeyRound, perm: "settings.manage" },
      { path: "/admin/mail", label: "nav.mail", icon: Mail, perm: "settings.manage" },
      { path: "/admin/integrations", label: "nav.integrations", icon: Plug, perm: "settings.manage" },
      { path: "/admin/mcp", label: "nav.mcp", icon: Bot, perm: "settings.manage", module: "mcp" },
      { path: "/admin/backup", label: "nav.backup", icon: DatabaseBackup, perm: "backup.manage" },
      { path: "/admin/agent-updates", label: "nav.agentUpdates", icon: RefreshCw, perm: "agents.manage" },
      { path: "/admin/gateways", label: "nav.gateways", icon: ShieldHalf, perm: "settings.manage" },
      { path: "/admin/distribution", label: "nav.distribution", icon: Warehouse, perm: "settings.manage" },
      { path: "/admin/reverse-proxy", label: "nav.reverseProxy", icon: Network, perm: "settings.manage" },
      { path: "/admin/branding", label: "nav.branding", icon: Palette, perm: "settings.manage" },
      { path: "/admin/audit", label: "nav.audit", icon: ScrollText, perm: "audit.view" },
      { path: "/admin/settings", label: "nav.settings", icon: Settings, perm: "settings.manage" },
    ],
  },
];
