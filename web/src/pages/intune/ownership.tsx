// Intune part 3: who enforces each policy area (FleetWarden or Intune), and the conflicts
// where FleetWarden enforces an area for which the device also has MDM policies.
import { useEffect, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowUpRight, CheckCircle2, Flame, Globe, Lock, RefreshCcw, Scale, Settings2, Shield } from "lucide-react";
import { intuneApi, intuneAreas, type IntuneArea, type IntuneConflict, type IntuneOwner, type IntuneOwnership, type IntuneSettings } from "../../api";
import { Alert, Badge, Button, Card, Spinner, useErrorText } from "../../components/ui";

export const areaIcons: Record<IntuneArea, ReactNode> = {
  windowsUpdate: <RefreshCcw className="size-4" aria-hidden />,
  bitlocker: <Lock className="size-4" aria-hidden />,
  defender: <Shield className="size-4" aria-hidden />,
  firewall: <Flame className="size-4" aria-hidden />,
  configurations: <Settings2 className="size-4" aria-hidden />,
  browsers: <Globe className="size-4" aria-hidden />,
};

const owners: IntuneOwner[] = ["report", "fleetwarden", "intune"];
const defaultOwnership = Object.fromEntries(intuneAreas.map((a) => [a, "report"])) as IntuneOwnership;
export const ownershipOf = (s: IntuneSettings): IntuneOwnership => ({ ...defaultOwnership, ...(s.ownership ?? {}) });

/** The area name; unknown areas from a newer agent show as sent. */
export function useAreaName() {
  const { t } = useTranslation();
  return (area: string) => t(`intune.areas.${area}.name`, { defaultValue: area });
}

export const ownershipLink = "/admin/integrations/intune#ownership";

const ownerTone = { report: "neutral", fleetwarden: "primary", intune: "warning" } as const;
export function OwnerBadge({ owner }: { owner: string }) {
  const { t } = useTranslation();
  return <Badge tone={ownerTone[owner as IntuneOwner] ?? "neutral"}>{t(`intune.ownership.owner.${owner}`, { defaultValue: owner })}</Badge>;
}

// ---- settings card ----

