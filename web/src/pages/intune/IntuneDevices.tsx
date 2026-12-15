// Intune devices: Windows devices and Autopilot records from Microsoft Intune,
// matched to FleetWarden devices by serial number (contract: docs/intune-contract.md).
import { useCallback, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowUpRight, Cloud, Link2Off, RefreshCw, Search, Settings2 } from "lucide-react";
import { ApiError, intuneApi, type IntuneDevice, type IntuneFilter, type IntuneSettings } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Input, PageHeader, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { ComplianceBadge, intuneConfigured, intuneState } from "./util";

const filters: IntuneFilter[] = ["all", "matched", "intune-only", "autopilot-only"];
const pageSize = 100;

export function IntuneDevices() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const manage = can("intune.manage");
  const [params, setParams] = useSearchParams();
  const filter = (filters as string[]).includes(params.get("filter") ?? "") ? (params.get("filter") as IntuneFilter) : "all";
  const q = params.get("q") ?? "";
  const page = Math.max(0, Number(params.get("page")) || 0);
  const [total, setTotal] = useState(0);
  const [search, setSearch] = useState(q);
  const [settings, setSettings] = useState<IntuneSettings | null>(null);
  const [devices, setDevices] = useState<IntuneDevice[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [syncing, setSyncing] = useState(false);

  const setParam = (k: string, v: string) => {
    const next = new URLSearchParams(params);
    if (v && !(k === "filter" && v === "all")) next.set(k, v);
    else next.delete(k);
    if (k !== "page") next.delete("page");
    setParams(next, { replace: true });
  };

  useEffect(() => {
    const id = setTimeout(() => search.trim() !== q && setParam("q", search.trim()), 300);
    return () => clearTimeout(id);
  }, [search]);

  const loadSettings = useCallback(() => {
    intuneApi
      .settings()
      .then(setSettings)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(loadSettings, [loadSettings]);

  useEffect(() => {
    if (!settings || !intuneConfigured(settings)) return;
    const ctl = new AbortController();
    intuneApi
      .devices(filter, q, { limit: pageSize, offset: page * pageSize }, ctl.signal)
      .then((r) => {
        setDevices(r.devices ?? []);
        setTotal(r.total ?? r.devices?.length ?? 0);
        setError(null);
      })
      .catch((e) => {
        if (!ctl.signal.aborted) setError(errorText(e));
      });
    return () => ctl.abort();
  }, [settings, filter, q, page]);

  const syncNow = () => {
    setSyncing(true);
    setNotice(null);
    setError(null);
    intuneApi
      .sync()
      .then(() => {
        setNotice(t("intune.syncStarted"));
        setTimeout(loadSettings, 5000);
      })
      .catch((e) => {
        if (e instanceof ApiError && e.code === "sync_running") setNotice(t("intune.syncRunning"));
        else setError(errorText(e));
      })
      .finally(() => setSyncing(false));
  };

  if (!settings) return error ? <Alert tone="danger">{error}</Alert> : <Spinner />;
  const configured = intuneConfigured(settings);

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("intune.devices.title")}
        description={t("intune.devices.subtitle")}
        actions={
          <>
            <Link
              to="/admin/integrations/intune"
              className="inline-flex h-9 items-center gap-2 rounded-md border border-line bg-surface px-4 text-sm font-medium outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
            >
              <Settings2 className="size-4" aria-hidden /> {t("intune.devices.settings")}
            </Link>
            {manage && configured && (
              <Button icon={<RefreshCw className="size-4" />} loading={syncing} onClick={syncNow}>
                {t("intune.syncNow")}
              </Button>
            )}
          </>
        }
      />

      {!configured ? (
        <NotConfigured />
      ) : (
        <>
          <SyncLine s={settings} lang={i18n.language} />
          {error && <Alert tone="danger">{error}</Alert>}
          {notice && <Alert tone="success">{notice}</Alert>}

          <div className="flex flex-wrap items-center gap-3">
            <div role="group" aria-label={t("intune.devices.filter")} className="inline-flex max-w-full overflow-x-auto rounded-md border border-line bg-surface p-0.5">
              {filters.map((f) => {
                const count = { all: settings.deviceCount, matched: settings.matchedCount, "intune-only": settings.intuneOnlyCount, "autopilot-only": settings.autopilotOnlyCount }[f] ?? null;
                const active = filter === f;
                return (
                  <button
                    key={f}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setParam("filter", f)}
                    className={`inline-flex h-8 items-center gap-2 rounded-[calc(var(--radius-md)-2px)] px-3 text-sm font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${active ? "bg-primary/10 text-primary" : "text-muted hover:bg-surface-muted hover:text-fg"}`}
                  >
                    {t(`intune.filters.${f}`)}
                    {count !== null && <span className={`text-xs tabular-nums ${active ? "text-primary" : "text-muted"}`}>{count}</span>}
                  </button>
                );
              })}
            </div>
            <div className="relative min-w-[220px] flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
              <Input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t("intune.devices.searchPlaceholder")}
                className="pl-9"
                aria-label={t("intune.devices.search")}
                type="search"
              />
            </div>
          </div>

          <Card>
            {!devices ? (
              <Spinner />
            ) : devices.length === 0 ? (
              <div className="grid place-items-center py-12 text-center">
                <Cloud className="size-10 text-muted" strokeWidth={1.5} aria-hidden />
                <p className="mt-3 font-medium">{filter !== "all" || q ? t("intune.devices.noMatch") : settings.lastSync ? t("intune.devices.empty") : t("intune.devices.notSyncedYet")}</p>
                {!settings.lastSync && manage && (
                  <Button className="mt-4" icon={<RefreshCw className="size-4" />} loading={syncing} onClick={syncNow}>
                    {t("intune.syncNow")}
                  </Button>
                )}
              </div>
            ) : (
              <DeviceTable devices={devices} lang={i18n.language} />
            )}
          </Card>
          {devices && devices.length > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-muted">
              <span className="tabular-nums">
                {total > pageSize ? t("intune.devices.pageInfo", { from: page * pageSize + 1, to: page * pageSize + devices.length, total }) : t("intune.devices.shown", { count: devices.length })}
              </span>
              {total > pageSize && (
                <nav className="flex gap-2" aria-label={t("intune.devices.paging")}>
                  <Button variant="secondary" size="sm" disabled={page === 0} onClick={() => setParam("page", String(page - 1))}>
                    {t("devices.previous")}
                  </Button>
                  <Button variant="secondary" size="sm" disabled={(page + 1) * pageSize >= total} onClick={() => setParam("page", String(page + 1))}>
                    {t("devices.next")}
                  </Button>
                </nav>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}

function SyncLine({ s, lang }: { s: IntuneSettings; lang: string }) {
  const { t } = useTranslation();
  const state = intuneState(s);
  return (
    <div className="space-y-3">
      <p className="flex items-start gap-2 text-sm text-muted">
        <span className={`mt-1.5 size-2 shrink-0 rounded-full ${state === "error" ? "bg-danger" : state === "warning" ? "bg-warning" : s.lastSync ? "bg-success" : "bg-info"}`} aria-hidden />
        <span className="flex flex-col sm:flex-row sm:gap-2">
          <span>{s.lastSync ? t("intune.lastSyncAt", { when: timeAgo(s.lastSync, lang), date: formatDate(s.lastSync, lang) }) : t("intune.neverSynced")}</span>
          <span aria-hidden className="hidden sm:inline">
            ·
          </span>
          <span>
            <span className="font-medium text-fg tabular-nums">{s.matchedCount}</span> {t("intune.linkedOf", { count: s.deviceCount })}
          </span>
        </span>
      </p>
      {s.lastSyncError && (
        <Alert tone={state === "warning" ? "warning" : "danger"} title={state === "warning" ? t("intune.lastSyncWarning") : t("intune.lastSyncFailed")}>
          <span className="font-mono text-xs break-all">{s.lastSyncError}</span>
        </Alert>
      )}
    </div>
  );
}

function DeviceTable({ devices, lang }: { devices: IntuneDevice[]; lang: string }) {
  const { t } = useTranslation();
  const th = "px-2.5 py-3 font-medium whitespace-nowrap";
  return (
    <div className="-mx-5 -my-5 overflow-x-auto">
      <table className="w-full min-w-[1000px] text-sm">
        <caption className="sr-only">{t("intune.devices.title")}</caption>
        <thead className="border-b border-line text-left text-xs text-muted">
          <tr>
            <th scope="col" className={`${th} pl-5`}>
              {t("intune.cols.name")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.serial")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.model")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.os")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.compliance")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.user")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.lastSync")}
            </th>
            <th scope="col" className={th}>
              {t("intune.cols.groupTag")}
            </th>
            <th scope="col" className={`${th} pr-5`}>
              {t("intune.cols.fleet")}
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line">
          {devices.map((d) => (
            <tr key={d.id} className="hover:bg-surface-muted/50">
              <td className="py-3 pr-2.5 pl-5">
                <div className="flex items-center gap-2.5">
                  <span className="min-w-0">
                    <span className="block max-w-[200px] truncate font-medium">{d.deviceName || <span className="text-muted">{t("intune.devices.noName")}</span>}</span>
                    <span className="mt-0.5 flex gap-1">
                      {d.intuneId && <SourceChip label={t("intune.sources.intune")} />}
                      {d.autopilotId && <SourceChip label={t("intune.sources.autopilot")} />}
                    </span>
                  </span>
                </div>
              </td>
              <td className="px-2.5 py-3 font-mono text-xs whitespace-nowrap">{d.serial || "–"}</td>
              <td className="max-w-[160px] px-2.5 py-3 text-xs">
                <div className="truncate">{d.model || "–"}</div>
                {d.manufacturer && <div className="truncate text-muted">{d.manufacturer}</div>}
              </td>
              <td className="px-2.5 py-3 text-xs whitespace-nowrap text-muted tabular-nums">{d.osVersion || "–"}</td>
              <td className="px-2.5 py-3 whitespace-nowrap">{d.intuneId ? <ComplianceBadge state={d.complianceState} /> : <span className="text-xs text-muted">{t("intune.notEnrolled")}</span>}</td>
              <td className="max-w-[170px] truncate px-2.5 py-3 text-xs text-muted" title={d.userPrincipalName}>
                {d.userPrincipalName || "–"}
              </td>
              <td className="px-2.5 py-3 text-xs whitespace-nowrap text-muted" title={formatDate(d.lastSyncDateTime, lang)}>
                {d.lastSyncDateTime ? timeAgo(d.lastSyncDateTime, lang) : "–"}
              </td>
              <td className="px-2.5 py-3 whitespace-nowrap">{d.groupTag ? <Badge>{d.groupTag}</Badge> : <span className="text-muted">–</span>}</td>
              <td className="py-3 pr-5 pl-2.5 whitespace-nowrap">
                {d.fleetDeviceId ? (
                  <Link
                    to={`/devices/${d.fleetDeviceId}?tab=intune`}
                    className="inline-flex items-center gap-1 rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                    aria-label={t("intune.devices.openDeviceFor", { name: d.deviceName || d.serial })}
                  >
                    {t("intune.devices.open")}
                    <ArrowUpRight className="size-3.5" aria-hidden />
                  </Link>
                ) : (
                  <span className="inline-flex items-center gap-1.5 text-xs text-muted" title={t("intune.devices.noAgentHint")}>
                    <Link2Off className="size-3.5" aria-hidden />
                    {t("intune.devices.noAgent")}
                  </span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function SourceChip({ label }: { label: string }) {
  return <span className="rounded-sm border border-line px-1 text-[11px] leading-4 text-muted">{label}</span>;
}

function NotConfigured() {
  const { t } = useTranslation();
  return (
    <Card>
      <div className="mx-auto grid max-w-md place-items-center py-10 text-center">
        <span className="grid size-14 place-items-center rounded-xl bg-gradient-brand text-white shadow-card">
          <Cloud className="size-7" strokeWidth={1.8} aria-hidden />
        </span>
        <h2 className="mt-5 text-lg font-semibold">{t("intune.devices.notConfigured")}</h2>
        <p className="mt-2 text-sm text-muted">{t("intune.devices.notConfiguredText")}</p>
        <Link
          to="/admin/integrations/intune"
          className="mt-6 inline-flex h-9 items-center gap-2 rounded-md bg-primary px-4 text-sm font-medium text-primary-contrast outline-none hover:bg-primary-hover focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
        >
          <Settings2 className="size-4" aria-hidden /> {t("intune.devices.openSettings")}
        </Link>
      </div>
    </Card>
  );
}
