import { useEffect, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import type { CSSProperties, ReactNode } from "react";
import {
  ArrowRight,
  ArrowUpRight,
  BellRing,
  Bug,
  Flame,
  Monitor,
  MonitorPlay,
  Package,
  Plus,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  SlidersHorizontal,
  Boxes,
  Wifi,
  WifiOff,
  type LucideIcon,
} from "lucide-react";
import { get, type ComplianceReport, type DeviceStats, type VulnSummary, type Vulnerability } from "../api";
import { KEVBadge, SeverityBadge } from "./vulnerabilities/util";
import { useAuth } from "../auth";
import { patchModules, useModules, type ModuleKey } from "../modules";

type Tone = "primary" | "success" | "warning" | "danger" | "info" | "muted";

const toneText: Record<Tone, string> = {
  primary: "text-primary",
  success: "text-success",
  warning: "text-warning",
  danger: "text-danger",
  info: "text-info",
  muted: "text-muted",
};
const toneSoft: Record<Tone, string> = {
  primary: "bg-primary/12 text-primary",
  success: "bg-success/13 text-success",
  warning: "bg-warning/14 text-warning",
  danger: "bg-danger/12 text-danger",
  info: "bg-info/13 text-info",
  muted: "bg-surface-muted text-muted",
};

// tint gives a module's colour (--fw-module-<key>, defined by every house style) to its children.
const tint = (key: string) => ({ "--tint": `var(--fw-module-${key})` }) as CSSProperties;

function Kpi({ icon: Icon, label, value, sub, tone, to }: { icon: LucideIcon; label: string; value: ReactNode; sub?: string; tone: Tone; to: string }) {
  return (
    <Link to={to} className="group rounded-lg border border-line bg-surface p-4 shadow-card transition-colors hover:border-primary/40">
      <div className="flex items-center gap-2.5">
        <span className={`grid size-8 place-items-center rounded-md ${toneSoft[tone]}`}>
          <Icon className="size-4" />
        </span>
        <span className="truncate text-[13px] font-medium text-muted">{label}</span>
      </div>
      <p className="mt-3 font-display text-3xl font-bold tracking-tight tabular-nums">{value}</p>
      {sub && <p className={`mt-0.5 truncate text-xs font-semibold ${toneText[tone]}`}>{sub}</p>}
    </Link>
  );
}

function Action({ icon: Icon, module, title, desc, to }: { icon: LucideIcon; module: string; title: string; desc: string; to: string }) {
  return (
    <Link
      to={to}
      style={tint(module)}
      className="group relative flex flex-col gap-1 overflow-hidden rounded-lg border border-line bg-[linear-gradient(160deg,color-mix(in_srgb,var(--tint)_9%,var(--fw-surface)),var(--fw-surface)_60%)] p-4 transition-colors before:absolute before:inset-x-0 before:top-0 before:h-[3px] before:bg-tint hover:border-[color-mix(in_srgb,var(--tint)_45%,transparent)]"
    >
      <span className="mb-2.5 grid size-10 place-items-center rounded-[12px] bg-tint text-white shadow-[0_6px_16px_-6px_var(--tint)]">
        <Icon className="size-5" />
      </span>
      <span className="text-sm font-semibold">{title}</span>
      <span className="text-xs text-muted">{desc}</span>
      <ArrowUpRight className="absolute top-4 right-3.5 size-4 text-muted transition-transform group-hover:translate-x-0.5 group-hover:-translate-y-0.5" />
    </Link>
  );
}

function greeting(hour: number) {
  return hour < 6 ? "night" : hour < 12 ? "morning" : hour < 18 ? "afternoon" : "evening";
}

export function Dashboard() {
  const { t, i18n } = useTranslation();
  const { can, me } = useAuth();
  const { on } = useModules();
  const securityOn = on("security");
  const [stats, setStats] = useState<DeviceStats | null>(null);
  const [comp, setComp] = useState<ComplianceReport | null>(null);
  const [alerts, setAlerts] = useState<number | null>(null);
  const [vulns, setVulns] = useState<{ sum: VulnSummary; top: Vulnerability[] } | null>(null);
  useEffect(() => {
    if (!can("devices.view") || !securityOn) return;
    const load = () =>
      Promise.all([get<VulnSummary>("/vulnerabilities/summary"), get<Vulnerability[]>("/vulnerabilities?limit=5")])
        .then(([sum, top]) => setVulns({ sum, top }))
        .catch(() => undefined);
    load();
    const id = setInterval(load, 300000);
    return () => clearInterval(id);
  }, [securityOn]);
  useEffect(() => {
    if (!can("devices.view")) return;
    const load = () =>
      get<{ open: number }>("/alerts/count")
        .then((r) => setAlerts(r.open))
        .catch(() => undefined);
    load();
    const id = setInterval(load, 60000);
    return () => clearInterval(id);
  }, []);
  useEffect(() => {
    if (!can("devices.view")) return;
    const load = () =>
      get<ComplianceReport>("/reports/compliance")
        .then(setComp)
        .catch(() => undefined);
    load();
    const id = setInterval(load, 300000);
    return () => clearInterval(id);
  }, []);
  useEffect(() => {
    if (!can("devices.view")) return;
    const load = () =>
      get<DeviceStats>("/devices/stats")
        .then(setStats)
        .catch(() => undefined);
    load();
    const id = setInterval(load, 30000);
    return () => clearInterval(id);
  }, []);
  const nf = new Intl.NumberFormat(i18n.resolvedLanguage);
  const total = stats?.total ?? 0;
  const offline = stats ? Math.max(0, stats.total - stats.online) : 0;
  const score = comp && comp.devices ? comp.score : null;
  const firstName = (me?.displayName || me?.username || "").split(/[\s@.]+/)[0];
  const platforms = stats
    ? Object.entries(stats.platform)
        .filter(([, n]) => n > 0)
        .sort((a, b) => b[1] - a[1])
    : [];
  const platformTint: Record<string, string> = { windows: "windows-update", linux: "linux-updates", macos: "software", darwin: "software" };

  type Need = { tone: Tone; icon: LucideIcon; text: string; action: string; to: string; primary?: boolean };
  const needs: Need[] = [];
  if (securityOn && vulns?.sum.kev) needs.push({ tone: "danger", icon: Flame, text: t("dashboard.needKev", { count: vulns.sum.kev }), action: t("dashboard.fix"), to: "/vulnerabilities", primary: true });
  if (on(patchModules) && comp?.patches) needs.push({ tone: "warning", icon: ShieldAlert, text: t("dashboard.needPatches", { count: comp.patches }), action: t("dashboard.review"), to: "/patches" });
  if (alerts) needs.push({ tone: "warning", icon: BellRing, text: t("dashboard.needAlerts", { count: alerts }), action: t("dashboard.review"), to: "/alerts" });
  if (offline) needs.push({ tone: "muted", icon: WifiOff, text: t("dashboard.needOffline", { count: offline }), action: t("dashboard.review"), to: "/devices?status=offline" });

  const actions = [
    { icon: RefreshCw, module: "windows-update", title: t("dashboard.actPatch"), desc: comp?.patches ? t("dashboard.actPatchDesc", { count: comp.patches }) : t("dashboard.actPatchOk"), to: "/patches", module2: patchModules },
    { icon: Package, module: "software", title: t("dashboard.actSoftware"), desc: t("dashboard.actSoftwareDesc"), to: "/software" },
    { icon: MonitorPlay, module: "remote", title: t("dashboard.actRemote"), desc: t("dashboard.actRemoteDesc"), to: "/remote", perm: "remote.control" },
    { icon: ShieldAlert, module: "security", title: t("dashboard.actVulns"), desc: vulns ? t("dashboard.actVulnsDesc", { count: vulns.sum.cves, kev: vulns.sum.kev }) : t("dashboard.actVulnsNone"), to: "/vulnerabilities" },
    { icon: SlidersHorizontal, module: "configurations", title: t("dashboard.actConfig"), desc: t("dashboard.actConfigDesc"), to: "/configurations" },
    { icon: Boxes, module: "assets", title: t("dashboard.actAssets"), desc: t("dashboard.actAssetsDesc"), to: "/asset-management" },
  ].filter((a) => (!a.perm || can(a.perm as Parameters<typeof can>[0])) && on(("module2" in a ? a.module2 : a.module) as ModuleKey | ModuleKey[]));

  return (
    <div className="space-y-5">
      <section className="relative grid gap-6 overflow-hidden rounded-xl bg-[radial-gradient(600px_260px_at_85%_0%,color-mix(in_srgb,var(--fw-brand-to)_50%,transparent),transparent_70%),radial-gradient(500px_300px_at_0%_120%,color-mix(in_srgb,var(--fw-accent)_20%,transparent),transparent_70%),linear-gradient(120deg,color-mix(in_srgb,var(--fw-sidebar)_92%,var(--fw-brand-from)),color-mix(in_srgb,var(--fw-brand-from)_65%,var(--fw-sidebar))_60%,var(--fw-brand-from))] p-7 text-white lg:grid-cols-[1fr_auto]">
        <div className="pointer-events-none absolute inset-0 bg-[linear-gradient(rgb(255_255_255/0.05)_1px,transparent_1px),linear-gradient(90deg,rgb(255_255_255/0.05)_1px,transparent_1px)] [mask-image:linear-gradient(90deg,transparent_30%,#000)] bg-[size:28px_28px]" />
        <div className="relative flex flex-col justify-center">
          <p className="flex items-center gap-2 text-xs font-semibold text-white/75">
            <span className="size-2 rounded-full bg-accent shadow-[0_0_0_4px_color-mix(in_srgb,var(--fw-accent)_30%,transparent)]" />
            {t("dashboard.live")}
          </p>
          <h1 className="mt-2.5 text-3xl font-bold tracking-tight">{t(`dashboard.greeting.${greeting(new Date().getHours())}`, { name: firstName })}</h1>
          <p className="mt-1.5 text-[15px] text-white/80">
            {total === 0 ? t("dashboard.subtitle") : needs.length ? t("dashboard.needsCount", { count: needs.length }) : t("dashboard.allGood")}
          </p>
        </div>
        {score !== null && comp && (
          <Link to="/reports" className="relative flex items-center gap-5 rounded-lg border border-white/15 bg-white/10 py-4 pr-6 pl-4 backdrop-blur-md hover:bg-white/15">
            <div className="relative size-[92px]">
              <svg viewBox="0 0 120 120" className="size-full -rotate-90" aria-hidden>
                <circle cx="60" cy="60" r="50" fill="none" stroke="rgb(255 255 255 / 0.14)" strokeWidth="11" />
                <circle
                  cx="60"
                  cy="60"
                  r="50"
                  fill="none"
                  stroke="var(--fw-accent)"
                  strokeWidth="11"
                  strokeLinecap="round"
                  strokeDasharray={`${(score / 100) * 314} 314`}
                  className="drop-shadow-[0_0_6px_color-mix(in_srgb,var(--fw-accent)_60%,transparent)]"
                />
              </svg>
              <p className="absolute inset-0 grid place-items-center text-2xl font-bold tracking-tight tabular-nums">{score}</p>
            </div>
            <div>
              <p className="text-xs font-semibold tracking-wider text-white/75 uppercase">{t("dashboard.health")}</p>
              <p className="my-1.5">
                <span className={`rounded-full px-2.5 py-0.5 text-xs font-semibold ${score >= 90 ? "bg-accent text-accent-contrast" : score >= 70 ? "bg-warning text-white" : "bg-danger text-white"}`}>
                  {t(score >= 90 ? "dashboard.healthGood" : score >= 70 ? "dashboard.healthFair" : "dashboard.healthPoor")}
                </span>
              </p>
              <p className="max-w-[200px] text-xs text-white/75">{t("dashboard.compliantOf", { count: comp.compliant, total: comp.devices })}</p>
            </div>
          </Link>
        )}
      </section>

      <div className="grid gap-3.5 sm:grid-cols-2 lg:grid-cols-3 min-[1900px]:grid-cols-6">
        <Kpi icon={Monitor} tone="primary" label={t("dashboard.devices")} value={nf.format(total)} sub={platforms.map(([p, n]) => `${nf.format(n)} ${t(`dashboard.platform.${p}`, { defaultValue: p })}`).join(" · ")} to="/devices" />
        <Kpi icon={Wifi} tone="success" label={t("dashboard.online")} value={nf.format(stats?.online ?? 0)} sub={total ? t("dashboard.ofFleet", { pct: Math.round(((stats?.online ?? 0) / total) * 100) }) : undefined} to="/devices?status=online" />
        <Kpi icon={ShieldCheck} tone={score === null ? "muted" : score >= 90 ? "success" : score >= 70 ? "warning" : "danger"} label={t("dashboard.compliance")} value={score === null ? "–" : `${score}%`} sub={comp ? t("dashboard.compliantOf", { count: comp.compliant, total: comp.devices }) : undefined} to="/reports" />
        {securityOn && <Kpi icon={Bug} tone={vulns?.sum.kev ? "danger" : "info"} label={t("dashboard.openCves")} value={vulns ? nf.format(vulns.sum.cves) : "–"} sub={vulns ? t("dashboard.exploited", { count: vulns.sum.kev }) : undefined} to="/vulnerabilities"  />}
        <Kpi icon={ShieldAlert} tone={comp?.patches ? "warning" : "success"} label={t("dashboard.missingPatches")} value={comp?.patches ?? "–"} sub={t("dashboard.securityDevices")} to="/reports?tab=patches" />
        <Kpi icon={BellRing} tone={alerts ? "danger" : "success"} label={t("dashboard.openAlerts")} value={alerts ?? "–"} sub={alerts === 0 ? t("dashboard.noAlerts") : undefined} to="/alerts" />
      </div>

      {total === 0 && stats ? (
        <div className="grid place-items-center rounded-lg border border-dashed border-line bg-surface px-6 py-16 text-center">
          <span className="grid size-14 place-items-center rounded-xl bg-gradient-brand text-white shadow-[0_10px_28px_-8px_var(--fw-brand-from)]">
            <Monitor className="size-7" strokeWidth={1.6} />
          </span>
          <p className="mt-4 max-w-sm text-sm text-muted">{t("dashboard.empty")}</p>
          {can("devices.manage") && (
            <Link to="/devices" className="mt-4 inline-flex h-9 items-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-contrast hover:bg-primary-hover">
              <Plus className="size-4" /> {t("addClient.button")}
            </Link>
          )}
        </div>
      ) : (
        <div className="grid gap-5 xl:grid-cols-[1.35fr_1fr]">
          <section className="rounded-lg border border-line bg-surface p-5 shadow-card">
            <h2 className="text-base font-semibold">{t("dashboard.actions")}</h2>
            <p className="mt-0.5 text-sm text-muted">{t("dashboard.actionsHint")}</p>
            <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {actions.map((a) => (
                <Action key={a.to} icon={a.icon} module={a.module} title={a.title} desc={a.desc} to={a.to} />
              ))}
            </div>
          </section>
          <section className="rounded-lg border border-line bg-surface p-5 shadow-card">
            <h2 className="text-base font-semibold">{t("dashboard.attention")}</h2>
            {needs.length === 0 ? (
              <p className="mt-4 flex items-center gap-2 text-sm text-success">
                <ShieldCheck className="size-4" /> {t("dashboard.allGood")}
              </p>
            ) : (
              <ul className="mt-3 divide-y divide-line">
                {needs.map((n) => (
                  <li key={n.to} className="flex items-center gap-3 py-2.5">
                    <span className={`grid size-8 shrink-0 place-items-center rounded-md ${toneSoft[n.tone]}`}>
                      <n.icon className="size-4" />
                    </span>
                    <span className="min-w-0 flex-1 text-sm font-medium">{n.text}</span>
                    <Link
                      to={n.to}
                      className={`inline-flex h-8 shrink-0 items-center rounded-md px-3 text-xs font-semibold ${n.primary ? "bg-primary text-primary-contrast hover:bg-primary-hover" : "border border-line hover:bg-surface-muted"}`}
                    >
                      {n.action}
                    </Link>
                  </li>
                ))}
              </ul>
            )}
            {platforms.length > 0 && (
              <div className="mt-4 border-t border-line pt-4">
                <h3 className="text-xs font-semibold tracking-wider text-muted uppercase">{t("dashboard.platforms")}</h3>
                <div className="mt-2.5 flex h-2.5 gap-[3px] overflow-hidden rounded-md">
                  {platforms.map(([p, n]) => (
                    <i key={p} className="block h-full rounded-[3px] bg-tint" style={{ ...tint(platformTint[p] ?? "assets"), width: `${(n / total) * 100}%` }} />
                  ))}
                </div>
                <div className="mt-2.5 flex flex-wrap gap-x-4 gap-y-1.5 text-xs text-muted">
                  {platforms.map(([p, n]) => (
                    <span key={p} className="flex items-center gap-1.5">
                      <i className="size-2 rounded-[3px] bg-tint" style={tint(platformTint[p] ?? "assets")} />
                      {t(`dashboard.platform.${p}`, { defaultValue: p })} <b className="font-semibold text-fg tabular-nums">{nf.format(n)}</b>
                    </span>
                  ))}
                </div>
              </div>
            )}
          </section>
        </div>
      )}

      {securityOn && vulns && vulns.top.length > 0 && (
        <section className="rounded-lg border border-line bg-surface shadow-card">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-5 py-4">
            <div className="flex items-center gap-2">
              <Bug className="size-4 text-muted" />
              <h2 className="text-base font-semibold">{t("dashboard.vulnerabilities")}</h2>
            </div>
            <p className="text-sm text-muted">
              {t("dashboard.vulnSummary", {
                cves: vulns.sum.cves,
                critical: vulns.sum.bySeverity.critical ?? 0,
                kev: vulns.sum.kev,
                devices: vulns.sum.devices,
              })}
            </p>
          </div>
          <ul className="divide-y divide-line">
            {vulns.top.map((v) => (
              <li key={v.cve} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-5 py-3 text-sm">
                <Link to={`/vulnerabilities/${v.cve}`} className="font-mono font-medium hover:text-primary">
                  {v.cve}
                </Link>
                <SeverityBadge severity={v.severity} score={v.score} />
                {v.kev && <KEVBadge ransomware={v.ransomware} />}
                <span className="min-w-0 flex-1 truncate text-muted">{v.title || v.products.join(", ")}</span>
                <span className="text-muted tabular-nums">{t("dashboard.vulnDevices", { count: v.devices })}</span>
              </li>
            ))}
          </ul>
          <div className="border-t border-line px-5 py-3 text-sm">
            <Link to="/vulnerabilities" className="inline-flex items-center gap-1 font-medium text-primary hover:underline">
              {t("dashboard.allVulnerabilities")} <ArrowRight className="size-3.5" />
            </Link>
          </div>
        </section>
      )}
    </div>
  );
}
