// Device detail > Intune, part 3: MDM state reported by the agent, the last enrollment job,
// conflicts per policy area, and Intune remote actions.
import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { CheckCircle2, CloudUpload, Eraser, LogOut, Power, RefreshCcw, RotateCcw, Scale, TriangleAlert } from "lucide-react";
import { intuneApi, type Device, type DeviceIntuneInfo, type IntuneAction, type IntuneArea, type IntuneEnrollJob } from "../../api";
import { Alert, Badge, Button, Card, Field, Input, Modal, formatDate } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { EnrollDialog, EnrollStatusBadge, EnrollTimeline, useIntuneErrorText } from "./enroll";
import { OwnerBadge, areaIcons, ownershipLink, useAreaName } from "./ownership";

/** MDM state, conflicts and the last enrollment job, with the enroll button. */
export function MdmCard({ device, row, canEnroll, onDone }: { device: Device; row: DeviceIntuneInfo; canEnroll: boolean; onDone: (notice: string) => void }) {
  const { t, i18n } = useTranslation();
  const areaName = useAreaName();
  const lang = i18n.language;
  const [job, setJob] = useState<IntuneEnrollJob | null | undefined>(undefined);
  const [conflicts, setConflicts] = useState(row.conflicts);
  const [open, setOpen] = useState(false);
  const [tick, setTick] = useState(0);
  const mdm = row.mdm;

  useEffect(() => {
    intuneApi
      .enrollJobs({ deviceId: device.id, limit: 1 })
      .then((r) => setJob(r.jobs?.[0] ?? null))
      .catch(() => setJob(null));
  }, [device.id, tick]);
  // Servers that do not put the conflicts on the device answer them from the conflicts list.
  useEffect(() => {
    if (row.conflicts) return setConflicts(row.conflicts);
    intuneApi
      .conflicts({ deviceId: device.id, limit: 100 })
      .then((r) => setConflicts((r.conflicts ?? []).filter((c) => c.deviceId === device.id)))
      .catch(() => setConflicts([]));
  }, [device.id, row.conflicts]);
  const running = job?.status === "queued" || job?.status === "running";
  useEffect(() => {
    if (!running) return;
    const id = setInterval(() => setTick((x) => x + 1), 20000);
    return () => clearInterval(id);
  }, [running]);

  const enrolled = !!(mdm?.enrolled || row.intuneId);
  const blocked = device.platform !== "windows" ? t("intune.enroll.skip.not_windows") : running ? t("intune.enroll.running") : "";

  return (
    <Card
      title={t("intune.mdm.title")}
      description={t("intune.mdm.subtitle")}
      actions={
        canEnroll &&
        !enrolled && (
          <Button size="sm" icon={<CloudUpload className="size-3.5" />} disabled={!!blocked} title={blocked || undefined} onClick={() => setOpen(true)}>
            {job?.status === "error" ? t("intune.enroll.again") : t("intune.enroll.button")}
          </Button>
        )
      }
    >
      <div className="grid gap-x-10 gap-y-6 md:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
        <div className="min-w-0 space-y-4">
          <div className="flex gap-2.5">
            <span className="mt-px shrink-0">{mdm?.enrolled ? <CheckCircle2 className="size-5 text-success" aria-hidden /> : <CloudUpload className="size-5 text-muted" aria-hidden />}</span>
            <div className="min-w-0 text-sm">
              <p className="font-medium">{mdm ? (mdm.enrolled ? t("intune.mdm.enrolled") : t("intune.mdm.notEnrolled")) : t("intune.mdm.unknown")}</p>
              <p className="mt-0.5 text-xs text-muted">{mdm ? (mdm.enrolled ? t("intune.mdm.enrolledText") : t("intune.mdm.notEnrolledText")) : t("intune.mdm.unknownText")}</p>
              {mdm?.reportedAt && (
                <p className="mt-0.5 text-xs text-muted">
                  <time dateTime={mdm.reportedAt} title={formatDate(mdm.reportedAt, lang)}>
                    {t("intune.mdm.reportedAt", { when: timeAgo(mdm.reportedAt, lang) })}
                  </time>
                </p>
              )}
            </div>
          </div>
          {mdm?.enrolled && mdm.inIntune === false && (
            <Alert tone="warning" title={t("intune.mdm.notInIntuneTitle")}>
              {t("intune.mdm.notInIntuneText")}
            </Alert>
          )}
          {mdm?.enrolled && (
            <dl className="grid grid-cols-[minmax(110px,40%)_1fr] gap-x-4 gap-y-2.5 text-sm">
              <dt className="text-muted">{t("intune.mdm.provider")}</dt>
              <dd className="min-w-0 break-words">{mdm.provider || "–"}</dd>
              <dt className="text-muted">{t("intune.mdm.upn")}</dt>
              <dd className="min-w-0 break-words">{mdm.upn || "–"}</dd>
              <dt className="text-muted">{t("intune.mdm.since")}</dt>
              <dd className="min-w-0">
                {mdm.enrolledAt ? (
                  <time dateTime={mdm.enrolledAt} title={formatDate(mdm.enrolledAt, lang)}>
                    {formatDate(mdm.enrolledAt, lang)} ({timeAgo(mdm.enrolledAt, lang)})
                  </time>
                ) : (
                  "–"
                )}
              </dd>
              <dt className="text-muted">{t("intune.mdm.policyAreas")}</dt>
              <dd className="flex min-w-0 flex-wrap gap-1.5">
                {mdm.policyAreas?.length ? mdm.policyAreas.map((a) => <Badge key={a}>{areaName(a)}</Badge>) : <span className="text-muted">{t("intune.mdm.noPolicies")}</span>}
              </dd>
            </dl>
          )}
          {canEnroll && !enrolled && blocked && <p className="pl-[30px] text-xs text-muted">{blocked}</p>}
        </div>

        <div className="min-w-0 md:border-l md:border-line md:pl-10">
          <h3 className="mb-3 flex flex-wrap items-center gap-2 text-xs font-medium text-muted">
            {t("intune.enroll.lastJob")}
            {job && (
              <>
                <EnrollStatusBadge status={job.status} />
                <span className="font-normal">{t(`intune.enroll.methods.${job.method}.short`, { defaultValue: job.method })}</span>
              </>
            )}
          </h3>
          {job ? <EnrollTimeline job={job} /> : <p className="text-sm text-muted">{job === undefined ? "…" : t("intune.enroll.noJob")}</p>}
        </div>
      </div>

      <div className="-mx-5 mt-6 -mb-5 border-t border-line px-5 py-4">
        <h3 className="flex flex-wrap items-center justify-between gap-2 text-xs font-medium text-muted">
          <span className="inline-flex items-center gap-1.5">
            <Scale className="size-3.5" aria-hidden />
            {t("intune.mdm.conflictsTitle")}
          </span>
          <Link to={ownershipLink} className="rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary">
            {t("intune.conflicts.toSettings")}
          </Link>
        </h3>
        {!conflicts?.length ? (
          <p className="mt-2 flex items-center gap-2 text-sm text-muted">
            <CheckCircle2 className="size-4 text-success" aria-hidden />
            {t("intune.mdm.noConflicts")}
          </p>
        ) : (
          <ul className="mt-2.5 grid gap-2 sm:grid-cols-2">
            {conflicts.map((c) => (
              <li key={c.area} className="flex items-start gap-2.5 rounded-md border border-danger/30 bg-danger/5 px-3 py-2.5 text-sm">
                <span className="mt-0.5 text-danger">{areaIcons[c.area as IntuneArea] ?? <TriangleAlert className="size-4" aria-hidden />}</span>
                <span className="min-w-0 flex-1">
                  <span className="flex flex-wrap items-center gap-2 font-medium">
                    {areaName(c.area)}
                    <OwnerBadge owner={c.owner} />
                  </span>
                  <span className="mt-0.5 block text-xs text-muted">{t(`intune.conflicts.what.${c.owner === "fleetwarden" ? "fleetwarden" : "report"}`, { area: areaName(c.area) })}</span>
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>

      <EnrollDialog
        open={open}
        ids={[device.id]}
        known={[{ id: device.id, hostname: device.hostname, platform: device.platform, online: device.online, enrolled, inAutopilot: !!row.autopilotId }]}
        onClose={() => setOpen(false)}
        onDone={(msg) => {
          setOpen(false);
          setTick((x) => x + 1);
          onDone(msg);
        }}
      />
    </Card>
  );
}

// ---- remote actions ----

const actionIcons: Record<IntuneAction, ReactNode> = {
  sync: <RefreshCcw className="size-4" />,
  reboot: <Power className="size-4" />,
  autopilotReset: <RotateCcw className="size-4" />,
  retire: <LogOut className="size-4" />,
  wipe: <Eraser className="size-4" />,
};
const destructive: IntuneAction[] = ["autopilotReset", "retire", "wipe"];

/** Sync and restart, plus the destructive actions that need the hostname typed. */
export function ActionsCard({ device, onDone }: { device: Device; onDone: (notice: string) => void }) {
  const { t } = useTranslation();
  const errorText = useIntuneErrorText();
  const [action, setAction] = useState<IntuneAction | null>(null);
  const [syncing, setSyncing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const sync = () => {
    setSyncing(true);
    setError(null);
    intuneApi
      .action(device.id, { action: "sync" })
      .then(() => onDone(t("intune.actions.done.sync", { name: device.hostname })))
      .catch((e) => setError(errorText(e)))
      .finally(() => setSyncing(false));
  };

  return (
    <Card title={t("intune.actions.title")} description={t("intune.actions.subtitle")}>
      {error && (
        <div className="mb-4">
          <Alert tone="danger">{error}</Alert>
        </div>
      )}
      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)]">
        <ul className="space-y-3">
          {(["sync", "reboot"] as const).map((a) => (
            <ActionRow key={a} action={a}>
              <Button size="sm" variant="secondary" icon={actionIcons[a]} loading={a === "sync" && syncing} onClick={() => (a === "sync" ? sync() : setAction(a))}>
                {t(`intune.actions.${a}.button`)}
              </Button>
            </ActionRow>
          ))}
        </ul>
        <section aria-labelledby="intune-danger" className="rounded-lg border border-danger/30">
          <h3 id="intune-danger" className="flex items-center gap-2 border-b border-danger/20 px-4 py-2.5 text-sm font-medium text-danger">
            <TriangleAlert className="size-4" aria-hidden />
            {t("intune.actions.dangerTitle")}
          </h3>
          <ul className="divide-y divide-line px-4">
            {destructive.map((a) => (
              <ActionRow key={a} action={a} padded>
                <Button size="sm" variant="ghost" className="text-danger hover:bg-danger/10 hover:text-danger" icon={actionIcons[a]} onClick={() => setAction(a)}>
                  {t(`intune.actions.${a}.button`)}
                </Button>
              </ActionRow>
            ))}
          </ul>
        </section>
      </div>
      <ActionDialog
        device={device}
        action={action}
        onClose={() => setAction(null)}
        onDone={(msg) => {
          setAction(null);
          onDone(msg);
        }}
      />
    </Card>
  );
}

function ActionRow({ action, padded, children }: { action: IntuneAction; padded?: boolean; children: ReactNode }) {
  const { t } = useTranslation();
  return (
    <li className={`flex flex-wrap items-start justify-between gap-x-4 gap-y-2 ${padded ? "py-3" : ""}`}>
      <div className="min-w-0 flex-1 basis-56">
        <p className="text-sm font-medium">{t(`intune.actions.${action}.title`)}</p>
        <p className="mt-0.5 text-xs text-muted">{t(`intune.actions.${action}.text`)}</p>
      </div>
      <span className="shrink-0">{children}</span>
    </li>
  );
}

function ActionDialog({ device, action, onClose, onDone }: { device: Device; action: IntuneAction | null; onClose: () => void; onDone: (notice: string) => void }) {
  const { t } = useTranslation();
  const errorText = useIntuneErrorText();
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    setConfirm("");
    setError(null);
  }, [action]);
  const typed = !!action && destructive.includes(action);
  const ok = !typed || confirm.trim() === device.hostname;
  const run = () => {
    if (!action) return;
    setBusy(true);
    setError(null);
    intuneApi
      .action(device.id, { action, ...(typed ? { confirm: confirm.trim() } : {}) })
      .then(() => onDone(t(`intune.actions.done.${action}`, { name: device.hostname })))
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open={!!action}
      onClose={onClose}
      title={action ? t(`intune.actions.${action}.confirmTitle`, { name: device.hostname }) : ""}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant={typed ? "danger" : "primary"} loading={busy} disabled={!ok} icon={action ? actionIcons[action] : undefined} onClick={run}>
            {action ? t(`intune.actions.${action}.button`) : ""}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      {action && <p className="text-sm">{t(`intune.actions.${action}.confirmText`, { name: device.hostname })}</p>}
      {action && typed && <p className="text-sm text-muted">{t(`intune.actions.${action}.agentNote`)}</p>}
      {typed && (
        <Field label={t("intune.actions.typeHost", { name: device.hostname })}>
          {(id) => <Input id={id} value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" spellCheck={false} placeholder={device.hostname} />}
        </Field>
      )}
    </Modal>
  );
}
