import type { ReactNode } from "react";
import type { TFunction } from "i18next";
import { BatteryCharging, Globe, HardDrive, LayoutTemplate, LaptopMinimalCheck, LockKeyhole, Monitor, MonitorSmartphone, Printer, ServerCog, ShieldCheck, ShieldHalf, ShieldUser, Usb, Wand2, type LucideIcon } from "lucide-react";
import type {
  AccessLevels,
  AdminSettings,
  BitLockerSettings,
  BrowserSettings,
  DefenderSettings,
  DeviceControlSettings,
  DriveSettings,
  Platform,
  PolicyDeviceKind,
  PolicyStepKey,
  PowerSettings,
  PrinterSettings,
  RemoteDesktopSettings,
  SecurityBaselineSettings,
  ServerHardeningSettings,
  WorkstationStep,
} from "../../api";
import { BrowserForm, DrivesForm, LocalGroupsForm, PowerForm, PrintersForm, defaultSettings, groupLabel } from "../configurations/forms";
import { DefenderForm, RemoteDesktopForm, defenderDefaults, defenderSummary, rdpDefaults, rdpSummary } from "./standalone";
import { BitLockerForm, DeviceControlForm, SecurityBaselineForm, ServerHardeningForm, WorkstationForm, baselineKeys, hardeningKeys } from "./forms";

// The wizard steps of Endpoint Management. Keys and modules match the
// server's steps (internal/epm); the server says which modules are on.

export type StepFormProps = { value: unknown; onChange: (v: unknown) => void; platform: Platform; levels: AccessLevels };

export type StepDef = {
  key: PolicyStepKey;
  icon: LucideIcon;
  defaults: (platform: Platform) => unknown;
  Form: (p: StepFormProps) => ReactNode;
  // summary lists what the step sets, in a few words each.
  summary: (v: unknown, t: TFunction) => string[];
};

const dc = (v: unknown) => v as DeviceControlSettings;

