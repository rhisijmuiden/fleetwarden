import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Eye, EyeOff, KeyRound, Lock, LockOpen, RotateCcw, ShieldQuestion, SlidersHorizontal, TriangleAlert, UserRoundCheck } from "lucide-react";
import { post, put, type BIOSActionName, type BIOSPassword, type BIOSPolicy, type BIOSPolicyMode, type BIOSState } from "../../api";
import { Alert, Badge, Button, CopyField, Field, Input, Modal, formatDate, useErrorText } from "../../components/ui";

export const actionIcons: Record<BIOSActionName, typeof Lock> = {
  lock: Lock,
  rotate: RotateCcw,
  unlock: LockOpen,
  settings: SlidersHorizontal,
  takeover: UserRoundCheck,
};

export const stateTone = { queued: "neutral", running: "primary", completed: "success", failed: "danger", unknown: "warning" } as const;

// passwordRE is what the server and the agent accept.
export const biosPasswordRE = /^[A-Za-z0-9!#$%*+\-.=?@_]{4,32}$/;

export function vendorName(vendor: string): string {
  return ({ dell: "Dell", hp: "HP", lenovo: "Lenovo" } as Record<string, string>)[vendor] ?? vendor;
}

export function BIOSStateBadge({ state }: { state: BIOSState }) {
  const { t } = useTranslation();
  const tone = ({ known: "success", open: "warning", unknown: "danger", unsupported: "neutral", unreported: "neutral" } as const)[state];
  const Icon = state === "known" ? Lock : state === "open" ? LockOpen : state === "unknown" ? ShieldQuestion : null;
  return (
    <Badge tone={tone}>
      <span className="inline-flex items-center gap-1">
        {Icon && <Icon className="size-3" />}
        {t(`bios.state.${state}`)}
      </span>
    </Badge>
  );
}

export function PolicyBadge({ mode }: { mode: BIOSPolicyMode }) {
  const { t } = useTranslation();
  const tone = ({ none: "neutral", unique: "primary", shared: "primary", open: "warning" } as const)[mode];
  return <Badge tone={tone}>{t(`bios.mode.${mode}`)}</Badge>;
}

// passwordDisplay groups a password in fours so it reads aloud well.
function PasswordDigits({ value }: { value: string }) {
  const groups = value.match(/.{1,4}/g) ?? [value];
  return (
    <div className="flex flex-wrap justify-center gap-2 rounded-lg border border-line bg-surface-muted/60 px-4 py-5">
      {groups.map((g, i) => (
        <span key={i} className="rounded-md bg-surface px-2.5 py-1.5 font-mono text-2xl tracking-widest shadow-sm">
          {g}
        </span>
      ))}
    </div>
  );
}

// RevealDialog shows one stored BIOS password after asking for a reason
// (written to the audit log).
export function RevealDialog({ password, onClose, onRotate }: { password: BIOSPassword; onClose: () => void; onRotate?: () => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [reason, setReason] = useState("");
  const [value, setValue] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const reveal = () => {
    setBusy(true);
    setError(null);
    post<{ password: string }>(`/bios/passwords/${password.id}/reveal`, { reason })
      .then((r) => setValue(r.password))
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("bios.reveal.title", { host: password.hostname })}
      footer={
        value ? (
          <>
            {onRotate && password.state === "active" && (
              <Button variant="secondary" icon={<RotateCcw className="size-4" />} onClick={onRotate}>
                {t("bios.actions.rotate")}
              </Button>
            )}
            <Button onClick={onClose}>{t("common.close")}</Button>
          </>
        ) : (
          <>
            <Button variant="secondary" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button icon={<Eye className="size-4" />} loading={busy} onClick={reveal}>
              {t("bios.reveal.show")}
            </Button>
          </>
        )
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <dl className="grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-3">
        <div>
          <dt className="text-xs text-muted">{t("bios.passwords.state")}</dt>
          <dd>
            <PasswordStateBadge state={password.state} />
          </dd>
        </div>
        <div>
          <dt className="text-xs text-muted">{t("bios.passwords.source")}</dt>
          <dd>{t(`bios.source.${password.source}`)}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted">{t("bios.passwords.since")}</dt>
          <dd>{formatDate(password.activatedAt ?? password.createdAt, i18n.language)}</dd>
        </div>
      </dl>
      {password.state === "pending" && <Alert tone="warning">{t("bios.reveal.pendingHint")}</Alert>}
      {password.state === "retired" && <Alert tone="warning">{t("bios.reveal.retiredHint", { when: formatDate(password.retiredAt, i18n.language) })}</Alert>}
      {value ? (
        <div className="space-y-3">
          <PasswordDigits value={value} />
          <CopyField value={value} label={t("bios.reveal.password")} />
          {password.source === "unique" && password.state === "active" && (
            <Alert tone="info" title={t("bios.reveal.afterUseTitle")}>
              {t("bios.reveal.afterUse")}
            </Alert>
          )}
        </div>
      ) : (
        <>
          <Alert tone="info">{t("bios.reveal.auditHint")}</Alert>
          <Field label={t("bios.reveal.reason")} hint={t("bios.reveal.reasonHint")}>
            {(id) => <Input id={id} value={reason} maxLength={300} onChange={(e) => setReason(e.target.value)} autoFocus />}
          </Field>
        </>
      )}
    </Modal>
  );
}

export function PasswordStateBadge({ state }: { state: BIOSPassword["state"] }) {
  const { t } = useTranslation();
  const tone = ({ active: "success", pending: "warning", retired: "neutral", failed: "danger" } as const)[state];
  return <Badge tone={tone}>{t(`bios.passwordState.${state}`)}</Badge>;
}

// ActionDialog confirms a lock, rotate, unlock or takeover and starts it.
export function ActionDialog({
  deviceId,
  host,
  action,
  policy,
  online,
  onClose,
  onDone,
}: {
  deviceId: string;
  host: string;
  action: BIOSActionName;
  policy: BIOSPolicy;
  online: boolean;
  onClose: () => void;
  onDone: (claimed: boolean) => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [password, setPassword] = useState("");
  const [show, setShow] = useState(false);
  const Icon = actionIcons[action];
  const target = policy.mode === "shared" && policy.hasSharedPassword ? "shared" : "unique";
  const valid = action !== "takeover" || biosPasswordRE.test(password);
  const run = () => {
    setBusy(true);
    setError(null);
    post<{ claimed?: boolean }>(`/devices/${deviceId}/bios/actions`, { action, password: action === "takeover" ? password : undefined })
      .then((r) => {
        onDone(!!r?.claimed);
        onClose();
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t(`bios.dialog.${action}.title`, { host })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant={action === "unlock" ? "danger" : "primary"} icon={<Icon className="size-4" />} loading={busy} disabled={!valid} onClick={run}>
            {t(`bios.actions.${action}`)}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <p className="text-sm">{t(`bios.dialog.${action}.text`)}</p>
      {action !== "unlock" && <p className="text-sm text-muted">{t(`bios.dialog.target.${target}`, { group: policy.groupName })}</p>}
      {action === "takeover" && (
        <Field label={t("bios.dialog.takeover.current")} hint={t("bios.dialog.takeover.currentHint")}>
          {(id) => (
            <div className="relative">
              <Input
                id={id}
                type={show ? "text" : "password"}
                autoComplete="off"
                value={password}
                maxLength={32}
                onChange={(e) => setPassword(e.target.value)}
                className="pr-10 font-mono"
                autoFocus
              />
              <button
                type="button"
                onClick={() => setShow(!show)}
                className="absolute top-2 right-2.5 text-muted hover:text-fg"
                aria-label={t(show ? "bios.dialog.hide" : "bios.dialog.show")}
              >
                {show ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
              </button>
            </div>
          )}
        </Field>
      )}
      {action === "unlock" && policy.mode !== "none" && policy.mode !== "open" && (
        <p className="flex gap-2 text-sm">
          <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" />
          {t("bios.dialog.unlock.policyWarning", { group: policy.groupName })}
        </p>
      )}
      {!online && <Alert tone="info">{t("bios.dialog.offline")}</Alert>}
    </Modal>
  );
}

// PolicyDialog edits the password policy of one device group.
export function PolicyDialog({ policy, onClose, onSaved }: { policy: BIOSPolicy; onClose: () => void; onSaved: (p: BIOSPolicy) => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [mode, setMode] = useState<BIOSPolicyMode>(policy.mode);
  const [rotateDays, setRotateDays] = useState(policy.rotateDays);
  const [shared, setShared] = useState("");
  const [show, setShow] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const needShared = mode === "shared" && !policy.hasSharedPassword;
  const sharedBad = shared !== "" && (!biosPasswordRE.test(shared) || shared.length < 8);
  const valid = !sharedBad && (!needShared || shared !== "") && rotateDays >= 0 && rotateDays <= 3650;
  const save = () => {
    setBusy(true);
    setError(null);
    put<BIOSPolicy>(`/bios/policies/${policy.groupId}`, { mode, rotateDays: mode === "unique" ? rotateDays : 0, sharedPassword: mode === "shared" ? shared : "" })
      .then((p) => {
        onSaved(p);
        onClose();
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  const modes: BIOSPolicyMode[] = ["none", "unique", "shared", "open"];
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("bios.policy.title", { group: policy.groupName })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button icon={<KeyRound className="size-4" />} loading={busy} disabled={!valid} onClick={save}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label={t("bios.policy.mode")}>
        {modes.map((m) => (
          <button
            key={m}
            type="button"
            role="radio"
            aria-checked={mode === m}
            onClick={() => setMode(m)}
            className={`rounded-lg border p-3 text-left transition-colors ${mode === m ? "border-primary bg-primary/5 ring-1 ring-primary" : "border-line hover:border-primary/50"}`}
          >
            <div className="text-sm font-medium">{t(`bios.mode.${m}`)}</div>
            <div className="mt-1 text-xs text-muted">{t(`bios.policy.${m}ModeHint`)}</div>
          </button>
        ))}
      </div>
      {mode === "unique" && (
        <Field label={t("bios.policy.rotateDays")} hint={t("bios.policy.rotateDaysHint")}>
          {(id) => (
            <Input id={id} type="number" min={0} max={3650} value={rotateDays} onChange={(e) => setRotateDays(Math.max(0, Number(e.target.value) || 0))} className="w-32" />
          )}
        </Field>
      )}
      {mode === "shared" && (
        <Field
          label={policy.hasSharedPassword ? t("bios.policy.newShared") : t("bios.policy.shared")}
          hint={sharedBad ? t("bios.policy.sharedInvalid") : policy.hasSharedPassword ? t("bios.policy.newSharedHint") : t("bios.policy.sharedHint")}
        >
          {(id) => (
            <div className="relative">
              <Input
                id={id}
                type={show ? "text" : "password"}
                autoComplete="new-password"
                value={shared}
                maxLength={32}
                onChange={(e) => setShared(e.target.value)}
                className={`pr-10 font-mono ${sharedBad ? "border-danger" : ""}`}
              />
              <button
                type="button"
                onClick={() => setShow(!show)}
                className="absolute top-2 right-2.5 text-muted hover:text-fg"
                aria-label={t(show ? "bios.dialog.hide" : "bios.dialog.show")}
              >
                {show ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
              </button>
            </div>
          )}
        </Field>
      )}
      {(mode === "unique" || mode === "shared") && <Alert tone="info">{t("bios.policy.lenovoNote")}</Alert>}
      {mode === "open" && <Alert tone="warning">{t("bios.policy.openWarning")}</Alert>}
    </Modal>
  );
}
