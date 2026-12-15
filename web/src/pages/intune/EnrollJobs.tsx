// Intune page > Enrollments: the enrollment jobs FleetWarden started (part 3), newest first.
import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowUpRight, CloudUpload } from "lucide-react";
import { intuneApi, type IntuneEnrollJob } from "../../api";
import { Alert, Button, Card, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { useSentBy } from "./autopilot";
import { EnrollStatusBadge, useJobErrorText } from "./enroll";

const statuses = ["", "queued", "running", "enrolled", "error"] as const;
const pageSize = 100;

export function EnrollJobsView() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const explain = useJobErrorText();
  const sentBy = useSentBy();
  const lang = i18n.language;
  const [params, setParams] = useSearchParams();
  const status = (statuses as readonly string[]).includes(params.get("status") ?? "") ? (params.get("status") ?? "") : "";
  const page = Math.max(0, Number(params.get("page")) || 0);
  const [rows, setRows] = useState<IntuneEnrollJob[] | null>(null);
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
      .enrollJobs({ status, limit: pageSize, offset: page * pageSize }, ctl.signal)
      .then((r) => {
        setRows(r.jobs ?? []);
        setTotal(r.total ?? r.jobs?.length ?? 0);
        setError(null);
      })
      .catch((e) => !ctl.signal.aborted && setError(errorText(e)));
    return () => ctl.abort();
  }, [status, page, tick]);
  // Follow jobs that are still running.
  const busy = rows?.some((r) => r.status === "queued" || r.status === "running");
  useEffect(() => {
    if (!busy) return;
    const id = setInterval(() => setTick((x) => x + 1), 20000);
    return () => clearInterval(id);
  }, [busy]);

  const th = "px-2.5 py-3 font-medium whitespace-nowrap";
  return (
    <div className="space-y-4" role="tabpanel">
      <div role="group" aria-label={t("intune.enroll.statusFilter")} className="inline-flex max-w-full overflow-x-auto rounded-md border border-line bg-surface p-0.5">
        {statuses.map((f) => {
          const active = status === f;
          return (
            <button
              key={f || "all"}
              type="button"
              aria-pressed={active}
              onClick={() => set("status", f)}
              className={`inline-flex h-8 items-center rounded-[calc(var(--radius-md)-2px)] px-3 text-sm font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${active ? "bg-primary/10 text-primary" : "text-muted hover:bg-surface-muted hover:text-fg"}`}
            >
              {f ? t(`intune.enroll.status.${f}`) : t("intune.filters.all")}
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
            <CloudUpload className="size-10 text-muted" strokeWidth={1.5} aria-hidden />
            <p className="mt-3 font-medium">{status ? t("intune.enroll.jobsNoMatch") : t("intune.enroll.jobsEmpty")}</p>
            {!status && (
              <p className="mt-1 max-w-sm text-sm text-muted">
                {t("intune.enroll.jobsEmptyText")}{" "}
                <Link to="/devices" className="rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary">
                  {t("intune.registration.toDevices")}
                </Link>
              </p>
            )}
          </div>
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[900px] text-sm">
              <caption className="sr-only">{t("intune.enroll.tab")}</caption>
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th scope="col" className={`${th} pl-5`}>
                    {t("intune.conflicts.cols.device")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.enroll.cols.method")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.registration.cols.status")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.enroll.cols.started")}
                  </th>
                  <th scope="col" className={th}>
                    {t("intune.enroll.cols.updated")}
                  </th>
                  <th scope="col" className={`${th} pr-5`}>
                    <span className="sr-only">{t("intune.registration.cols.actions")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {rows.map((r) => (
                  <tr key={r.id} className="align-top hover:bg-surface-muted/50">
                    <td className="py-3 pr-2.5 pl-5 font-medium whitespace-nowrap">{r.hostname || <span className="font-mono text-xs font-normal">{r.deviceId}</span>}</td>
                    <td className="px-2.5 py-3 whitespace-nowrap">{t(`intune.enroll.methods.${r.method}.short`, { defaultValue: r.method })}</td>
                    <td className="max-w-[380px] px-2.5 py-3">
                      <span className="flex flex-wrap items-center gap-2">
                        <EnrollStatusBadge status={r.status} />
                        {(r.status === "running" || r.status === "error") && r.step && r.step !== "enrolled" && (
                          <span className="text-xs text-muted">{t(`intune.enroll.timeline.${r.step}`, { defaultValue: r.step })}</span>
                        )}
                      </span>
                      {r.status === "error" && <p className="mt-1 text-xs text-muted">{explain(r)}</p>}
                    </td>
                    <td className="px-2.5 py-3 text-xs whitespace-nowrap text-muted">
                      <time dateTime={r.createdAt} title={formatDate(r.createdAt, lang)} className="block text-fg">
                        {timeAgo(r.createdAt, lang)}
                      </time>
                      {sentBy(r.createdBy)}
                    </td>
                    <td className="px-2.5 py-3 text-xs whitespace-nowrap text-muted">
                      <time dateTime={r.updatedAt} title={formatDate(r.updatedAt, lang)}>
                        {timeAgo(r.updatedAt, lang)}
                      </time>
                    </td>
                    <td className="py-3 pr-5 pl-2.5 text-right whitespace-nowrap">
                      <Link
                        to={`/devices/${r.deviceId}?tab=intune`}
                        className="inline-flex items-center gap-1 rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                        aria-label={t("intune.devices.openDeviceFor", { name: r.hostname || r.deviceId })}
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
