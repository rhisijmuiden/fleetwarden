// Intune part 3 (docs/intune-contract.md): enrolling devices from FleetWarden, the enrollment
// jobs and their timeline, Intune remote actions and plain-language error texts.
import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { CheckCircle2, CircleDashed, CloudUpload, HardDriveDownload, Loader2, RotateCcw, ShieldCheck, TriangleAlert, XCircle } from "lucide-react";
import { ApiError, get, intuneApi, type IntuneEnrollJob, type IntuneEnrollMethod, type IntuneEnrollResult, type IntuneSettings, type Platform } from "../../api";
import { useAuth } from "../../auth";
import { useModules } from "../../modules";
import { Alert, Badge, Button, Field, Input, Modal, Select, formatDate, useErrorText } from "../../components/ui";
import type { OSDProfile } from "../osdeploy/types";
import { timeAgo } from "../devices/util";
import { intuneConfigured } from "./util";
import { useSentBy } from "./autopilot";

/** Codes with an Intune-specific explanation (API errors, skip reasons and job errors). */
const intuneCodes = [
  "enrollment_disabled",
  "actions_disabled",
  "confirm_required",
  "osdeploy_off",
  "not_entra_joined",
  "already_enrolled",
  "not_in_autopilot",
  "offline",
  "device_offline",
  "timeout",
  "not_in_intune",
  "not_windows",
  "out_of_scope",
  "identifier_conflict",
  "invalid_ownership",
];

/** Like useErrorText, but explains the Intune part-3 codes in their own words. */
export function useIntuneErrorText() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  return (e: unknown) => (e instanceof ApiError && intuneCodes.includes(e.code) ? t(`intune.errors.${e.code}`) : errorText(e));
}

/** The explanation of a failed enrollment job: a known code, or the agent's own message. */
/** Stable errorCode values of enrollment jobs (agent and server); docs/intune-contract.md. */
const jobCodes = [
  "unsupported_platform",
  "job_running",
  "unknown_method",
  "not_entra_joined",
  "policy_failed",
  "start_failed",
  "enroll_timeout",
  "no_user",
  "user_scope",
  "enrollment_restricted",
  "other_mdm",
  "mdm_blocked",
  "enroll_failed",
  "wipe_access_denied",
  "wipe_unavailable",
  "wipe_failed",
  "offline",
  "timeout",
  "no_serial",
  "invalid_hostname",
  "osd_registration_exists",
  "osd_registration_failed",
];

/** The explanation of a failed enrollment job: its errorCode in the user's language, else the message. */
export function useJobErrorText() {
  const { t } = useTranslation();
  return (job: Pick<IntuneEnrollJob, "error" | "errorCode">) => {
    const code = job.errorCode || job.error;
    if (jobCodes.includes(code)) return t(`intune.jobErrors.${code}`);
    if (intuneCodes.includes(code)) return t(`intune.errors.${code}`);
    return job.error || t("intune.errors.unknown");
  };
}

/** What the signed-in user may do in part 3. Loads the settings once. */
export function useIntuneAccess(): { settings: IntuneSettings | null; enroll: boolean; actions: boolean; autopilot: boolean } {
  const { can } = useAuth();
  const { on } = useModules();
  const want = on("intune") && (can("intune.actions") || can("intune.register"));
  const [settings, setSettings] = useState<IntuneSettings | null>(null);
  useEffect(() => {
    if (!want) return;
    intuneApi
      .settings()
      .then(setSettings)
      .catch(() => setSettings(null));
  }, [want]);
  const ok = want && !!settings && intuneConfigured(settings);
  return {
    settings,
    enroll: ok && can("intune.actions") && !!settings?.enrollment,
    actions: ok && can("intune.actions") && !!settings?.actions,
    autopilot: ok && can("intune.register") && !!settings?.autopilotRegistration,
  };
}

// ---- status and timeline ----

const statusTone = { queued: "neutral", running: "primary", enrolled: "success", error: "danger" } as const;

