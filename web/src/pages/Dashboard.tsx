// The dashboard: the herd (one mark per device, per group or site), four key
// figures, what needs attention, quick actions and the top vulnerabilities.
import { memo, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowRight, Boxes, ChevronRight, MonitorPlay, Package, Plus, RefreshCw, ShieldAlert, SlidersHorizontal, type LucideIcon } from "lucide-react";
import { get, type ComplianceReport, type DeviceList, type DeviceStats, type PatchPolicies, type VulnDeviceSummary, type VulnSummary, type Vulnerability } from "../api";
import { KEVBadge, SeverityBadge } from "./vulnerabilities/util";
import { useAuth } from "../auth";
import { patchModules, useModules, type ModuleKey } from "../modules";

// ---- data ----

type HerdStatus = "vulnerable" | "update" | "offline" | "healthy";
const statuses: HerdStatus[] = ["healthy", "update", "vulnerable", "offline"];

/** What the herd needs of a device, kept small: the list can hold thousands. */
type HerdDevice = { id: string; name: string; groupId: number; groupName: string; siteId: number | null; siteName: string; online: boolean; update: boolean };

const pageSize = 1000;
/** The herd reads at most this many devices (5 pages). */
const maxDevices = 5000;
/** Marks per card; the rest shows as "+N". */
const maxDots = 160;

async function loadHerd(signal: AbortSignal): Promise<{ devices: HerdDevice[]; total: number }> {
  const page = (offset: number) => get<DeviceList>(`/devices?limit=${pageSize}&offset=${offset}&sort=hostname`, signal);
  const first = await page(0);
  const pages = Math.min(Math.ceil(first.total / pageSize), maxDevices / pageSize);
  const rest = await Promise.all(Array.from({ length: Math.max(0, pages - 1) }, (_, i) => page((i + 1) * pageSize)));
  const devices = [first, ...rest].flatMap((l) =>
    l.items.map((d) => ({
      id: d.id,
      name: d.hostname,
      groupId: d.groupId,
      groupName: d.groupName,
      siteId: d.siteId ?? null,
      siteName: d.siteName ?? "",
      online: d.online,
      update: d.patchMissing > 0 || d.patchRebootPending,
    })),
  );
  return { devices, total: first.total };
}

function usePoll<T>(enabled: boolean, load: (signal: AbortSignal) => Promise<T>, everyMs: number, deps: unknown[] = []): T | null {
  const [v, setV] = useState<T | null>(null);
  useEffect(() => {
    if (!enabled) {
      setV(null);
      return;
    }
    let ctrl = new AbortController();
    const run = () => {
      ctrl.abort();
      ctrl = new AbortController();
      load(ctrl.signal)
        .then(setV)
        .catch(() => undefined);
    };
    run();
    // Not while the tab is hidden.
    const id = setInterval(() => !document.hidden && run(), everyMs);
    return () => {
      clearInterval(id);
      ctrl.abort();
    };
  }, [enabled, ...deps]);
  return v;
}

// ---- herd ----

type Flock = { key: string; name: string; to: string; devices: HerdDevice[]; counts: Record<HerdStatus, number> };

/** One mark per device. Shapes differ as well as colours, so the state never depends on colour alone. */
function Mark({ status, className = "" }: { status: HerdStatus; className?: string }) {
  const shape: Record<HerdStatus, string> = {
    healthy: "rounded-full bg-herd-healthy",
    update: "rounded-full bg-herd-update",
    vulnerable: "rounded-[2px] bg-herd-vulnerable",
    offline: "rounded-full border-[1.5px] border-herd-offline",
  };
  return <span className={`inline-block size-2 shrink-0 ${shape[status]} ${className}`} />;
}

