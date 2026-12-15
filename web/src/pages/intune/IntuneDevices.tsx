// Intune devices: Windows devices and Autopilot records from Microsoft Intune,
// matched to FleetWarden devices by serial number (contract: docs/intune-contract.md).
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowUpRight, Cloud, CloudUpload, Link2Off, Pencil, Plane, RefreshCw, Scale, Search, Settings2, Trash2 } from "lucide-react";
import { ApiError, intuneApi, type AutopilotImport, type IntuneDevice, type IntuneFilter, type IntuneSettings } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Input, PageHeader, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { ComplianceBadge, intuneConfigured, intuneState } from "./util";
import { GroupTagDialog, ImportStatusBadge, RemoveAutopilotDialog, useImportErrorText, useSentBy } from "./autopilot";
import { EnrollJobsView } from "./EnrollJobs";
import { ConflictsView } from "./ownership";

const filters: IntuneFilter[] = ["all", "matched", "intune-only", "autopilot-only"];
const importStatuses = ["", "pending", "complete", "error"] as const;
const pageSize = 100;
const views = ["devices", "registrations", "enrollments", "conflicts"] as const;
type View = (typeof views)[number];
/** Part 3 servers send ownership; conflicts are shown from then on, enrollments while enrollment is on. */
const availableTabs = (s: IntuneSettings) =>
  views.filter((v) => v === "devices" || (v === "registrations" && s.autopilotRegistration) || (v === "enrollments" && !!s.enrollment) || (v === "conflicts" && !!s.ownership));
const currentView = (s: IntuneSettings, wanted: View): View => (availableTabs(s).includes(wanted) ? wanted : "devices");

export function IntuneDevices() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const manage = can("intune.manage");
  const [params, setParams] = useSearchParams();
  const filter = (filters as string[]).includes(params.get("filter") ?? "") ? (params.get("filter") as IntuneFilter) : "all";
  const q = params.get("q") ?? "";
  const page = Math.max(0, Number(params.get("page")) || 0);
  const wanted = (views as readonly string[]).includes(params.get("view") ?? "") ? (params.get("view") as View) : "devices";
  const [reload, setReload] = useState(0);
  const [tagTarget, setTagTarget] = useState<IntuneDevice | null>(null);
  const [removeTarget, setRemoveTarget] = useState<IntuneDevice | null>(null);
  const [total, setTotal] = useState(0);
  const [search, setSearch] = useState(q);
  const [settings, setSettings] = useState<IntuneSettings | null>(null);
  const [devices, setDevices] = useState<IntuneDevice[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [syncing, setSyncing] = useState(false);

  const setParam = (k: string, v: string) => {
    const next = new URLSearchParams(params);
    if (v && !(k === "filter" && v === "all") && !(k === "view" && v === "devices")) next.set(k, v);
    else next.delete(k);
    if (k !== "page") next.delete("page");
    if (k === "view") ["filter", "q", "status"].forEach((x) => next.delete(x));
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
    if (!settings || !intuneConfigured(settings) || currentView(settings, wanted) !== "devices") return;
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
  }, [settings, filter, q, page, wanted, reload]);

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
  const autopilotOn = settings.autopilotRegistration;
  const canAct = autopilotOn && can("intune.register");
  const tabs = availableTabs(settings);
  const view = currentView(settings, wanted);
  const tabIcon = { devices: null, registrations: <Plane className="size-4" aria-hidden />, enrollments: <CloudUpload className="size-4" aria-hidden />, conflicts: <Scale className="size-4" aria-hidden /> };
  const actionDone = (msg: string) => {
    setTagTarget(null);
    setRemoveTarget(null);
    setNotice(msg);
    setReload((r) => r + 1);
  };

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

          {tabs.length > 1 && (
            <div className="flex gap-1 overflow-x-auto border-b border-line" role="tablist" aria-label={t("intune.devices.title")}>
              {tabs.map((k) => (
                <button
                  key={k}
                  type="button"
                  role="tab"
                  aria-selected={view === k}
                  onClick={() => setParam("view", k)}
                  className={`-mb-px inline-flex items-center gap-2 border-b-2 px-4 py-2 text-sm font-medium whitespace-nowrap outline-none focus-visible:ring-2 focus-visible:ring-primary ${view === k ? "border-primary text-fg" : "border-transparent text-muted hover:text-fg"}`}
                >
                  {tabIcon[k]}
                  {t(`intune.registration.tabs.${k}`)}
                </button>
              ))}
            </div>
          )}

          {view === "registrations" ? (
            <Registrations />
          ) : view === "enrollments" ? (
            <EnrollJobsView />
          ) : view === "conflicts" ? (
            <ConflictsView />
          ) : (
            <>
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
                  <DeviceTable devices={devices} lang={i18n.language} onTag={canAct ? setTagTarget : undefined} onRemove={canAct ? setRemoveTarget : undefined} />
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
        </>
      )}
      <GroupTagDialog
        target={tagTarget ? { autopilotId: tagTarget.autopilotId, name: tagTarget.deviceName || tagTarget.serial, groupTag: tagTarget.groupTag, assignedUser: tagTarget.assignedUser ?? "" } : null}
        onClose={() => setTagTarget(null)}
        onDone={actionDone}
      />
      <RemoveAutopilotDialog
        target={removeTarget ? { autopilotId: removeTarget.autopilotId, name: removeTarget.deviceName || removeTarget.serial, serial: removeTarget.serial } : null}
        onClose={() => setRemoveTarget(null)}
        onDone={actionDone}
      />
    </div>
  );
}