export function EnrollStatusBadge({ status }: { status: string }) {
  const { t } = useTranslation();
  return (
    <Badge tone={statusTone[status as keyof typeof statusTone] ?? "neutral"}>
      {status === "running" && <Loader2 className="mr-1 size-3 animate-spin motion-reduce:animate-none" aria-hidden />}
      {t(`intune.enroll.status.${status}`, { defaultValue: status })}
    </Badge>
  );
}

/** The steps a job walks through, by method. */
const methodSteps: Record<IntuneEnrollMethod, string[]> = {
  mdm: ["queued", "policy-set", "enrolling", "enrolled"],
  "autopilot-reset": ["queued", "wiping", "enrolled"],
  reinstall: ["queued", "reinstalling", "enrolled"],
};

type StepState = "done" | "current" | "todo" | "failed";

/** queued → policy-set / enrolling / wiping / reinstalling → enrolled (or the step that failed). */
export function EnrollTimeline({ job }: { job: IntuneEnrollJob }) {
  const { t, i18n } = useTranslation();
  const sentBy = useSentBy();
  const explain = useJobErrorText();
  const lang = i18n.language;
  const keys = methodSteps[job.method] ?? methodSteps.mdm;
  // The index of the step the job is at.
  const at = job.status === "queued" ? 0 : job.status === "enrolled" ? keys.length - 1 : Math.max(1, keys.indexOf(job.step || keys[1]));
  const steps = keys.map((k, i) => {
    let state: StepState = i < at ? "done" : i === at ? "current" : "todo";
    if (job.status === "enrolled") state = "done";
    if (job.status === "error" && i === at) state = "failed";
    let detail: ReactNode;
    if (k === "queued") detail = sentBy(job.createdBy);
    else if (state === "current") detail = t(`intune.enroll.timeline.text.${k}`, { defaultValue: "" });
    else if (state === "failed") detail = <span className="block text-fg/90">{explain(job)}</span>;
    else if (k === "enrolled" && state === "done") detail = t("intune.enroll.timeline.text.done");
    const when = k === "queued" ? job.createdAt : state === "failed" || (k === "enrolled" && state === "done") ? job.updatedAt : undefined;
    return { key: k, state, detail, when, label: state === "failed" && k === "enrolled" ? t("intune.enroll.timeline.failed") : t(`intune.enroll.timeline.${k}`) };
  });
  const icon = {
    done: <CheckCircle2 className="size-5 text-success" aria-hidden />,
    current: <Loader2 className="size-5 animate-spin text-primary motion-reduce:animate-none" aria-hidden />,
    todo: <CircleDashed className="size-5 text-muted" aria-hidden />,
    failed: <XCircle className="size-5 text-danger" aria-hidden />,
  };
  return (
    <ol aria-label={t("intune.enroll.timeline.label")}>
      {steps.map((s, i) => (
        <li key={s.key} className="relative flex gap-3 pb-4 last:pb-0">
          {i < steps.length - 1 && <span className={`absolute top-6 bottom-0 left-[9.5px] w-px ${s.state === "done" ? "bg-success/40" : "bg-line"}`} aria-hidden />}
          <span className="relative shrink-0 bg-surface">{icon[s.state]}</span>
          <div className="min-w-0 flex-1 pt-px text-sm">
            <p className={`flex flex-wrap items-baseline gap-x-2 font-medium ${s.state === "todo" ? "text-muted" : s.state === "failed" ? "text-danger" : ""}`}>
              {s.label}
              <span className="sr-only">({t(`intune.registration.timeline.state.${s.state}`)})</span>
              {s.when && (
                <time dateTime={s.when} title={formatDate(s.when, lang)} className="text-xs font-normal text-muted">
                  {timeAgo(s.when, lang)}
                </time>
              )}
            </p>
            {s.detail && <div className="mt-0.5 text-xs text-muted">{s.detail}</div>}
          </div>
        </li>
      ))}
    </ol>
  );
}

// ---- enroll dialog ----

/** What the page knows about a selected device, for the preview. */
export type EnrollCandidate = { id: string; hostname: string; platform: Platform; online: boolean; enrolled: boolean; inAutopilot: boolean };