/** Settings > "Who manages what": a segmented choice per area with what it does on the PC. */
export function OwnershipCard({ s, manage, onSave }: { s: IntuneSettings; manage: boolean; onSave: (o: IntuneOwnership) => Promise<void> }) {
  const { t } = useTranslation();
  const areaName = useAreaName();
  const stored = ownershipOf(s);
  const [draft, setDraft] = useState<IntuneOwnership>(stored);
  const errorText = useErrorText();
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ ok: boolean; text: string } | null>(null);
  const [counts, setCounts] = useState<Record<string, number>>({});
  useEffect(() => setDraft(ownershipOf(s)), [s.ownership]);
  useEffect(() => {
    intuneApi
      .conflicts({ limit: 500 })
      .then((r) => setCounts((r.conflicts ?? []).reduce<Record<string, number>>((acc, c) => ((acc[c.area] = (acc[c.area] ?? 0) + 1), acc), {})))
      .catch(() => setCounts({}));
  }, [s.ownership]);
  const dirty = intuneAreas.some((a) => draft[a] !== stored[a]);
  const save = () => {
    setBusy(true);
    setResult(null);
    onSave(draft)
      .then(() => setResult({ ok: true, text: t("intune.ownership.saved") }))
      .catch((e) => setResult({ ok: false, text: errorText(e) }))
      .finally(() => setBusy(false));
  };

  return (
    <section id="ownership" aria-labelledby="ownership-title" className="scroll-mt-6 rounded-lg border border-line bg-surface shadow-card">
      <header className="flex flex-wrap items-start gap-3 border-b border-line px-5 py-4">
        <span className="grid size-8 shrink-0 place-items-center rounded-md bg-primary/10 text-primary" aria-hidden>
          <Scale className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <h2 id="ownership-title" className="text-base font-semibold">
            {t("intune.ownership.title")}
          </h2>
          <p className="mt-0.5 max-w-prose text-sm text-muted">{t("intune.ownership.subtitle")}</p>
        </div>
      </header>

      <ul className="divide-y divide-line">
        {intuneAreas.map((a) => {
          const value = draft[a];
          const n = counts[a] ?? 0;
          return (
            <li key={a} className="grid gap-x-6 gap-y-2.5 px-5 py-4 lg:grid-cols-[minmax(0,1fr)_auto]">
              <div className="flex min-w-0 gap-3">
                <span className="mt-0.5 grid size-7 shrink-0 place-items-center rounded-md bg-surface-muted text-muted">{areaIcons[a]}</span>
                <div className="min-w-0">
                  <p className="flex flex-wrap items-center gap-2 text-sm font-medium" id={`area-${a}`}>
                    {areaName(a)}
                    {n > 0 && (
                      <Link to={`/intune?view=conflicts`} className="rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-primary" title={t("intune.ownership.conflictsLink")}>
                        <Badge tone="danger">{t("intune.ownership.conflicts", { count: n })}</Badge>
                      </Link>
                    )}
                  </p>
                  <p className="text-xs text-muted">{t(`intune.areas.${a}.what`)}</p>
                </div>
              </div>
              <fieldset disabled={!manage || busy} className="min-w-0 lg:self-center" onChange={() => setResult(null)}>
                <legend className="sr-only">{t("intune.ownership.legend", { area: areaName(a) })}</legend>
                <div className="grid w-full grid-cols-3 rounded-md border border-line bg-surface-muted/60 p-0.5 sm:w-[372px]">
                  {owners.map((o) => (
                    <label
                      key={o}
                      className={`relative flex h-8 cursor-pointer items-center justify-center gap-1.5 rounded-[calc(var(--radius-md)-2px)] px-2 text-sm font-medium whitespace-nowrap transition-colors has-[:disabled]:cursor-default has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary ${
                        value === o ? "bg-surface text-fg shadow-sm ring-1 ring-line" : "text-muted hover:text-fg"
                      }`}
                    >
                      <input type="radio" name={`owner-${a}`} value={o} checked={value === o} onChange={() => setDraft({ ...draft, [a]: o })} className="sr-only" />
                      {o !== "report" && <span className={`size-1.5 rounded-full ${value === o ? (o === "intune" ? "bg-warning" : "bg-primary") : "bg-transparent"}`} aria-hidden />}
                      {t(`intune.ownership.owner.${o}`)}
                    </label>
                  ))}
                </div>
              </fieldset>
              <p className="pl-10 text-xs leading-relaxed text-fg/80 lg:col-span-2 lg:max-w-[86ch]" aria-live="polite">
                {t(`intune.ownership.effect.${value}`, { area: areaName(a) })}
              </p>
            </li>
          );
        })}
      </ul>

      <footer className="flex flex-wrap items-center gap-3 border-t border-line px-5 py-3.5">
        <p className="min-w-0 flex-1 basis-72 text-xs text-muted">{t("intune.ownership.footnote")}</p>
        {manage && (
          <>
            <span aria-live="polite" className={`text-xs ${result ? (result.ok ? "text-success" : "text-danger") : "text-muted"}`}>
              {result ? result.text : dirty ? t("intune.settings.unsaved") : ""}
            </span>
            {dirty && (
              <Button variant="secondary" size="sm" onClick={() => setDraft(stored)}>
                {t("common.cancel")}
              </Button>
            )}
            <Button size="sm" loading={busy} disabled={!dirty} onClick={save}>
              {t("common.save")}
            </Button>
          </>
        )}
      </footer>
    </section>
  );
}

// ---- conflicts tab ----

const pageSize = 100;