const FlockCard = memo(function FlockCard({ flock, statusOf, labels }: { flock: Flock; statusOf: (d: HerdDevice) => HerdStatus; labels: Record<HerdStatus, string> }) {
  const { t, i18n } = useTranslation();
  const nf = new Intl.NumberFormat(i18n.resolvedLanguage);
  const total = flock.devices.length;
  // Above the limit every device that needs something stays visible; healthy ones fill the rest.
  const shown = useMemo(() => {
    if (total <= maxDots) return flock.devices;
    const keep = new Set<string>();
    for (const d of flock.devices) if (keep.size < maxDots && statusOf(d) !== "healthy") keep.add(d.id);
    // Healthy devices are sampled evenly, so the herd keeps its natural spread.
    const healthy = flock.devices.filter((d) => statusOf(d) === "healthy");
    const room = maxDots - keep.size;
    for (let i = 0; i < room && healthy.length; i++) keep.add(healthy[Math.floor((i * healthy.length) / room)].id);
    return flock.devices.filter((d) => keep.has(d.id));
  }, [flock.devices, statusOf]);
  const hidden = total - shown.length;
  const ok = total ? Math.round((flock.counts.healthy / total) * 100) : 0;
  return (
    <Link
      to={flock.to}
      aria-label={t("dashboard.herd.open", {
        name: flock.name,
        count: total,
        healthy: flock.counts.healthy,
        update: flock.counts.update,
        vulnerable: flock.counts.vulnerable,
        offline: flock.counts.offline,
      })}
      className="group flex flex-col rounded-xl border border-line bg-bg/70 p-4 outline-none transition-colors hover:border-primary-soft-border hover:bg-surface focus-visible:ring-2 focus-visible:ring-primary"
    >
      <div className="flex items-baseline gap-3">
        <h3 className="min-w-0 flex-1 truncate text-[15px] font-semibold tracking-[-0.01em]">{flock.name}</h3>
        <span className="font-mono text-xs text-muted tabular-nums">{nf.format(total)}</span>
      </div>
      <div className="mt-3 flex flex-1 flex-wrap content-start items-center gap-[5px]">
        {shown.map((d) => {
          const s = statusOf(d);
          return (
            <span key={d.id} title={`${d.name} · ${labels[s]}`} className="leading-none">
              <Mark status={s} />
            </span>
          );
        })}
        {hidden > 0 && (
          <span className="ml-1 font-mono text-[11px] leading-[8px] text-muted tabular-nums" title={t("dashboard.herd.moreTitle", { count: hidden })}>
            +{nf.format(hidden)}
          </span>
        )}
      </div>
      <div className="mt-3.5 flex items-center gap-x-3 gap-y-1 font-mono text-[11px] text-muted tabular-nums" aria-hidden>
        <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
          {statuses
            .filter((s) => flock.counts[s] > 0)
            .map((s) => (
              <span key={s} className="flex items-center gap-1.5">
                <Mark status={s} />
                {nf.format(flock.counts[s])}
              </span>
            ))}
        </span>
        <span className="ml-auto flex shrink-0 items-center gap-1 text-fg">
          {ok}%
          <ChevronRight className="size-3.5 text-muted transition-transform group-hover:translate-x-0.5" />
        </span>
      </div>
    </Link>
  );
});