const methods: { key: IntuneEnrollMethod; icon: ReactNode; agentStays: boolean; destructive: boolean }[] = [
  { key: "mdm", icon: <CloudUpload className="size-4" />, agentStays: true, destructive: false },
  { key: "autopilot-reset", icon: <RotateCcw className="size-4" />, agentStays: false, destructive: true },
  { key: "reinstall", icon: <HardDriveDownload className="size-4" />, agentStays: true, destructive: true },
];

/** Why the server will most likely skip a device for a method, from what the page knows. */
function predictSkip(d: EnrollCandidate, m: IntuneEnrollMethod): string {
  if (d.platform !== "windows") return "not_windows";
  if (d.enrolled) return "already_enrolled";
  if (m !== "mdm" && !d.inAutopilot) return "not_in_autopilot";
  if (m !== "reinstall" && !d.online) return "offline";
  return "";
}

export function EnrollDialog({
  open,
  ids,
  known,
  onClose,
  onDone,
}: {
  open: boolean;
  ids: string[];
  /** The selected devices the page has loaded; may be fewer than ids. */
  known: EnrollCandidate[];
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const { t } = useTranslation();
  const { on } = useModules();
  const errorText = useIntuneErrorText();
  const [method, setMethod] = useState<IntuneEnrollMethod>("mdm");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<IntuneEnrollResult | null>(null);
  const osdeploy = on("osdeploy");
  // Reinstall: OS deployment profiles with the Autopilot hand-over (null while loading).
  const [profiles, setProfiles] = useState<OSDProfile[] | null>(null);
  const [profileId, setProfileId] = useState(0);

  useEffect(() => {
    if (!open) return;
    setMethod("mdm");
    setProfiles(null);
    setProfileId(0);
    setConfirm("");
    setError(null);
    setResult(null);
  }, [open]);
  useEffect(() => setConfirm(""), [method]);
  useEffect(() => {
    if (!open || method !== "reinstall" || profiles) return;
    get<OSDProfile[]>("/osdeploy/profiles")
      .then((r) => {
        const list = (r ?? []).filter((p) => p.autopilotHandover);
        setProfiles(list);
        if (list.length === 1) setProfileId(list[0].id);
      })
      .catch(() => setProfiles([]));
  }, [open, method, profiles]);
  const reinstall = method === "reinstall";
  const noProfile = reinstall && (!profiles || profiles.length === 0 || !profileId);

  const single = ids.length === 1;
  const name = (id: string) => known.find((d) => d.id === id)?.hostname ?? id;
  const expected = single ? name(ids[0]) : `${ids.length} devices`;
  const needsConfirm = method === "autopilot-reset";
  const confirmed = !needsConfirm || confirm.trim() === expected;
  const tooMany = ids.length > 100;

  const skips = known.map((d) => [d, predictSkip(d, method)] as const).filter(([, r]) => r);
  const byReason = skips.reduce<Record<string, string[]>>((acc, [d, r]) => ((acc[r] ??= []).push(d.hostname), acc), {});
  const eligible = ids.length - skips.length;

  const submit = () => {
    setBusy(true);
    setError(null);
    intuneApi
      .enroll({ deviceIds: ids, method, ...(needsConfirm ? { confirm: confirm.trim() } : {}), ...(reinstall && profileId ? { profileId } : {}) })
      .then((r) => setResult({ jobs: r.jobs ?? [], skipped: r.skipped ?? [] }))
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };

  const title = single ? t("intune.enroll.dialog.titleOne", { name: name(ids[0]) }) : t("intune.enroll.dialog.title", { count: ids.length });

  if (result) {
    const sent = t("intune.enroll.dialog.started", { count: result.jobs.length });
    const skipped = result.skipped.reduce<Record<string, string[]>>((acc, s) => ((acc[s.reason] ??= []).push(name(s.deviceId)), acc), {});
    return (
      <Modal
        open={open}
        onClose={() => onDone(sent)}
        title={title}
        wide
        footer={
          <>
            <Link
              to="/intune?view=enrollments"
              className="inline-flex h-9 items-center rounded-md border border-line bg-surface px-4 text-sm font-medium outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
            >
              {t("intune.enroll.dialog.viewJobs")}
            </Link>
            <Button onClick={() => onDone(sent)}>{t("common.close")}</Button>
          </>
        }
      >
        {result.jobs.length > 0 ? (
          <Alert tone="success" title={sent}>
            {t(`intune.enroll.dialog.startedText.${method}`)}
          </Alert>
        ) : (
          <Alert tone="warning" title={t("intune.enroll.dialog.noneStarted")} />
        )}
        {result.skipped.length > 0 && <SkipList title={t("intune.enroll.dialog.skippedTitle", { count: result.skipped.length })} byReason={skipped} />}
      </Modal>
    );
  }

  const chosen = methods.find((m) => m.key === method)!;
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      wide
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button
            variant={chosen.destructive ? "danger" : "primary"}
            loading={busy}
            disabled={!confirmed || tooMany || eligible <= 0 || (reinstall && (!osdeploy || noProfile))}
            icon={chosen.icon}
            onClick={submit}
          >
            {t(`intune.enroll.methods.${method}.submit`, { count: Math.max(eligible, 0) })}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      {tooMany && <Alert tone="warning">{t("intune.enroll.dialog.tooMany")}</Alert>}

      <fieldset>
        <legend className="mb-2 text-sm font-medium">{t("intune.enroll.dialog.how")}</legend>
        <div className="space-y-2">
          {methods.map((m) => (
            <MethodCard key={m.key} method={m} checked={method === m.key} disabled={m.key === "reinstall" && !osdeploy} onSelect={() => setMethod(m.key)} />
          ))}
        </div>
      </fieldset>

      <section aria-labelledby="enroll-preview" className="rounded-md border border-line">
        <h3 id="enroll-preview" className="flex items-center justify-between gap-3 border-b border-line px-3.5 py-2.5 text-sm font-medium">
          {t("intune.enroll.dialog.preview")}
          <span className="text-xs font-normal text-muted">{t("intune.enroll.dialog.previewHint")}</span>
        </h3>
        <ul className="space-y-2 px-3.5 py-3 text-sm">
          <li className="flex items-start gap-2.5">
            <Count n={Math.max(0, eligible)} go />
            <span className="font-medium">{t(`intune.enroll.methods.${method}.will`, { count: Math.max(0, eligible) })}</span>
          </li>
          {Object.entries(byReason).map(([r, names]) => (
            <li key={r} className="flex items-start gap-2.5">
              <Count n={names.length} />
              <span className="min-w-0">
                {t(`intune.enroll.skip.${r}`)}
                <span className="block truncate text-xs text-muted">{names.join(", ")}</span>
              </span>
            </li>
          ))}
        </ul>
      </section>

      {reinstall && osdeploy && profiles && (
        <div className="rounded-md border border-line bg-surface-muted/50 px-3.5 py-3">
          {profiles.length === 0 ? (
            <p className="text-sm">
              {t("intune.enroll.profile.none")}{" "}
              <Link to="/os-deployment?tab=profiles" className="rounded-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary">
                {t("intune.enroll.profile.toProfiles")}
              </Link>
            </p>
          ) : (
            <Field label={t("intune.enroll.profile.label")} hint={t("intune.enroll.profile.hint")}>
              {(id) => (
                <Select id={id} value={profileId || ""} onChange={(e) => setProfileId(Number(e.target.value))}>
                  {profiles.length > 1 && <option value="">{t("intune.enroll.profile.choose")}</option>}
                  {profiles.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                      {p.editionName ? ` (${p.editionName})` : ""}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          )}
        </div>
      )}

      {needsConfirm && (
        <div className="rounded-md border border-danger/40 bg-danger/5 px-3.5 py-3">
          <Field label={single ? t("intune.enroll.dialog.confirmHost", { name: expected }) : t("intune.enroll.dialog.confirmCount", { text: expected })}>
            {(id) => <Input id={id} value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" spellCheck={false} placeholder={expected} />}
          </Field>
        </div>
      )}
    </Modal>
  );
}

function Count({ n, go }: { n: number; go?: boolean }) {
  return (
    <span className={`mt-0.5 grid h-5 min-w-7 place-items-center rounded-sm px-1 text-xs font-semibold tabular-nums ${go ? "bg-primary/10 text-primary" : "bg-surface-muted text-muted"}`}>{n}</span>
  );
}

/** One enroll method as a choice card: when to use it, what the user notices, and whether the agent stays. */
function MethodCard({ method, checked, disabled, onSelect }: { method: (typeof methods)[number]; checked: boolean; disabled: boolean; onSelect: () => void }) {
  const { t } = useTranslation();
  const k = method.key;
  const danger = k === "autopilot-reset";
  const ring = checked ? (danger ? "border-danger bg-danger/5" : "border-primary bg-primary/5") : "border-line bg-surface hover:bg-surface-muted/60";
  return (
    <label
      className={`relative block cursor-pointer rounded-lg border px-3.5 py-3 transition-colors has-[:disabled]:cursor-not-allowed has-[:disabled]:opacity-60 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary has-[:focus-visible]:ring-offset-2 has-[:focus-visible]:ring-offset-surface ${ring}`}
    >
      <input type="radio" name="enroll-method" value={k} checked={checked} disabled={disabled} onChange={onSelect} className="sr-only" />
      <span className="flex items-start gap-3">
        <span className={`grid size-8 shrink-0 place-items-center rounded-md ${checked ? (danger ? "bg-danger text-white" : "bg-primary text-primary-contrast") : "bg-surface-muted text-muted"}`}>
          {method.icon}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-medium">
            {t(`intune.enroll.methods.${k}.title`)}
            <span className="text-xs font-normal text-muted">{t(`intune.enroll.methods.${k}.needs`)}</span>
          </span>
          <span className="mt-0.5 block text-xs text-muted">{disabled ? t("intune.enroll.methods.reinstall.off") : t(`intune.enroll.methods.${k}.when`)}</span>
          <span className="mt-2 grid gap-x-5 gap-y-2 text-xs sm:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
            <span className="min-w-0">
              <span className="block font-medium text-fg/80">{t("intune.enroll.dialog.userNotices")}</span>
              <span className="text-muted">{t(`intune.enroll.methods.${k}.user`)}</span>
            </span>
            <span className="min-w-0">
              <span className="block font-medium text-fg/80">{t("intune.enroll.dialog.agent")}</span>
              <span className={`inline-flex items-start gap-1 ${method.agentStays ? "text-success" : "text-danger"}`}>
                {method.agentStays ? <ShieldCheck className="mt-px size-3.5 shrink-0" aria-hidden /> : <TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden />}
                {t(`intune.enroll.methods.${k}.agent`)}
              </span>
            </span>
          </span>
        </span>
      </span>
    </label>
  );
}

/** Skipped devices grouped by reason, each with a hint on what to do. */
export function SkipList({ title, byReason }: { title: string; byReason: Record<string, string[]> }) {
  const { t } = useTranslation();
  return (
    <div>
      <p className="text-sm font-medium">{title}</p>
      <ul className="mt-2 divide-y divide-line rounded-md border border-line">
        {Object.entries(byReason).map(([reason, names]) => (
          <li key={reason} className="px-3.5 py-2.5 text-sm">
            <p className="flex items-center justify-between gap-3">
              <span className="font-medium">{t(`intune.enroll.skip.${reason}`, { defaultValue: reason })}</span>
              <span className="text-xs text-muted tabular-nums">{names.length}</span>
            </p>
            <p className="mt-0.5 text-xs text-muted">{t(`intune.enroll.skipHint.${reason}`, { defaultValue: "" })}</p>
            <p className="mt-1 line-clamp-2 text-xs break-words text-fg/80">{names.join(", ")}</p>
          </li>
        ))}
      </ul>
    </div>
  );
}
