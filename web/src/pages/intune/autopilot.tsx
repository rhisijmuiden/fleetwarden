// Autopilot registration (Intune part 2, docs/intune-contract.md): shared dialogs,
// status badges, the import timeline and plain-language Graph error texts.
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle, CheckCircle2, CircleDashed, Download, Loader2, Plane, Send, XCircle } from "lucide-react";
import { intuneApi, type AutopilotGroupRule, type AutopilotImport, type AutopilotRegisterResult, type IntuneSettings, type Platform } from "../../api";
import { useAuth } from "../../auth";
import { useModules } from "../../modules";
import { Alert, Badge, Button, Field, Input, Modal, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { intuneConfigured } from "./util";

/** Graph error codes we explain; anything else falls back to "unknown". */
const knownErrorCodes = ["ZtdDeviceAssignedToOtherTenant", "ZtdDeviceAlreadyAssigned", "ZtdDeviceDuplicated", "ZtdDeviceNotFound", "timeout", "forbidden", "bad_hash", "import_gone"];

/** The plain-language explanation of a failed import. */
export function useImportErrorText() {
  const { t } = useTranslation();
  return (imp: Pick<AutopilotImport, "errorCode" | "error">) => t(`intune.registration.errorCodes.${knownErrorCodes.includes(imp.errorCode) ? imp.errorCode : "unknown"}`);
}

/** Whether the signed-in user may register devices and registration is on. Loads the settings once. */
export function useAutopilotAccess(): { allowed: boolean; settings: IntuneSettings | null } {
  const { can } = useAuth();
  const { on } = useModules();
  const want = on("intune") && can("intune.register");
  const [settings, setSettings] = useState<IntuneSettings | null>(null);
  useEffect(() => {
    if (!want) return;
    intuneApi
      .settings()
      .then(setSettings)
      .catch(() => setSettings(null));
  }, [want]);
  return { allowed: want && !!settings && settings.autopilotRegistration && intuneConfigured(settings), settings };
}

export const groupTagValid = (v: string) => v.length <= 128 && !/[\u0000-\u001f\u007f]/.test(v);
export const upnValid = (v: string) => !v || /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(v);

/** The Entra dynamic-group rule that selects devices with this group tag. */
export const entraRule = (tag: string) => `(device.devicePhysicalIds -any (_ -eq "[OrderID]:${tag}"))`;

export function downloadBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** Who sent an import; auto-registration by a group rule shows as such. */
export function useSentBy() {
  const { t } = useTranslation();
  return (createdBy: string) =>
    !createdBy ? "" : createdBy === "auto" || createdBy === "system" ? t("intune.registration.timeline.byRule") : t("intune.registration.timeline.by", { user: createdBy });
}

const statusTone = { pending: "primary", complete: "success", error: "danger" } as const;

export function ImportStatusBadge({ status }: { status: string }) {
  const { t } = useTranslation();
  return (
    <Badge tone={statusTone[status as keyof typeof statusTone] ?? "neutral"}>
      {status === "pending" && <Loader2 className="mr-1 size-3 animate-spin motion-reduce:animate-none" aria-hidden />}
      {t(`intune.registration.status.${status}`, { defaultValue: status })}
    </Badge>
  );
}

// ---- timeline ----

type StepState = "done" | "current" | "todo" | "failed";

/** Sent → processing at Microsoft → registered (or failed), with the error explained. */
export function ImportTimeline({ imp }: { imp: AutopilotImport }) {
  const { t, i18n } = useTranslation();
  const explain = useImportErrorText();
  const sentBy = useSentBy();
  const lang = i18n.language;
  const steps: { key: string; label: string; state: StepState; when?: string; detail?: ReactNode }[] = [
    { key: "sent", label: t("intune.registration.timeline.sent"), state: "done", when: imp.createdAt, detail: sentBy(imp.createdBy) },
    {
      key: "pending",
      label: t("intune.registration.timeline.pending"),
      state: imp.status === "pending" ? "current" : "done",
      detail: imp.status === "pending" ? t("intune.registration.timeline.pendingText") : undefined,
    },
    imp.status === "error"
      ? {
          key: "error",
          label: t("intune.registration.timeline.failed"),
          state: "failed",
          when: imp.updatedAt,
          detail: (
            <>
              <span className="block text-fg/90">{explain(imp)}</span>
              {(imp.errorCode || imp.error) && <span className="mt-1 block font-mono text-[11px] break-all text-muted">{[imp.errorCode, imp.error].filter(Boolean).join(": ")}</span>}
            </>
          ),
        }
      : {
          key: "complete",
          label: t("intune.registration.timeline.complete"),
          state: imp.status === "complete" ? "done" : "todo",
          when: imp.status === "complete" ? imp.updatedAt : undefined,
          detail: imp.status === "complete" ? t("intune.registration.timeline.completeText") : undefined,
        },
  ];
  const icon = {
    done: <CheckCircle2 className="size-5 text-success" aria-hidden />,
    current: <Loader2 className="size-5 animate-spin text-primary motion-reduce:animate-none" aria-hidden />,
    todo: <CircleDashed className="size-5 text-muted" aria-hidden />,
    failed: <XCircle className="size-5 text-danger" aria-hidden />,
  };
  return (
    <ol className="space-y-0" aria-label={t("intune.registration.timeline.label")}>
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

// ---- register / export dialog ----

/** What the device list knows about a selected device, for the preview. */
export type AutopilotCandidate = { id: string; hostname: string; platform: Platform; groupId: number; groupName: string; inAutopilot: boolean };

type Mode = "register" | "export";

export function RegisterDialog({
  open,
  mode,
  ids,
  known,
  onClose,
  onDone,
}: {
  open: boolean;
  mode: Mode;
  ids: string[];
  /** The selected devices the page has loaded; may be fewer than ids when the selection spans pages. */
  known: AutopilotCandidate[];
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [rules, setRules] = useState<AutopilotGroupRule[]>([]);
  const [tag, setTag] = useState("");
  const [user, setUser] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<AutopilotRegisterResult | null>(null);

  // Prefill the group tag from the group rule when every selected device is in the same group.
  const group = useMemo(() => {
    const gs = new Set(known.map((d) => d.groupId));
    return known.length === ids.length && gs.size === 1 ? known[0] : null;
  }, [known, ids]);
  const rule = group ? rules.find((r) => r.groupId === group.groupId && r.groupTag) : undefined;

  useEffect(() => {
    if (!open) return;
    setError(null);
    setResult(null);
    setUser("");
    setTag("");
    intuneApi
      .groupRules()
      .then((r) => setRules(r.rules ?? []))
      .catch(() => setRules([]));
  }, [open]);
  useEffect(() => {
    if (open && rule) setTag(rule.groupTag);
  }, [open, rule?.groupTag]);

  const notWindows = known.filter((d) => d.platform !== "windows");
  const already = mode === "register" ? known.filter((d) => d.platform === "windows" && d.inAutopilot) : [];
  const eligible = ids.length - notWindows.length - already.length;
  const tagBad = !groupTagValid(tag);
  const userBad = !upnValid(user.trim());
  // Register: 500 per call; CSV export: 10,000.
  const tooMany = ids.length > (mode === "register" ? 500 : 10000);

  const submit = () => {
    setBusy(true);
    setError(null);
    const body = { deviceIds: ids, groupTag: tag.trim() };
    (mode === "register"
      ? intuneApi.register({ ...body, assignedUser: user.trim() }).then((r) => setResult({ imports: r.imports ?? [], skipped: r.skipped ?? [] }))
      : intuneApi.exportCsv(body).then(({ blob, filename }) => {
          downloadBlob(blob, filename);
          onDone(t("intune.registration.dialog.exported"));
        })
    )
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };

  const name = (id: string) => known.find((d) => d.id === id)?.hostname ?? id;
  const title = mode === "register" ? t("intune.registration.dialog.registerTitle", { count: ids.length }) : t("intune.registration.dialog.exportTitle", { count: ids.length });

  if (result) {
    const byReason = result.skipped.reduce<Record<string, string[]>>((acc, s) => ((acc[s.reason] ??= []).push(name(s.deviceId)), acc), {});
    return (
      <Modal
        open={open}
        onClose={() => onDone(t("intune.registration.dialog.sent", { count: result.imports.length }))}
        title={title}
        wide
        footer={
          <>
            <Link
              to="/intune?view=registrations"
              className="inline-flex h-9 items-center rounded-md border border-line bg-surface px-4 text-sm font-medium outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
            >
              {t("intune.registration.dialog.viewRegistrations")}
            </Link>
            <Button onClick={() => onDone(t("intune.registration.dialog.sent", { count: result.imports.length }))}>{t("common.close")}</Button>
          </>
        }
      >
        {result.imports.length > 0 ? (
          <Alert tone="success" title={t("intune.registration.dialog.sent", { count: result.imports.length })}>
            {t("intune.registration.dialog.sentText")}
          </Alert>
        ) : (
          <Alert tone="warning" title={t("intune.registration.dialog.noneSent")} />
        )}
        {result.skipped.length > 0 && (
          <div>
            <p className="text-sm font-medium">{t("intune.registration.dialog.skippedTitle", { count: result.skipped.length })}</p>
            <ul className="mt-2 divide-y divide-line rounded-md border border-line">
              {Object.entries(byReason).map(([reason, names]) => (
                <li key={reason} className="px-3.5 py-2.5 text-sm">
                  <p className="flex items-center justify-between gap-3">
                    <span className="font-medium">{t(`intune.registration.skip.${reason}`, { defaultValue: reason })}</span>
                    <span className="text-xs text-muted tabular-nums">{names.length}</span>
                  </p>
                  <p className="mt-0.5 text-xs text-muted">{t(`intune.registration.skipHint.${reason}`, { defaultValue: "" })}</p>
                  <p className="mt-1 line-clamp-2 text-xs break-words text-fg/80">{names.join(", ")}</p>
                </li>
              ))}
            </ul>
          </div>
        )}
      </Modal>
    );
  }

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
          <Button loading={busy} disabled={tagBad || userBad || tooMany || eligible <= 0} icon={mode === "register" ? <Send className="size-4" /> : <Download className="size-4" />} onClick={submit}>
            {mode === "register" ? t("intune.registration.dialog.register") : t("intune.registration.dialog.download")}
          </Button>
        </>
      }
    >
      <p className="text-sm text-muted">{mode === "register" ? t("intune.registration.dialog.registerIntro") : t("intune.registration.dialog.exportIntro")}</p>
      {error && <Alert tone="danger">{error}</Alert>}
      {tooMany && <Alert tone="warning">{mode === "register" ? t("intune.registration.dialog.tooManyRegister") : t("intune.registration.dialog.tooManyExport")}</Alert>}

      <div className={`grid gap-4 ${mode === "register" ? "sm:grid-cols-2" : ""}`}>
        <Field
          label={t("intune.registration.groupTag")}
          hint={
            tagBad ? (
              <span className="text-danger">{t("intune.registration.groupTagInvalid")}</span>
            ) : rule && tag === rule.groupTag ? (
              t("intune.registration.dialog.tagFromRule", { group: group?.groupName })
            ) : (
              t("intune.registration.groupTagHint")
            )
          }
        >
          {(id) => <Input id={id} value={tag} onChange={(e) => setTag(e.target.value)} maxLength={128} placeholder="Sales" spellCheck={false} autoComplete="off" aria-invalid={tagBad || undefined} />}
        </Field>
        {mode === "register" && (
          <Field
            label={t("intune.registration.assignedUser")}
            hint={userBad ? <span className="text-danger">{t("intune.registration.assignedUserInvalid")}</span> : t("intune.registration.assignedUserHint")}
          >
            {(id) => (
              <Input
                id={id}
                type="email"
                value={user}
                onChange={(e) => setUser(e.target.value)}
                placeholder="naam@bedrijf.nl"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={userBad || undefined}
              />
            )}
          </Field>
        )}
      </div>

      <section aria-labelledby="ap-preview" className="rounded-md border border-line">
        <h3 id="ap-preview" className="border-b border-line px-3.5 py-2.5 text-sm font-medium">
          {t("intune.registration.dialog.preview")}
        </h3>
        <ul className="space-y-2 px-3.5 py-3 text-sm">
          <PreviewRow
            tone="go"
            count={Math.max(0, eligible)}
            label={mode === "register" ? t("intune.registration.dialog.willRegister", { count: Math.max(0, eligible) }) : t("intune.registration.dialog.willExport", { count: Math.max(0, eligible) })}
          />
          {already.length > 0 && <PreviewRow tone="skip" count={already.length} label={t("intune.registration.skip.already_registered")} names={already.map((d) => d.hostname)} />}
          {notWindows.length > 0 && <PreviewRow tone="skip" count={notWindows.length} label={t("intune.registration.skip.not_windows")} names={notWindows.map((d) => d.hostname)} />}
        </ul>
        <p className="flex gap-2 border-t border-line px-3.5 py-2.5 text-xs text-muted">
          <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden />
          {t("intune.registration.dialog.hashNote")}
        </p>
      </section>
    </Modal>
  );
}

function PreviewRow({ tone, count, label, names }: { tone: "go" | "skip"; count: number; label: string; names?: string[] }) {
  return (
    <li className="flex items-start gap-2.5">
      <span className={`mt-0.5 grid h-5 min-w-7 place-items-center rounded-sm px-1 text-xs font-semibold tabular-nums ${tone === "go" ? "bg-primary/10 text-primary" : "bg-surface-muted text-muted"}`}>
        {count}
      </span>
      <span className="min-w-0">
        <span className={tone === "go" ? "font-medium" : ""}>{label}</span>
        {names && names.length > 0 && <span className="block truncate text-xs text-muted">{names.join(", ")}</span>}
      </span>
    </li>
  );
}

// ---- change group tag ----

export function GroupTagDialog({
  target,
  onClose,
  onDone,
}: {
  target: { autopilotId: string; name: string; groupTag: string; assignedUser: string } | null;
  onClose: () => void;
  onDone: (notice: string) => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [tag, setTag] = useState("");
  const [user, setUser] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    setTag(target?.groupTag ?? "");
    setUser(target?.assignedUser ?? "");
    setError(null);
  }, [target]);
  const tagBad = !groupTagValid(tag);
  const userBad = !upnValid(user.trim());
  const save = () => {
    if (!target) return;
    setBusy(true);
    setError(null);
    intuneApi
      .updateAutopilot(target.autopilotId, { groupTag: tag.trim(), ...(user.trim() !== target.assignedUser ? { assignedUser: user.trim() } : {}) })
      .then(() => onDone(t("intune.registration.tagDialog.saved", { name: target.name })))
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open={!!target}
      onClose={onClose}
      title={t("intune.registration.tagDialog.title", { name: target?.name ?? "" })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button loading={busy} disabled={tagBad || userBad} onClick={save}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <Field label={t("intune.registration.groupTag")} hint={tagBad ? <span className="text-danger">{t("intune.registration.groupTagInvalid")}</span> : t("intune.registration.tagDialog.hint")}>
        {(id) => <Input id={id} value={tag} onChange={(e) => setTag(e.target.value)} maxLength={128} spellCheck={false} autoComplete="off" aria-invalid={tagBad || undefined} />}
      </Field>
      <Field
        label={t("intune.registration.assignedUser")}
        hint={userBad ? <span className="text-danger">{t("intune.registration.assignedUserInvalid")}</span> : t("intune.registration.tagDialog.userHint")}
      >
        {(id) => <Input id={id} type="email" value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" spellCheck={false} aria-invalid={userBad || undefined} />}
      </Field>
    </Modal>
  );
}

// ---- remove from Autopilot ----

export function RemoveAutopilotDialog({ target, onClose, onDone }: { target: { autopilotId: string; name: string; serial: string } | null; onClose: () => void; onDone: (notice: string) => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => setError(null), [target]);
  const remove = () => {
    if (!target) return;
    setBusy(true);
    setError(null);
    intuneApi
      .removeAutopilot(target.autopilotId)
      .then(() => onDone(t("intune.registration.remove.done", { name: target.name })))
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open={!!target}
      onClose={onClose}
      title={t("intune.registration.remove.title", { name: target?.name ?? "" })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant="danger" loading={busy} onClick={remove}>
            {t("intune.registration.remove.confirm")}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <p className="text-sm">{t("intune.registration.remove.text", { name: target?.name ?? "", serial: target?.serial || "–" })}</p>
      <p className="text-sm text-muted">{t("intune.registration.remove.enrolledNote")}</p>
    </Modal>
  );
}

/** Small round Autopilot glyph for headers. */
export function AutopilotGlyph() {
  return (
    <span className="grid size-8 shrink-0 place-items-center rounded-md bg-info/10 text-info" aria-hidden>
      <Plane className="size-4" />
    </span>
  );
}