/** Intune page > Conflicts: devices where FleetWarden and Intune both manage an area. */
export function ConflictsView() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const areaName = useAreaName();
  const [params, setParams] = useSearchParams();
  const page = Math.max(0, Number(params.get("page")) || 0);
  const [rows, setRows] = useState<IntuneConflict[] | null>(null);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const ctl = new AbortController();
    intuneApi
      .conflicts({ limit: pageSize, offset: page * pageSize }, ctl.signal)
      .then((r) => {
        setRows(r.conflicts ?? []);
        setTotal(r.total ?? r.conflicts?.length ?? 0);
        setError(null);
      })
      .catch((e) => !ctl.signal.aborted && setError(errorText(e)));
    return () => ctl.abort();
  }, [page]);

  const setPage = (p: number) => {
    const next = new URLSearchParams(params);
    if (p) next.set("page", String(p));
    else next.delete("page");
    setParams(next, { replace: true });
  };
  const th = "px-2.5 py-3 font-medium whitespace-nowrap";

  return (
    <div className="space-y-4" role="tabpanel">
      <div className="flex flex-wrap items-start gap-x-6 gap-y-3 rounded-lg border border-line bg-surface px-5 py-4">
        <Scale className="mt-0.5 size-5 shrink-0 text-primary" aria-hidden />
        <div className="min-w-0 flex-1">
          <p className="text-sm font-medium">{t("intune.conflicts.introTitle")}</p>
          <p className="mt-0.5 max-w-prose text-sm text-muted">{t("intune.conflicts.intro")}</p>
        </div>
        <Link
          to={ownershipLink}
          className="inline-flex h-9 items-center gap-1.5 rounded-md border border-line bg-surface px-4 text-sm font-medium outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
        >
          <Scale className="size-4" aria-hidden />
          {t("intune.conflicts.toSettings")}
        </Link>
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
      <Card>
        {!rows ? (
          <Spinner />
        ) : rows.length === 0 ? (
          <div className="grid place-items-center py-12 text-center">
            <CheckCircle2 className="size-10 text-success" strokeWidth={1.5} aria-hidden />
            <p className="mt-3 font-medium">{t("intune.conflicts.empty")}</p>
            <p className="mt-1 max-w-sm text-sm text-muted">{t("intune.conflicts.emptyText")}</p>
          </div>
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[760px] text-sm">
              <caption className="sr-only">{t("intune.conflicts.tab")}</caption>
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th scope="col" className={`${th} pl-5`}>
                    {t("intune.conflicts.cols.device")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.conflicts.cols.area")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.conflicts.cols.owner")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.conflicts.cols.what")}
                  </th>
                  <th scope="col" className={`${th} pr-5`}>
                    <span className="sr-only">{t("intune.registration.cols.actions")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {rows.map((c) => (
                  <tr key={`${c.deviceId}-${c.area}`} className="hover:bg-surface-muted/50">
                    <td className="py-3 pr-2.5 pl-5 font-medium whitespace-nowrap">{c.hostname || c.deviceId}</td>
                    <td className="px-2.5 py-3 whitespace-nowrap">
                      <span className="inline-flex items-center gap-2">
                        <span className="text-muted">{areaIcons[c.area as IntuneArea]}</span>
                        {areaName(c.area)}
                      </span>
                    </td>
                    <td className="px-2.5 py-3 whitespace-nowrap">
                      <OwnerBadge owner={c.owner} />
                    </td>
                    <td className="max-w-[420px] px-2.5 py-3 text-xs text-muted">{t(`intune.conflicts.what.${c.owner === "fleetwarden" ? "fleetwarden" : "report"}`, { area: areaName(c.area) })}</td>
                    <td className="py-3 pr-5 pl-2.5 text-right whitespace-nowrap">
                      <Link
                        to={`/devices/${c.deviceId}?tab=intune`}
                        className="inline-flex items-center gap-1 rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                        aria-label={t("intune.devices.openDeviceFor", { name: c.hostname || c.deviceId })}
                      >
                        {t("intune.devices.open")}
                        <ArrowUpRight className="size-3.5" aria-hidden />
                      </Link>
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
            <Button variant="secondary" size="sm" disabled={page === 0} onClick={() => setPage(page - 1)}>
              {t("devices.previous")}
            </Button>
            <Button variant="secondary" size="sm" disabled={(page + 1) * pageSize >= total} onClick={() => setPage(page + 1)}>
              {t("devices.next")}
            </Button>
          </nav>
        </div>
      )}
    </div>
  );
}