/** The Autopilot imports FleetWarden sent, newest first, with their status. */
function Registrations() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const explain = useImportErrorText();
  const sentBy = useSentBy();
  const lang = i18n.language;
  const [params, setParams] = useSearchParams();
  const status = (importStatuses as readonly string[]).includes(params.get("status") ?? "") ? (params.get("status") ?? "") : "";
  const page = Math.max(0, Number(params.get("page")) || 0);
  const [rows, setRows] = useState<AutopilotImport[] | null>(null);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const [tick, setTick] = useState(0);

  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params);
    if (v) next.set(k, v);
    else next.delete(k);
    if (k !== "page") next.delete("page");
    setParams(next, { replace: true });
  };

  useEffect(() => {
    const ctl = new AbortController();
    intuneApi
      .imports({ status, limit: pageSize, offset: page * pageSize }, ctl.signal)
      .then((r) => {
        setRows(r.imports ?? []);
        setTotal(r.total ?? r.imports?.length ?? 0);
        setError(null);
      })
      .catch((e) => !ctl.signal.aborted && setError(errorText(e)));
    return () => ctl.abort();
  }, [status, page, tick]);
  // Follow pending imports.
  const pending = rows?.some((r) => r.status === "pending");
  useEffect(() => {
    if (!pending) return;
    const id = setInterval(() => setTick((x) => x + 1), 20000);
    return () => clearInterval(id);
  }, [pending]);

  const th = "px-2.5 py-3 font-medium whitespace-nowrap";
  return (
    <div className="space-y-4" role="tabpanel">
      <div role="group" aria-label={t("intune.registration.statusFilter")} className="inline-flex max-w-full overflow-x-auto rounded-md border border-line bg-surface p-0.5">
        {importStatuses.map((f) => {
          const active = status === f;
          return (
            <button
              key={f || "all"}
              type="button"
              aria-pressed={active}
              onClick={() => set("status", f)}
              className={`inline-flex h-8 items-center rounded-[calc(var(--radius-md)-2px)] px-3 text-sm font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${active ? "bg-primary/10 text-primary" : "text-muted hover:bg-surface-muted hover:text-fg"}`}
            >
              {f ? t(`intune.registration.status.${f}`) : t("intune.filters.all")}
            </button>
          );
        })}
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
      <Card>
        {!rows ? (
          <Spinner />
        ) : rows.length === 0 ? (
          <div className="grid place-items-center py-12 text-center">
            <Plane className="size-10 text-muted" strokeWidth={1.5} aria-hidden />
            <p className="mt-3 font-medium">{status ? t("intune.registration.importsNoMatch") : t("intune.registration.importsEmpty")}</p>
            {!status && (
              <p className="mt-1 max-w-sm text-sm text-muted">
                {t("intune.registration.importsEmptyText")}{" "}
                <Link to="/devices" className="rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary">
                  {t("intune.registration.toDevices")}
                </Link>
              </p>
            )}
          </div>
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[960px] text-sm">
              <caption className="sr-only">{t("intune.registration.tabs.registrations")}</caption>
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th scope="col" className={`${th} pl-5`}>
                    {t("intune.cols.serial")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.cols.groupTag")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.registration.assignedUser")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.registration.cols.status")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.registration.cols.sent")}
                  </th>
                  <th scope="col" className={`${th} pr-5`}>
                    {t("intune.cols.fleet")}
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {rows.map((r) => (
                  <tr key={r.id} className="align-top hover:bg-surface-muted/50">
                    <td className="py-3 pr-2.5 pl-5 font-mono text-xs whitespace-nowrap">{r.serial || "–"}</td>
                    <td className="px-2.5 py-3 whitespace-nowrap">{r.groupTag ? <Badge>{r.groupTag}</Badge> : <span className="text-muted">–</span>}</td>
                    <td className="max-w-[180px] truncate px-2.5 py-3 text-xs text-muted" title={r.assignedUser}>
                      {r.assignedUser || "–"}
                    </td>
                    <td className="max-w-[360px] px-2.5 py-3">
                      <ImportStatusBadge status={r.status} />
                      {r.status === "error" && (
                        <p className="mt-1 text-xs text-muted">
                          {explain(r)}
                          {r.errorCode && <span className="ml-1 font-mono text-[11px]">({r.errorCode})</span>}
                        </p>
                      )}
                    </td>
                    <td className="px-2.5 py-3 text-xs whitespace-nowrap text-muted">
                      <time dateTime={r.createdAt} title={formatDate(r.createdAt, lang)} className="block text-fg">
                        {timeAgo(r.createdAt, lang)}
                      </time>
                      {sentBy(r.createdBy)}
                    </td>
                    <td className="py-3 pr-5 pl-2.5 whitespace-nowrap">
                      {r.deviceId ? (
                        <Link
                          to={`/devices/${r.deviceId}?tab=intune`}
                          className="inline-flex items-center gap-1 rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                          aria-label={t("intune.devices.openDeviceFor", { name: r.serial })}
                        >
                          {t("intune.devices.open")}
                          <ArrowUpRight className="size-3.5" aria-hidden />
                        </Link>
                      ) : (
                        <span className="text-muted">–</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {rows && total > pageSize && (
        <div className="flex flex-wrap items-center justify-between gap-3 text-sm text-muted">
          <span className="tabular-nums">{t("intune.devices.pageInfo", { from: page * pageSize + 1, to: page * pageSize + rows.length, total })}</span>
          <nav className="flex gap-2" aria-label={t("intune.devices.paging")}>
            <Button variant="secondary" size="sm" disabled={page === 0} onClick={() => set("page", String(page - 1))}>
              {t("devices.previous")}
            </Button>
            <Button variant="secondary" size="sm" disabled={(page + 1) * pageSize >= total} onClick={() => set("page", String(page + 1))}>
              {t("devices.next")}
            </Button>
          </nav>
        </div>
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

function DeviceTable({ devices, lang, onTag, onRemove }: { devices: IntuneDevice[]; lang: string; onTag?: (d: IntuneDevice) => void; onRemove?: (d: IntuneDevice) => void }) {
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
            <th scope="col" className={`${th} ${onTag ? "" : "pr-5"}`}>
              {t("intune.cols.fleet")}
            </th>
            {onTag && (
              <th scope="col" className={`${th} pr-5`}>
                <span className="sr-only">{t("intune.registration.cols.actions")}</span>
              </th>
            )}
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
              <td className={`py-3 pl-2.5 whitespace-nowrap ${onTag ? "pr-2.5" : "pr-5"}`}>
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
              {onTag && (
                <td className="py-2 pr-5 pl-2.5 text-right whitespace-nowrap">
                  {d.autopilotId && (
                    <span className="inline-flex gap-0.5">
                      <RowAction label={t("intune.registration.changeTagFor", { name: d.deviceName || d.serial })} onClick={() => onTag(d)}>
                        <Pencil className="size-4" aria-hidden />
                      </RowAction>
                      <RowAction label={t("intune.registration.remove.buttonFor", { name: d.deviceName || d.serial })} danger onClick={() => onRemove?.(d)}>
                        <Trash2 className="size-4" aria-hidden />
                      </RowAction>
                    </span>
                  )}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function RowAction({ label, onClick, danger, children }: { label: string; onClick: () => void; danger?: boolean; children: ReactNode }) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      onClick={onClick}
      className={`grid size-8 place-items-center rounded-md text-muted outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary ${danger ? "hover:text-danger" : "hover:text-fg"}`}
    >
      {children}
    </button>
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