function Herd({ vulnerable }: { vulnerable: Set<string> | null }) {
  const { t, i18n } = useTranslation();
  const { me } = useAuth();
  const nf = new Intl.NumberFormat(i18n.resolvedLanguage);
  const herd = usePoll(true, loadHerd, 300_000);
  const [by, setBy] = useState<"group" | "site">("group");
  const [updated, setUpdated] = useState<Date | null>(null);
  useEffect(() => {
    if (herd) setUpdated(new Date());
  }, [herd]);

  const statusOf = useMemo(() => {
    const v = vulnerable ?? new Set<string>();
    return (d: HerdDevice): HerdStatus => (v.has(d.id) ? "vulnerable" : !d.online ? "offline" : d.update ? "update" : "healthy");
  }, [vulnerable]);
  const labels: Record<HerdStatus, string> = {
    healthy: t("dashboard.herd.healthy"),
    update: t("dashboard.herd.update"),
    vulnerable: t("dashboard.herd.vulnerable"),
    offline: t("dashboard.herd.offline"),
  };
  const hasSites = !!herd?.devices.some((d) => d.siteId !== null);
  const view = hasSites ? by : "group";

  const { flocks, totals } = useMemo(() => {
    const totals: Record<HerdStatus, number> = { healthy: 0, update: 0, vulnerable: 0, offline: 0 };
    const map = new Map<string, Flock>();
    for (const d of herd?.devices ?? []) {
      const key = view === "group" ? `g${d.groupId}` : `s${d.siteId ?? "none"}`;
      let f = map.get(key);
      if (!f) {
        f =
          view === "group"
            ? { key, name: d.groupName, to: `/devices?group=${d.groupId}`, devices: [], counts: { healthy: 0, update: 0, vulnerable: 0, offline: 0 } }
            : {
                key,
                name: d.siteId === null ? t("dashboard.herd.noSite") : d.siteName,
                to: `/devices?site=${d.siteId ?? "none"}`,
                devices: [],
                counts: { healthy: 0, update: 0, vulnerable: 0, offline: 0 },
              };
        map.set(key, f);
      }
      const s = statusOf(d);
      f.devices.push(d);
      f.counts[s]++;
      totals[s]++;
    }
    return { flocks: [...map.values()].sort((a, b) => b.devices.length - a.devices.length || a.name.localeCompare(b.name)), totals };
  }, [herd, view, statusOf, i18n.resolvedLanguage]);

  const firstName = (me?.displayName || me?.username || "").split(/[\s@.]+/)[0];
  const hour = new Date().getHours();
  const greeting = t(`dashboard.greeting.${hour < 6 ? "night" : hour < 12 ? "morning" : hour < 18 ? "afternoon" : "evening"}`, { name: firstName });
  const total = herd?.total ?? 0;

  return (
    <section aria-labelledby="herd-title" className="rounded-2xl border border-line bg-surface p-5 shadow-card sm:p-6">
      <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-4">
        <div className="min-w-0">
          <h1 id="herd-title" className="flex items-center gap-3 text-[26px] leading-tight font-semibold tracking-[-0.025em] sm:text-[28px]">
            <span className="relative flex size-2.5" aria-hidden>
              <span className="absolute inset-0 rounded-full bg-herd-healthy opacity-60 motion-safe:animate-ping" />
              <span className="relative size-2.5 rounded-full bg-herd-healthy" />
            </span>
            {t("dashboard.herd.title")}
          </h1>
          <p className="mt-1.5 text-sm text-muted">
            {greeting}
            {herd && total > 0 && (
              <>
                {" · "}
                {t("dashboard.herd.devices", { count: total, formatted: nf.format(total) })} {t(view === "group" ? "dashboard.herd.inGroups" : "dashboard.herd.inSites", { count: flocks.length })}
              </>
            )}
            {updated && (
              <>
                {" · "}
                <span className="font-mono text-xs">{updated.toLocaleTimeString(i18n.resolvedLanguage, { hour: "2-digit", minute: "2-digit" })}</span>
              </>
            )}
          </p>
        </div>
        {herd && total > 0 && (
          <div className="flex flex-wrap items-center gap-x-5 gap-y-3">
            {hasSites && (
              <div role="radiogroup" aria-label={t("dashboard.herd.viewBy")} className="flex rounded-full bg-surface-muted p-0.5 text-[12.5px] font-medium">
                {(["group", "site"] as const).map((v) => (
                  <button
                    key={v}
                    type="button"
                    role="radio"
                    aria-checked={view === v}
                    onClick={() => setBy(v)}
                    className={`h-7 rounded-full px-3 outline-none focus-visible:ring-2 focus-visible:ring-primary ${view === v ? "bg-surface text-fg shadow-card" : "text-muted hover:text-fg"}`}
                  >
                    {t(v === "group" ? "dashboard.herd.byGroup" : "dashboard.herd.bySite")}
                  </button>
                ))}
              </div>
            )}
            <ul aria-label={t("dashboard.herd.legend")} className="flex flex-wrap items-center gap-x-4 gap-y-2 text-[12.5px]">
              {statuses.map((s) => (
                <li key={s} className="flex items-center gap-1.5">
                  <Mark status={s} />
                  <span className="text-muted">{labels[s]}</span>
                  <span className="font-mono font-medium tabular-nums">{nf.format(totals[s])}</span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>

      {!herd ? (
        <div className="mt-5 grid gap-3 sm:grid-cols-2" aria-busy="true">
          <p className="sr-only">{t("dashboard.herd.loading")}</p>
          {[0, 1].map((i) => (
            <div key={i} className="h-40 rounded-xl border border-line bg-bg/70 motion-safe:animate-pulse" />
          ))}
        </div>
      ) : total === 0 ? (
        <EmptyHerd />
      ) : (
        <>
          <div className={`mt-5 grid gap-3 ${flocks.length <= 4 ? "md:grid-cols-2" : "grid-cols-[repeat(auto-fill,minmax(300px,1fr))]"}`}>
            {flocks.map((f) => (
              <FlockCard key={f.key} flock={f} statusOf={statusOf} labels={labels} />
            ))}
          </div>
          {herd.devices.length < total && <p className="mt-3 text-xs text-muted">{t("dashboard.herd.partial", { shown: nf.format(herd.devices.length), total: nf.format(total) })}</p>}
        </>
      )}
    </section>
  );
}

function EmptyHerd() {
  const { t } = useTranslation();
  const { can } = useAuth();
  return (
    <div className="mt-5 flex flex-col items-center rounded-xl border border-dashed border-line bg-bg/70 px-6 py-12 text-center">
      <div className="grid grid-cols-5 gap-[6px]" aria-hidden>
        {Array.from({ length: 15 }, (_, i) => (
          <Mark key={i} status={i === 7 ? "healthy" : "offline"} />
        ))}
      </div>
      <p className="mt-5 max-w-sm text-sm text-muted">{t("dashboard.herd.empty")}</p>
      {can("devices.manage") && (
        <Link
          to="/devices"
          className="mt-4 inline-flex h-9 items-center gap-2 rounded-full bg-primary px-4 text-sm font-medium text-primary-contrast outline-none hover:bg-primary-hover focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2"
        >
          <Plus className="size-4" /> {t("addClient.button")}
        </Link>
      )}
    </div>
  );
}

// ---- key figures ----

function Tile({ to, label, children, tone = "plain" }: { to: string; label: string; children: React.ReactNode; tone?: "plain" | "ink" | "soft" }) {
  const look = {
    plain: "border border-line bg-surface hover:border-primary-soft-border",
    ink: "bg-ink text-ink-fg ring-1 ring-ink hover:ring-primary/60 dark:ring-white/10",
    soft: "border border-primary-soft-border bg-primary-soft hover:border-primary/50",
  }[tone];
  return (
    <Link
      to={to}
      className={`group relative flex min-h-[132px] flex-col rounded-xl p-4 shadow-card outline-none transition-colors focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-bg ${look}`}
    >
      <span className={`label-mono ${tone === "ink" ? "text-ink-fg/65" : tone === "soft" ? "text-primary-text" : "text-muted"}`}>{label}</span>
      {children}
    </Link>
  );
}

const bigNumber = "mt-2.5 font-mono text-[30px] leading-none font-semibold tracking-[-0.03em] tabular-nums";

// ---- page ----

type Mark2 = HerdStatus | "alert";

export function Dashboard() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const { on } = useModules();
  const view = can("devices.view");
  const securityOn = on("security");
  const patchesOn = on(patchModules);
  const nf = new Intl.NumberFormat(i18n.resolvedLanguage);

  const stats = usePoll(view, (s) => get<DeviceStats>("/devices/stats", s), 30_000);
  const comp = usePoll(view, (s) => get<ComplianceReport>("/reports/compliance", s), 300_000);
  const alerts = usePoll(view, (s) => get<{ open: number }>("/alerts/count", s).then((r) => r.open), 60_000);
  const vulns = usePoll(
    view && securityOn,
    (s) => Promise.all([get<VulnSummary>("/vulnerabilities/summary", s), get<Vulnerability[]>("/vulnerabilities?limit=5", s)]).then(([sum, top]) => ({ sum, top })),
    300_000,
    [securityOn],
  );
  // Devices with an actively exploited or critical vulnerability: orange in the herd.
  const exposed = usePoll(view && securityOn, (s) => get<VulnDeviceSummary[]>("/vulnerabilities/devices", s), 300_000, [securityOn]);
  const vulnerable = useMemo(() => (exposed ? new Set(exposed.filter((d) => d.kev > 0 || (d.counts?.critical ?? 0) > 0).map((d) => d.deviceId)) : null), [exposed]);
  const kevDevices = useMemo(() => exposed?.filter((d) => d.kev > 0).length ?? 0, [exposed]);
  const policies = usePoll(view && patchesOn, (s) => get<PatchPolicies>("/patches/policies", s), 300_000, [patchesOn]);

  if (!view) return <Herdless />;

  const total = stats?.total ?? 0;
  const online = stats?.online ?? 0;
  const offline = Math.max(0, total - online);
  const score = comp && comp.devices ? comp.score : null;

  // The next patch round: an open window first, otherwise the earliest one ahead.
  const rounds = (policies?.policies ?? []).filter((p) => p.enabled && p.groups.length > 0 && (p.windowOpen || p.nextWindow));
  const next = rounds.find((p) => p.windowOpen) ?? [...rounds].sort((a, b) => Date.parse(a.nextWindow!) - Date.parse(b.nextWindow!))[0];
  const nextAt = next?.nextWindow ? new Date(next.nextWindow) : null;

  type Need = { mark: Mark2; text: string; action: string; to: string; primary?: boolean };
  const needs: Need[] = [];
  if (securityOn && vulns?.sum.kev) needs.push({ mark: "vulnerable", text: t("dashboard.needKev", { count: vulns.sum.kev }), action: t("dashboard.fix"), to: "/vulnerabilities", primary: true });
  if (patchesOn && comp?.patches) needs.push({ mark: "update", text: t("dashboard.needPatches", { count: comp.patches }), action: t("dashboard.review"), to: "/patches" });
  if (alerts) needs.push({ mark: "alert", text: t("dashboard.needAlerts", { count: alerts }), action: t("dashboard.review"), to: "/alerts" });
  if (offline) needs.push({ mark: "offline", text: t("dashboard.needOffline", { count: offline }), action: t("dashboard.review"), to: "/devices?status=offline" });

  type QuickAction = { icon: LucideIcon; title: string; desc: string; to: string; module?: ModuleKey | ModuleKey[]; perm?: Parameters<typeof can>[0] };
  const allActions: QuickAction[] = [
    { icon: RefreshCw, title: t("dashboard.actPatch"), desc: comp?.patches ? t("dashboard.actPatchDesc", { count: comp.patches }) : t("dashboard.actPatchOk"), to: "/patches", module: patchModules },
    { icon: Package, title: t("dashboard.actSoftware"), desc: t("dashboard.actSoftwareDesc"), to: "/software", module: "software" },
    { icon: MonitorPlay, title: t("dashboard.actRemote"), desc: t("dashboard.actRemoteDesc"), to: "/remote", module: "remote", perm: "remote.control" },
    {
      icon: ShieldAlert,
      title: t("dashboard.actVulns"),
      desc: vulns ? t("dashboard.actVulnsDesc", { count: vulns.sum.cves, kev: vulns.sum.kev }) : t("dashboard.actVulnsNone"),
      to: "/vulnerabilities",
      module: "security",
    },
    { icon: SlidersHorizontal, title: t("dashboard.actConfig"), desc: t("dashboard.actConfigDesc"), to: "/configurations", module: "configurations" },
    { icon: Boxes, title: t("dashboard.actAssets"), desc: t("dashboard.actAssetsDesc"), to: "/asset-management", module: "assets" },
  ];
  const actions = allActions.filter((a) => (!a.perm || can(a.perm)) && on(a.module));

  const day = (d: Date) => d.toLocaleDateString(i18n.resolvedLanguage, { weekday: "short", day: "numeric", month: "short" });
  const time = (d: Date) => d.toLocaleTimeString(i18n.resolvedLanguage, { hour: "2-digit", minute: "2-digit" });

  return (
    <div className="space-y-5">
      <Herd vulnerable={securityOn ? vulnerable : null} />

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <Tile to="/reports" label={t("dashboard.health")} tone="ink">
          <p className={`${bigNumber} text-ink-accent`}>{score === null ? "–" : `${score}%`}</p>
          <div className="mt-auto pt-4">
            {comp && comp.devices > 0 && (
              <>
                <div className="h-1 overflow-hidden rounded-full bg-ink-fg/12" aria-hidden>
                  <div className="h-full rounded-full bg-ink-accent" style={{ width: `${score ?? 0}%` }} />
                </div>
                <p className="mt-2 text-xs text-ink-fg/70">{t("dashboard.compliantOf", { count: comp.compliant, total: comp.devices })}</p>
              </>
            )}
          </div>
        </Tile>
        <Tile to="/devices?status=online" label={t("dashboard.online")}>
          <p className={bigNumber}>{stats ? nf.format(online) : "–"}</p>
          <p className="mt-auto flex items-center gap-1.5 pt-4 text-xs text-muted">
            <Mark status="healthy" />
            {total ? t("dashboard.ofFleet", { pct: Math.round((online / total) * 100) }) : t("dashboard.kpi.noDevices")}
          </p>
        </Tile>
        {securityOn ? (
          <Tile to="/vulnerabilities" label={t("dashboard.kpi.kev")}>
            <p className={`${bigNumber} ${vulns?.sum.kev ? "text-danger" : ""}`}>{vulns ? nf.format(vulns.sum.kev) : "–"}</p>
            <div className="mt-auto flex items-center justify-between gap-2 pt-4">
              <p className="min-w-0 truncate text-xs text-muted">{vulns?.sum.kev ? t("dashboard.kpi.kevDevices", { count: kevDevices }) : t("dashboard.kpi.kevNone")}</p>
              {!!vulns?.sum.kev && (
                <span className="inline-flex h-7 shrink-0 items-center rounded-full bg-primary px-3 text-xs font-medium text-primary-contrast group-hover:bg-primary-hover">
                  {t("dashboard.kpi.fixNow")}
                </span>
              )}
            </div>
          </Tile>
        ) : (
          <Tile to="/alerts" label={t("dashboard.openAlerts")}>
            <p className={`${bigNumber} ${alerts ? "text-danger" : ""}`}>{alerts ?? "–"}</p>
            <p className="mt-auto pt-4 text-xs text-muted">{alerts === 0 ? t("dashboard.noAlerts") : t("dashboard.kpi.alertsSub")}</p>
          </Tile>
        )}
        {patchesOn ? (
          <Tile to="/patches?tab=policies" label={t("dashboard.kpi.patch")} tone="soft">
            {next ? (
              <>
                <p className="mt-2.5 text-[22px] leading-tight font-semibold tracking-[-0.02em]">{next.windowOpen ? t("dashboard.kpi.patchOpen") : nextAt ? day(nextAt) : "–"}</p>
                {nextAt && !next.windowOpen && <p className="font-mono text-sm text-primary-text">{time(nextAt)}</p>}
                <p className="mt-auto truncate pt-3 text-xs text-muted">
                  {next.name} · {t("dashboard.kpi.patchGroups", { count: next.groups.length })}
                </p>
              </>
            ) : (
              <>
                <p className="mt-2.5 text-[22px] leading-tight font-semibold tracking-[-0.02em]">{t("dashboard.kpi.patchNone")}</p>
                <p className="mt-auto pt-3 text-xs font-medium text-primary-text">{t("dashboard.kpi.patchSet")}</p>
              </>
            )}
          </Tile>
        ) : (
          <Tile to="/alerts" label={t("dashboard.openAlerts")}>
            <p className={`${bigNumber} ${alerts ? "text-danger" : ""}`}>{alerts ?? "–"}</p>
            <p className="mt-auto pt-4 text-xs text-muted">{alerts === 0 ? t("dashboard.noAlerts") : t("dashboard.kpi.alertsSub")}</p>
          </Tile>
        )}
      </div>

      {total > 0 && (
        <div className="grid items-start gap-5 lg:grid-cols-[1.25fr_1fr]">
          <section aria-labelledby="attention" className="rounded-xl border border-line bg-surface shadow-card">
            <h2 id="attention" className="px-5 pt-4 pb-2 text-[15px] font-semibold">
              {t("dashboard.attention")}
            </h2>
            {needs.length === 0 ? (
              <p className="flex items-center gap-2.5 px-5 pb-5 text-sm text-muted">
                <Mark status="healthy" /> {t("dashboard.allGood")}
              </p>
            ) : (
              <ul className="divide-y divide-line px-5 pb-2">
                {needs.map((n) => (
                  <li key={n.to} className="flex items-center gap-3 py-3">
                    {n.mark === "alert" ? <span className="inline-block size-2 shrink-0 rotate-45 rounded-[1px] bg-warning" aria-hidden /> : <Mark status={n.mark} />}
                    <span className="min-w-0 flex-1 text-sm">{n.text}</span>
                    <Link
                      to={n.to}
                      className={`inline-flex h-8 shrink-0 items-center rounded-full px-3.5 text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-1 ${
                        n.primary ? "bg-primary text-primary-contrast hover:bg-primary-hover" : "border border-line text-fg hover:bg-surface-muted"
                      }`}
                    >
                      {n.action}
                    </Link>
                  </li>
                ))}
              </ul>
            )}
          </section>

          {actions.length > 0 && (
            <section aria-labelledby="actions" className="rounded-xl border border-line bg-surface shadow-card">
              <h2 id="actions" className="px-5 pt-4 pb-2 text-[15px] font-semibold">
                {t("dashboard.actions")}
              </h2>
              <ul className="px-2 pb-2">
                {actions.map((a) => (
                  <li key={a.to}>
                    <Link to={a.to} className="group flex items-center gap-3 rounded-lg px-3 py-2.5 outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary">
                      <a.icon className="size-[18px] shrink-0 text-muted group-hover:text-primary-text" strokeWidth={1.8} />
                      <span className="min-w-0 flex-1">
                        <span className="block text-sm font-medium">{a.title}</span>
                        <span className="block truncate text-xs text-muted">{a.desc}</span>
                      </span>
                      <ChevronRight className="size-4 shrink-0 text-muted transition-transform group-hover:translate-x-0.5" />
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          )}
        </div>
      )}

      {securityOn && vulns && vulns.top.length > 0 && (
        <section aria-labelledby="top-vulns" className="rounded-xl border border-line bg-surface shadow-card">
          <div className="flex flex-wrap items-baseline justify-between gap-2 px-5 pt-4 pb-3">
            <h2 id="top-vulns" className="text-[15px] font-semibold">
              {t("dashboard.vulnerabilities")}
            </h2>
            <p className="font-mono text-xs text-muted">
              {t("dashboard.vulnSummary", {
                cves: vulns.sum.cves,
                critical: vulns.sum.bySeverity.critical ?? 0,
                kev: vulns.sum.kev,
                devices: vulns.sum.devices,
              })}
            </p>
          </div>
          <ul className="divide-y divide-line border-t border-line">
            {vulns.top.map((v) => (
              <li key={v.cve} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-5 py-3 text-sm">
                <Link to={`/vulnerabilities/${v.cve}`} className="font-mono text-[13px] font-medium hover:text-primary-text">
                  {v.cve}
                </Link>
                <SeverityBadge severity={v.severity} score={v.score} />
                {v.kev && <KEVBadge ransomware={v.ransomware} />}
                <span className="min-w-0 flex-1 truncate text-muted">{v.title || v.products.join(", ")}</span>
                <span className="font-mono text-xs text-muted tabular-nums">{t("dashboard.vulnDevices", { count: v.devices })}</span>
              </li>
            ))}
          </ul>
          <div className="border-t border-line px-5 py-3 text-sm">
            <Link to="/vulnerabilities" className="inline-flex items-center gap-1 font-medium text-primary-text hover:underline">
              {t("dashboard.allVulnerabilities")} <ArrowRight className="size-3.5" />
            </Link>
          </div>
        </section>
      )}
    </div>
  );
}

/** Without devices.view there is no herd to show. */
function Herdless() {
  const { t } = useTranslation();
  return (
    <section className="rounded-2xl border border-line bg-surface p-6 shadow-card">
      <h1 className="text-[26px] font-semibold tracking-[-0.025em]">{t("dashboard.title")}</h1>
      <p className="mt-1.5 text-sm text-muted">{t("dashboard.herd.noAccess")}</p>
    </section>
  );
}