export const stepDefs: StepDef[] = [
  {
    key: "deviceControl",
    icon: Usb,
    defaults: () => ({ removableStorage: "block", disableAutorun: true }) satisfies DeviceControlSettings,
    Form: ({ value, onChange, platform, levels }) => <DeviceControlForm value={dc(value)} onChange={onChange} platform={platform} levels={levels} />,
    summary: (v, t) => {
      const d = dc(v);
      const out = (["removableStorage", "phones", "optical"] as const)
        .filter((k) => d[k])
        .map((k) => `${t(`endpoint.dc.kinds.${k}`)}: ${t(`endpoint.dc.levels.${d[k]}`)}`);
      if (d.blockExecute) out.push(t("endpoint.dc.blockExecute"));
      if (d.disableAutorun) out.push(t("endpoint.dc.autorun"));
      return out;
    },
  },
  {
    key: "securityBaseline",
    icon: ShieldCheck,
    defaults: () =>
      ({ defenderRealtime: true, puaProtection: true, cloudProtection: true, smartScreen: true, firewallOn: true, disableLlmnr: true, disableSmb1: true }) satisfies SecurityBaselineSettings,
    Form: ({ value, onChange }) => <SecurityBaselineForm value={value as SecurityBaselineSettings} onChange={onChange} />,
    summary: (v, t) => baselineKeys.filter((k) => (v as SecurityBaselineSettings)[k]).map((k) => t(`endpoint.sb.${k}`)),
  },
  {
    key: "defender",
    icon: ShieldHalf,
    defaults: () => defenderDefaults(),
    Form: ({ value, onChange }) => <DefenderForm value={value as DefenderSettings} onChange={onChange} />,
    summary: (v, t) => defenderSummary(v as DefenderSettings, t),
  },
  {
    key: "serverHardening",
    icon: ServerCog,
    defaults: () => ({ smbSigning: true, ntlmv2Only: true, restrictAnonymous: true, legacyTlsOff: true, rdpNla: true }) satisfies ServerHardeningSettings,
    Form: ({ value, onChange }) => <ServerHardeningForm value={value as ServerHardeningSettings} onChange={onChange} />,
    summary: (v, t) => hardeningKeys.filter((k) => (v as ServerHardeningSettings)[k]).map((k) => t(`endpoint.sh.${k}`)),
  },
  {
    key: "bitlocker",
    icon: LockKeyhole,
    defaults: () => ({ encryptOs: true, encryptFixed: true, method: "xts_aes256", usedSpaceOnly: true }) satisfies BitLockerSettings,
    Form: ({ value, onChange }) => <BitLockerForm value={value as BitLockerSettings} onChange={onChange} />,
    summary: (v, t) => {
      const b = v as BitLockerSettings;
      const out: string[] = [];
      if (b.encryptOs) out.push(t("endpoint.bl.encryptOs"));
      if (b.encryptFixed) out.push(t("endpoint.bl.encryptFixed"));
      out.push(b.method === "xts_aes128" ? "XTS-AES 128" : "XTS-AES 256");
      return out;
    },
  },
  {
    key: "workstation",
    icon: Monitor,
    defaults: () =>
      ({ wallpaper: "", wallpaperStyle: "fill", lockMinutes: 10, look: { theme: "light", taskbarAlign: "left", search: "icon", hideWidgets: true, disableCopilot: false, showExtensions: true, icons: { thisPc: true, recycleBin: true } } }) satisfies WorkstationStep,
    Form: ({ value, onChange }) => <WorkstationForm value={value as WorkstationStep} onChange={onChange} />,
    summary: (v, t) => {
      const w = v as WorkstationStep;
      const out: string[] = [];
      if (w.wallpaper) out.push(t("endpoint.ws.sumWallpaper"));
      if (w.lockMinutes) out.push(t("endpoint.ws.sumLock", { count: w.lockMinutes }));
      if (w.look?.theme) out.push(t(`endpoint.ws.themes.${w.look.theme}`));
      if (w.look?.taskbarAlign) out.push(t("endpoint.ws.sumTaskbar", { align: t(`endpoint.ws.align.${w.look.taskbarAlign}`).toLowerCase() }));
      if (w.look?.hideWidgets) out.push(t("endpoint.ws.hideWidgets"));
      if (w.look?.disableCopilot) out.push(t("endpoint.ws.disableCopilot"));
      if (w.look?.shortcuts?.length) out.push(t("endpoint.ws.sumShortcuts", { count: w.look.shortcuts.length }));
      return out;
    },
  },
  {
    key: "power",
    icon: BatteryCharging,
    defaults: (p) => defaultSettings("power", p),
    Form: ({ value, onChange }) => <PowerForm value={value as PowerSettings} onChange={onChange} />,
    summary: (v, t) => (Object.keys(v as PowerSettings).length ? [t("endpoint.sum.settings", { count: Object.keys(v as PowerSettings).length })] : []),
  },
  {
    key: "browser",
    icon: Globe,
    defaults: (p) => defaultSettings("browser", p),
    Form: ({ value, onChange }) => <BrowserForm value={value as BrowserSettings} onChange={onChange} />,
    summary: (v) => [(v as BrowserSettings).homepage || ""].filter(Boolean),
  },
  {
    key: "drives",
    icon: HardDrive,
    defaults: (p) => defaultSettings("drives", p),
    Form: ({ value, onChange }) => <DrivesForm value={value as DriveSettings} onChange={onChange} />,
    summary: (v) => (v as DriveSettings).drives.map((d) => `${d.letter}: ${d.path}`),
  },
  {
    key: "printers",
    icon: Printer,
    defaults: (p) => defaultSettings("printers", p),
    Form: ({ value, onChange }) => <PrintersForm value={value as PrinterSettings} onChange={onChange} />,
    summary: (v) => (v as PrinterSettings).printers.map((p) => p.name || p.path || p.address || "").filter(Boolean),
  },
  {
    key: "admins",
    icon: ShieldUser,
    defaults: (p) => defaultSettings("admins", p),
    Form: ({ value, onChange }) => <LocalGroupsForm value={value as AdminSettings} onChange={onChange} />,
    summary: (v, t) => {
      const a = v as AdminSettings;
      const out = a.members.length ? [`${t("configs.admins.groups.administrators.name")}: ${a.members.join(", ")}`] : [];
      for (const g of a.groups ?? []) if (g.members.length) out.push(`${groupLabel(g, t)}: ${g.members.join(", ")}`);
      return out;
    },
  },
  {
    key: "remoteDesktop",
    icon: MonitorSmartphone,
    defaults: () => rdpDefaults(),
    Form: ({ value, onChange }) => <RemoteDesktopForm value={value as RemoteDesktopSettings} onChange={onChange} />,
    summary: (v, t) => rdpSummary(v as RemoteDesktopSettings, t),
  },
];

export const stepDef = (key: string) => stepDefs.find((s) => s.key === key);

// stepFits tells whether a step can be part of a policy for this kind of device.
export const stepFits = (s: { kinds?: PolicyDeviceKind[] }, kind: PolicyDeviceKind) => !s.kinds?.length || s.kinds.includes(kind);

export const deviceKinds: PolicyDeviceKind[] = ["", "workstation", "server"];

// Templates pick the steps a policy starts with; kind, when set, is the
// kind of device the policy then targets.
export type Template = { key: string; icon: LucideIcon; steps: PolicyStepKey[]; platforms: Platform[]; kind?: PolicyDeviceKind };

export const templates: Template[] = [
  { key: "deviceControl", icon: Usb, steps: ["deviceControl"], platforms: ["windows", "linux"] },
  { key: "workstation", icon: LayoutTemplate, steps: ["workstation", "deviceControl", "securityBaseline", "power"], platforms: ["windows"] },
  { key: "security", icon: ShieldCheck, steps: ["securityBaseline", "bitlocker", "deviceControl"], platforms: ["windows"] },
  { key: "standalone", icon: LaptopMinimalCheck, steps: ["securityBaseline", "defender", "admins", "remoteDesktop"], platforms: ["windows"], kind: "workstation" },
  { key: "server", icon: ServerCog, steps: ["serverHardening", "securityBaseline"], platforms: ["windows"], kind: "server" },
  { key: "blank", icon: Wand2, steps: [], platforms: ["windows", "linux"] },
];
