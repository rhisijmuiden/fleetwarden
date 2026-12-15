// Administration > Integrations > Microsoft Intune: connection, credential,
// sync interval, permission test and manual sync (contract: docs/intune-contract.md).
import { useEffect, useId, useMemo, useState, type FormEvent, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { useTranslation } from "react-i18next";
import {
  ArrowLeft,
  BadgeCheck,
  Check,
  CheckCircle2,
  CircleDashed,
  CloudUpload,
  Copy,
  Download,
  ExternalLink,
  FileKey2,
  FlaskConical,
  Info,
  KeyRound,
  MinusCircle,
  RefreshCw,
  ShieldCheck,
  XCircle,
} from "lucide-react";
import {
  ApiError,
  intuneApi,
  type AutopilotGroupRule,
  type IntuneAuthMethod,
  type IntuneGeneratedCertificate,
  type IntuneOwnership,
  type IntunePermissionCheck,
  type IntuneSettings,
  type IntuneTestResult,
} from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, CopyField, Field, Input, Modal, PageHeader, Spinner, Switch, formatDate, useErrorText } from "../../components/ui";
import { IntervalInput, formatInterval } from "../../components/IntervalInput";
import { timeAgo } from "../devices/util";
import { intuneConfigured, intuneGuideUrl, intuneState } from "./util";
import { AutopilotGlyph, entraRule, groupTagValid } from "./autopilot";
import { useGroups } from "../../components/GroupScope";
import { OwnershipCard } from "./ownership";

const guid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** The Graph permissions FleetWarden asks for, in the order of the test result. Shown before the first test as a checklist. */
const knownPermissions: IntunePermissionCheck[] = [
  { key: "DeviceManagementManagedDevices.Read.All", granted: null, feature: "import" },
  { key: "DeviceManagementServiceConfig.Read.All", granted: null, feature: "autopilot-read" },
  { key: "DeviceManagementServiceConfig.ReadWrite.All", granted: null, feature: "autopilot-register" },
  { key: "DeviceManagementManagedDevices.PrivilegedOperations.All", granted: null, feature: "actions" },
];
/** Needed for part 1; the others unlock later features. Registration adds autopilot-register while it is on. */
const baseFeatures = ["import", "autopilot-read"];

type Form = {
  enabled: boolean;
  tenantId: string;
  clientId: string;
  authMethod: IntuneAuthMethod;
  syncIntervalMinutes: number;
  clientSecret: string;
  certificatePem: string;
  privateKeyPem: string;
};

const toForm = (s: IntuneSettings): Form => ({
  enabled: s.enabled,
  tenantId: s.tenantId,
  clientId: s.clientId,
  authMethod: s.authMethod || "certificate",
  syncIntervalMinutes: s.syncIntervalMinutes || 15,
  clientSecret: "",
  certificatePem: "",
  privateKeyPem: "",
});

export function IntuneSettingsPage() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const manage = can("intune.manage");
  const [s, setS] = useState<IntuneSettings | null>(null);
  const [form, setForm] = useState<Form | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState<"" | "save" | "test" | "sync" | "cert" | "autopilot" | "enroll">("");
  const [test, setTest] = useState<IntuneTestResult | null>(null);
  const [cert, setCert] = useState<IntuneGeneratedCertificate | null>(null);
  const [confirmCert, setConfirmCert] = useState(false);

  const load = () =>
    intuneApi
      .settings()
      .then((r) => {
        setS(r);
        return r;
      })
      .catch((e) => {
        setError(errorText(e));
        return null;
      });

  useEffect(() => {
    void load().then((r) => r && setForm(toForm(r)));
  }, []);
  // Links such as "#ownership" scroll to their card once the page is there.
  const { hash } = useLocation();
  const ready = !!s;
  useEffect(() => {
    // Scroll only the main area: scrollIntoView would also shift the app shell.
    const el = ready && hash ? document.getElementById(hash.slice(1)) : null;
    const main = document.getElementById("main");
    if (el && main) main.scrollTop += el.getBoundingClientRect().top - main.getBoundingClientRect().top - 24;
  }, [ready, hash]);

  if (!s || !form) return error ? <Alert tone="danger">{error}</Alert> : <Spinner />;

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm({ ...form, [k]: v });
  const dirty =
    JSON.stringify({ ...toForm(s), clientSecret: "", certificatePem: "", privateKeyPem: "" }) !== JSON.stringify({ ...form, clientSecret: "", certificatePem: "", privateKeyPem: "" }) ||
    !!(form.clientSecret || form.certificatePem || form.privateKeyPem);
  const tenantBad = !!form.tenantId && !guid.test(form.tenantId.trim());
  const clientBad = !!form.clientId && !guid.test(form.clientId.trim());
  const configured = intuneConfigured(s);

  const run = async (kind: typeof busy, fn: () => Promise<void>) => {
    setBusy(kind);
    setError(null);
    setNotice(null);
    try {
      await fn();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy("");
    }
  };

  const save = (e: FormEvent) => {
    e.preventDefault();
    void run("save", async () => {
      const r = await intuneApi.saveSettings({
        enabled: form.enabled,
        tenantId: form.tenantId.trim(),
        clientId: form.clientId.trim(),
        authMethod: form.authMethod,
        syncIntervalMinutes: form.syncIntervalMinutes,
        ...(form.clientSecret ? { clientSecret: form.clientSecret } : {}),
        ...(form.certificatePem ? { certificatePem: form.certificatePem } : {}),
        ...(form.privateKeyPem ? { privateKeyPem: form.privateKeyPem } : {}),
      });
      setS(r);
      setForm(toForm(r));
      setNotice(t("common.saved"));
    });
  };

  const generate = () =>
    void run("cert", async () => {
      setConfirmCert(false);
      const c = await intuneApi.generateCertificate();
      setCert(c);
      // Generating does not switch the method; save that with the stored values, so other edits stay in the form.
      const r = await intuneApi.saveSettings({ enabled: s.enabled, tenantId: s.tenantId, clientId: s.clientId, authMethod: "certificate", syncIntervalMinutes: s.syncIntervalMinutes });
      setS({
        ...r,
        certificatePem: r.certificatePem || c.certificatePem,
        certificateSet: true,
        certificateThumbprint: r.certificateThumbprint || c.thumbprint,
        certificateNotAfter: r.certificateNotAfter ?? c.notAfter,
      });
      setForm({ ...form, authMethod: "certificate" });
    });

  // The switch saves at once with the stored values, so unsaved edits in the connection form stay.
  const setAutopilot = (on: boolean) =>
    void run("autopilot", async () => {
      const r = await intuneApi.saveSettings({
        enabled: s.enabled,
        tenantId: s.tenantId,
        clientId: s.clientId,
        authMethod: s.authMethod,
        syncIntervalMinutes: s.syncIntervalMinutes,
        autopilotRegistration: on,
      });
      setS(r);
      setNotice(on ? t("intune.registration.settings.turnedOn") : t("intune.registration.settings.turnedOff"));
    });

  // Part 3: the enrollment and actions switches and the ownership choices save at once, like the Autopilot switch.
  const stored = { enabled: s.enabled, tenantId: s.tenantId, clientId: s.clientId, authMethod: s.authMethod, syncIntervalMinutes: s.syncIntervalMinutes };
  const setFlag = (k: "enrollment" | "actions", on: boolean) =>
    void run("enroll", async () => {
      const r = await intuneApi.saveSettings({ ...stored, [k]: on });
      setS(r);
      setNotice(t(`intune.part3.${k}.${on ? "turnedOn" : "turnedOff"}`));
    });
  // The card shows its own result next to its save button; errors are thrown to it.
  const saveOwnership = async (ownership: IntuneOwnership) => setS(await intuneApi.saveSettings({ ...stored, ownership }));

  const runTest = () =>
    void run("test", async () => {
      try {
        setTest(await intuneApi.test());
      } catch (e) {
        setTest(null);
        if (e instanceof ApiError && e.code === "not_configured") setError(t("intune.testNotConfigured"));
        else throw e;
      }
    });

  const syncNow = () =>
    void run("sync", async () => {
      try {
        await intuneApi.sync();
        setNotice(t("intune.syncStarted"));
        setTimeout(() => void load(), 5000);
      } catch (e) {
        if (e instanceof ApiError && e.code === "sync_running") setNotice(t("intune.syncRunning"));
        else throw e;
      }
    });

  return (
    <div className="space-y-6">
      <Link to="/admin/integrations" className="inline-flex items-center gap-1.5 rounded-sm text-sm text-muted outline-none hover:text-fg focus-visible:ring-2 focus-visible:ring-primary">
        <ArrowLeft className="size-4" /> {t("nav.integrations")}
      </Link>
      <PageHeader
        title={t("intune.settings.title")}
        description={t("intune.settings.subtitle")}
        actions={
          <a
            href={intuneGuideUrl(i18n.language)}
            target="_blank"
            rel="noreferrer"
            className="inline-flex h-9 items-center gap-1.5 rounded-md px-1 text-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
          >
            {t("intune.settings.guide")}
            <ExternalLink className="size-3.5" aria-hidden />
            <span className="sr-only">{t("intune.opensNewTab")}</span>
          </a>
        }
      />

      <StatusPanel s={s} configured={configured} manage={manage} busy={busy} onTest={runTest} onSync={syncNow} />

      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}
      {!manage && <Alert tone="info">{t("intune.settings.readOnly")}</Alert>}

      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_320px]">
        <div className="min-w-0 space-y-6">
          <form onSubmit={save} noValidate>
            <fieldset disabled={!manage} className="min-w-0">
              <Card title={t("intune.settings.connection")} description={t("intune.settings.connectionHint")}>
                <div className="space-y-6">
                  <Switch checked={form.enabled} onChange={(v) => set("enabled", v)} label={t("intune.settings.enable")} description={t("intune.settings.enableHint")} />

                  <div className="grid gap-4 md:grid-cols-2">
                    <Field label={t("intune.settings.tenantId")} hint={tenantBad ? <span className="text-danger">{t("intune.settings.guidInvalid")}</span> : t("intune.settings.tenantIdHint")}>
                      {(id) => (
                        <Input
                          id={id}
                          value={form.tenantId}
                          onChange={(e) => set("tenantId", e.target.value)}
                          placeholder="00000000-0000-0000-0000-000000000000"
                          className="font-mono"
                          spellCheck={false}
                          autoComplete="off"
                          aria-invalid={tenantBad || undefined}
                        />
                      )}
                    </Field>
                    <Field label={t("intune.settings.clientId")} hint={clientBad ? <span className="text-danger">{t("intune.settings.guidInvalid")}</span> : t("intune.settings.clientIdHint")}>
                      {(id) => (
                        <Input
                          id={id}
                          value={form.clientId}
                          onChange={(e) => set("clientId", e.target.value)}
                          placeholder="00000000-0000-0000-0000-000000000000"
                          className="font-mono"
                          spellCheck={false}
                          autoComplete="off"
                          aria-invalid={clientBad || undefined}
                        />
                      )}
                    </Field>
                  </div>

                  <fieldset className="space-y-3">
                    <legend className="mb-2 text-sm font-medium">{t("intune.settings.authMethod")}</legend>
                    <div className="grid gap-3 sm:grid-cols-2">
                      <MethodOption
                        name="intune-auth"
                        value="certificate"
                        checked={form.authMethod === "certificate"}
                        onSelect={() => set("authMethod", "certificate")}
                        icon={<FileKey2 className="size-4" />}
                        title={t("intune.settings.certificate")}
                        hint={t("intune.settings.certificateHint")}
                        badge={<Badge tone="success">{t("intune.settings.recommended")}</Badge>}
                        stored={s.certificateSet}
                      />
                      <MethodOption
                        name="intune-auth"
                        value="secret"
                        checked={form.authMethod === "secret"}
                        onSelect={() => set("authMethod", "secret")}
                        icon={<KeyRound className="size-4" />}
                        title={t("intune.settings.secret")}
                        hint={t("intune.settings.secretHint")}
                        stored={s.clientSecretSet}
                      />
                    </div>

                    <div className="rounded-lg border border-line bg-surface-muted/50 p-4">
                      {form.authMethod === "certificate" ? (
                        <CertificatePanel s={s} form={form} set={set} cert={cert} manage={manage} busy={busy === "cert"} onGenerate={() => (s.certificateSet ? setConfirmCert(true) : generate())} />
                      ) : (
                        <SecretPanel s={s} value={form.clientSecret} onChange={(v) => set("clientSecret", v)} />
                      )}
                    </div>
                  </fieldset>

                  <Field label={t("intune.settings.interval")} hint={t("intune.settings.intervalHint")}>
                    {(id) => <IntervalInput id={id} value={form.syncIntervalMinutes} onChange={(m) => set("syncIntervalMinutes", Math.min(1440, Math.max(5, m)))} />}
                  </Field>

                  {manage && (
                    <div className="flex flex-wrap items-center gap-3 border-t border-line pt-5">
                      <Button type="submit" loading={busy === "save"} disabled={!dirty || tenantBad || clientBad}>
                        {t("common.save")}
                      </Button>
                      {dirty && <span className="text-xs text-muted">{t("intune.settings.unsaved")}</span>}
                    </div>
                  )}
                </div>
              </Card>
            </fieldset>
          </form>

          <AutopilotCard s={s} manage={manage} busy={busy === "autopilot"} onChange={setAutopilot} />
          {s.autopilotRegistration && <GroupRulesCard manage={manage} />}

          <EnrollmentCard s={s} manage={manage && can("intune.actions")} busy={busy === "enroll"} onChange={setFlag} />
          <OwnershipCard s={s} manage={manage} onSave={saveOwnership} />

          <PermissionsCard
            test={test}
            manage={manage}
            busy={busy === "test"}
            disabled={!s.tenantId || !s.clientId}
            onTest={runTest}
            required={[...baseFeatures, ...(s.autopilotRegistration ? ["autopilot-register"] : []), ...(s.actions ? ["actions"] : [])]}
          />
        </div>

        <SetupSteps />
      </div>

      <Modal
        open={confirmCert}
        onClose={() => setConfirmCert(false)}
        title={t("intune.settings.replaceTitle")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setConfirmCert(false)}>
              {t("common.cancel")}
            </Button>
            <Button loading={busy === "cert"} onClick={generate}>
              {t("intune.settings.replaceConfirm")}
            </Button>
          </>
        }
      >
        <p className="text-sm">{t("intune.settings.replaceText")}</p>
      </Modal>
    </div>
  );
}

// ---- status ----

function StatusPanel({ s, configured, manage, busy, onTest, onSync }: { s: IntuneSettings; configured: boolean; manage: boolean; busy: string; onTest: () => void; onSync: () => void }) {
  const { t, i18n } = useTranslation();
  const state = intuneState(s);
  const dot = { off: "bg-line", incomplete: "bg-warning", error: "bg-danger", warning: "bg-warning", waiting: "bg-info", ok: "bg-success" }[state];
  const pct = s.deviceCount > 0 ? Math.round((s.matchedCount / s.deviceCount) * 100) : 0;
  return (
    <section aria-labelledby="intune-status" className="overflow-hidden rounded-lg border border-line bg-surface shadow-card">
      <div className="flex flex-wrap items-center gap-x-8 gap-y-4 px-5 py-4">
        <div className="flex min-w-0 items-center gap-3">
          <span className="relative flex size-3 shrink-0" aria-hidden>
            {state === "ok" && <span className="absolute inset-0 animate-ping rounded-full bg-success/50 motion-reduce:hidden" />}
            <span className={`relative size-3 rounded-full ${dot}`} />
          </span>
          <div className="min-w-0">
            <h2 id="intune-status" className="text-base font-semibold">
              {t(`intune.state.${state}`)}
            </h2>
            <p className="text-xs text-muted">
              {s.lastSync ? t("intune.lastSyncAt", { when: timeAgo(s.lastSync, i18n.language), date: formatDate(s.lastSync, i18n.language) }) : t("intune.neverSynced")}
              {s.enabled && <> · {t("intune.every", { interval: formatInterval(s.syncIntervalMinutes, t) })}</>}
            </p>
          </div>
        </div>

        <div className="min-w-[220px] flex-1 lg:max-w-sm">
          <div className="flex items-baseline justify-between gap-3 text-sm">
            <Link to="/intune" className="rounded-sm outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary" title={t("intune.viewDevices")}>
              <span className="font-semibold tabular-nums">{s.matchedCount}</span> <span className="text-muted">{t("intune.linkedShort", { count: s.deviceCount })}</span>
            </Link>
            <span className="text-xs font-medium text-muted tabular-nums">{pct}%</span>
          </div>
          <div
            className="mt-2 h-1.5 overflow-hidden rounded-full bg-surface-muted"
            role="meter"
            aria-label={t("intune.coverage")}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={pct}
            aria-valuetext={`${pct}%`}
          >
            <div className="h-full rounded-full bg-gradient-brand" style={{ width: `${pct}%` }} />
          </div>
        </div>

        {manage && (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" icon={<FlaskConical className="size-4" />} loading={busy === "test"} disabled={!s.tenantId || !s.clientId} onClick={onTest}>
              {t("intune.test")}
            </Button>
            <Button icon={<RefreshCw className="size-4" />} loading={busy === "sync"} disabled={!configured} onClick={onSync}>
              {t("intune.syncNow")}
            </Button>
          </div>
        )}
      </div>
      {s.lastSyncError && (
        <div className="border-t border-line px-5 py-3">
          <Alert tone={state === "warning" ? "warning" : "danger"} title={state === "warning" ? t("intune.lastSyncWarning") : t("intune.lastSyncFailed")}>
            <span className="font-mono text-xs break-all">{s.lastSyncError}</span>
          </Alert>
        </div>
      )}
    </section>
  );
}

// ---- credential ----

function MethodOption({
  name,
  value,
  checked,
  onSelect,
  icon,
  title,
  hint,
  badge,
  stored,
}: {
  name: string;
  value: string;
  checked: boolean;
  onSelect: () => void;
  icon: ReactNode;
  title: string;
  hint: string;
  badge?: ReactNode;
  stored: boolean;
}) {
  const { t } = useTranslation();
  return (
    <label
      className={`relative flex cursor-pointer gap-3 rounded-lg border p-3.5 transition-colors has-[:disabled]:cursor-default has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary has-[:focus-visible]:ring-offset-2 has-[:focus-visible]:ring-offset-surface ${checked ? "border-primary bg-primary/5" : "border-line bg-surface hover:bg-surface-muted"}`}
    >
      <input type="radio" name={name} value={value} checked={checked} onChange={onSelect} className="sr-only" />
      <span className={`grid size-8 shrink-0 place-items-center rounded-md ${checked ? "bg-primary text-primary-contrast" : "bg-surface-muted text-muted"}`}>{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
          {title}
          {badge}
          {stored && (
            <Badge tone="primary">
              <BadgeCheck className="mr-1 size-3" aria-hidden />
              {t("intune.settings.stored")}
            </Badge>
          )}
        </span>
        <span className="mt-0.5 block text-xs text-muted">{hint}</span>
      </span>
    </label>
  );
}

function SecretPanel({ s, value, onChange }: { s: IntuneSettings; value: string; onChange: (v: string) => void }) {
  const { t } = useTranslation();
  return (
    <Field label={t("intune.settings.clientSecret")} hint={s.clientSecretSet ? t("common.secretKept") : t("intune.settings.clientSecretHint")}>
      {(id) => <Input id={id} type="password" autoComplete="new-password" value={value} onChange={(e) => onChange(e.target.value)} placeholder={s.clientSecretSet ? "••••••••••••" : ""} />}
    </Field>
  );
}

function CertificatePanel({
  s,
  form,
  set,
  cert,
  manage,
  busy,
  onGenerate,
}: {
  s: IntuneSettings;
  form: Form;
  set: <K extends keyof Form>(k: K, v: Form[K]) => void;
  cert: IntuneGeneratedCertificate | null;
  manage: boolean;
  busy: boolean;
  onGenerate: () => void;
}) {
  const { t, i18n } = useTranslation();
  const pemId = useId();
  const keyId = useId();
  const notAfter = s.certificateNotAfter ? new Date(s.certificateNotAfter) : null;
  const daysLeft = notAfter ? Math.floor((notAfter.getTime() - Date.now()) / 86_400_000) : null;
  const pem = cert?.certificatePem || s.certificatePem;
  const download = () => {
    if (!pem) return;
    const url = URL.createObjectURL(new Blob([pem], { type: "application/x-x509-ca-cert" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = "fleetwarden-intune.cer";
    a.click();
    URL.revokeObjectURL(url);
  };

  return (
    <div className="space-y-4">
      {cert && (
        <Alert tone="success" title={t("intune.settings.certGenerated")}>
          {t("intune.settings.certGeneratedText")}
        </Alert>
      )}
      {s.certificateSet ? (
        <>
          <div className="space-y-1.5">
            <p className="text-sm font-medium">{t("intune.settings.thumbprint")}</p>
            <CopyField value={s.certificateThumbprint.toUpperCase()} label={t("intune.settings.thumbprint")} />
            <p className="text-xs text-muted">{t("intune.settings.thumbprintHint")}</p>
          </div>
          <p className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted">{t("intune.settings.validUntil")}</span>
            <span className="font-medium">{formatDate(s.certificateNotAfter, i18n.language)}</span>
            {daysLeft !== null && daysLeft < 30 && (
              <Badge tone={daysLeft < 0 ? "danger" : "warning"}>{daysLeft < 0 ? t("intune.settings.expired") : t("intune.settings.expiresIn", { count: daysLeft })}</Badge>
            )}
          </p>
        </>
      ) : (
        <p className="max-w-prose text-sm text-muted">{t("intune.settings.noCertificate")}</p>
      )}
      {(pem || manage) && (
        <div className="flex flex-wrap gap-2">
          {pem && (
            <Button variant={cert ? "primary" : "secondary"} icon={<Download className="size-4" />} onClick={download}>
              {t("intune.settings.downloadCer")}
            </Button>
          )}
          {manage && (
            <Button variant={pem || s.certificateSet ? "secondary" : "primary"} icon={<ShieldCheck className="size-4" />} loading={busy} onClick={onGenerate}>
              {s.certificateSet ? t("intune.settings.regenerate") : t("intune.settings.generate")}
            </Button>
          )}
        </div>
      )}
      {manage && (
        <details className="group rounded-md text-sm">
          <summary className="cursor-pointer rounded-sm font-medium text-primary outline-none select-none focus-visible:ring-2 focus-visible:ring-primary">
            {t("intune.settings.ownCertificate")}
          </summary>
          <div className="mt-3 space-y-3">
            <p className="text-xs text-muted">{t("intune.settings.ownCertificateHint")}</p>
            <PemArea id={pemId} label={t("intune.settings.certificatePem")} value={form.certificatePem} onChange={(v) => set("certificatePem", v)} placeholder="-----BEGIN CERTIFICATE-----" />
            <PemArea id={keyId} label={t("intune.settings.privateKeyPem")} value={form.privateKeyPem} onChange={(v) => set("privateKeyPem", v)} placeholder="-----BEGIN PRIVATE KEY-----" />
          </div>
        </details>
      )}
    </div>
  );
}

function PemArea({ id, label, value, onChange, placeholder }: { id: string; label: string; value: string; onChange: (v: string) => void; placeholder: string }) {
  return (
    <div className="space-y-1.5">
      <label htmlFor={id} className="block text-sm font-medium">
        {label}
      </label>
      <textarea
        id={id}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        rows={4}
        spellCheck={false}
        autoComplete="off"
        className="w-full rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs text-fg outline-none placeholder:text-muted/70 focus-visible:ring-2 focus-visible:ring-primary"
      />
    </div>
  );
}

// ---- permissions ----

function PermissionsCard({
  test,
  manage,
  busy,
  disabled,
  onTest,
  required,
}: {
  test: IntuneTestResult | null;
  manage: boolean;
  busy: boolean;
  disabled: boolean;
  onTest: () => void;
  required: string[];
}) {
  const { t } = useTranslation();
  const rows = test?.permissions?.length ? test.permissions : knownPermissions;
  return (
    <Card
      title={t("intune.permissions.title")}
      description={t("intune.permissions.subtitle")}
      actions={
        manage && (
          <Button variant="secondary" size="sm" icon={<FlaskConical className="size-4" />} loading={busy} disabled={disabled} onClick={onTest}>
            {t("intune.test")}
          </Button>
        )
      }
    >
      <div className="space-y-4" aria-live="polite">
        {test &&
          (test.ok ? (
            <Alert tone="success">{t("intune.permissions.tokenOk")}</Alert>
          ) : (
            <Alert tone="danger" title={t("intune.permissions.tokenFailed")}>
              {test.error && <span className="font-mono text-xs break-all">{test.error}</span>}
            </Alert>
          ))}
        <ul className="-mx-5 divide-y divide-line border-y border-line">
          {rows.map((p) => (
            <PermissionRow key={p.key} p={p} tested={!!test?.ok} required={required.includes(p.feature)} />
          ))}
        </ul>
        {!test && <p className="text-xs text-muted">{t("intune.permissions.notTestedHint")}</p>}
      </div>
    </Card>
  );
}

function PermissionRow({ p, tested, required }: { p: IntunePermissionCheck; tested: boolean; required: boolean }) {
  const { t } = useTranslation();
  const state = !tested ? "untested" : p.granted === true ? "granted" : p.granted === false ? "missing" : "unknown";
  const icon = {
    granted: <CheckCircle2 className="size-5 text-success" aria-hidden />,
    missing: <XCircle className={`size-5 ${required ? "text-danger" : "text-warning"}`} aria-hidden />,
    unknown: <MinusCircle className="size-5 text-muted" aria-hidden />,
    untested: <CircleDashed className="size-5 text-muted" aria-hidden />,
  }[state];
  const tone = { granted: "success", missing: required ? "danger" : "warning", unknown: "neutral", untested: "neutral" } as const;
  return (
    <li className="flex flex-wrap items-start gap-x-3 gap-y-2 px-5 py-3.5 sm:flex-nowrap">
      <span className="mt-0.5 shrink-0">{icon}</span>
      <div className="min-w-0 flex-1">
        <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
          {t(`intune.features.${p.feature}`, { defaultValue: p.feature })}
          {!required && <span className="text-xs font-normal text-muted">{t("intune.permissions.later")}</span>}
        </p>
        <p className="mt-0.5 font-mono text-xs break-all text-muted">{p.key}</p>
      </div>
      <span className="ml-8 shrink-0 sm:ml-0">
        <Badge tone={tone[state]}>{t(`intune.permissions.${state}`)}</Badge>
      </span>
    </li>
  );
}

// ---- Autopilot registration (part 2) ----

function AutopilotCard({ s, manage, busy, onChange }: { s: IntuneSettings; manage: boolean; busy: boolean; onChange: (on: boolean) => void }) {
  const { t } = useTranslation();
  return (
    <Card
      title={
        <span className="flex items-center gap-3">
          <AutopilotGlyph />
          {t("intune.registration.settings.title")}
        </span>
      }
    >
      <div className="space-y-5">
        <fieldset disabled={!manage || busy} className="min-w-0">
          <Switch checked={s.autopilotRegistration} onChange={onChange} label={t("intune.registration.settings.enable")} description={t("intune.registration.settings.enableHint")} />
        </fieldset>
        <div className="flex gap-3 rounded-lg border border-line bg-surface-muted/50 p-4">
          <ShieldCheck className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />
          <div className="min-w-0 space-y-1.5 text-sm">
            <p className="font-medium">{t("intune.registration.settings.permissionTitle")}</p>
            <p className="font-mono text-xs break-all">DeviceManagementServiceConfig.ReadWrite.All</p>
            <p className="max-w-prose text-xs text-muted">{t("intune.registration.settings.permissionText")}</p>
          </div>
        </div>
        <ul className="grid gap-x-6 gap-y-2 text-sm text-muted sm:grid-cols-3">
          {(["hash", "register", "follow"] as const).map((k) => (
            <li key={k} className="flex gap-2">
              <Check className="mt-0.5 size-4 shrink-0 text-success" aria-hidden />
              {t(`intune.registration.settings.what.${k}`)}
            </li>
          ))}
        </ul>
      </div>
    </Card>
  );
}

// ---- enrollment and remote actions (part 3) ----

function EnrollmentCard({ s, manage, busy, onChange }: { s: IntuneSettings; manage: boolean; busy: boolean; onChange: (k: "enrollment" | "actions", on: boolean) => void }) {
  const { t } = useTranslation();
  return (
    <Card
      title={
        <span className="flex items-center gap-3">
          <span className="grid size-8 shrink-0 place-items-center rounded-md bg-primary/10 text-primary" aria-hidden>
            <CloudUpload className="size-4" />
          </span>
          {t("intune.part3.title")}
        </span>
      }
    >
      <fieldset disabled={!manage || busy} className="min-w-0 divide-y divide-line">
        <legend className="sr-only">{t("intune.part3.title")}</legend>
        <div className="space-y-4 pb-5">
          <Switch checked={!!s.enrollment} onChange={(v) => onChange("enrollment", v)} label={t("intune.part3.enrollment.enable")} description={t("intune.part3.enrollment.enableHint")} />
          <div className="ml-12 flex gap-3 rounded-lg border border-line bg-surface-muted/50 p-4">
            <Info className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />
            <div className="min-w-0 space-y-1.5 text-sm">
              <p className="font-medium">{t("intune.part3.enrollment.needsTitle")}</p>
              <ul className="max-w-prose list-disc space-y-1 pl-4 text-xs text-muted marker:text-line">
                {(["permission", "scope", "licence"] as const).map((k) => (
                  <li key={k}>{t(`intune.part3.enrollment.needs.${k}`)}</li>
                ))}
              </ul>
            </div>
          </div>
        </div>
        <div className="space-y-4 pt-5">
          <Switch checked={!!s.actions} onChange={(v) => onChange("actions", v)} label={t("intune.part3.actions.enable")} description={t("intune.part3.actions.enableHint")} />
          <div className="ml-12 flex gap-3 rounded-lg border border-line bg-surface-muted/50 p-4">
            <ShieldCheck className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />
            <div className="min-w-0 space-y-1.5 text-sm">
              <p className="font-medium">{t("intune.registration.settings.permissionTitle")}</p>
              <p className="font-mono text-xs break-all">DeviceManagementManagedDevices.PrivilegedOperations.All</p>
              <p className="max-w-prose text-xs text-muted">{t("intune.part3.actions.permissionText")}</p>
            </div>
          </div>
        </div>
      </fieldset>
      {!manage && <p className="mt-4 text-xs text-muted">{t("intune.part3.adminOnly")}</p>}
    </Card>
  );
}

function GroupRulesCard({ manage }: { manage: boolean }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const groups = useGroups();
  const [rules, setRules] = useState<AutopilotGroupRule[] | null>(null);
  const [saved, setSaved] = useState<AutopilotGroupRule[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    intuneApi
      .groupRules()
      .then((r) => {
        setRules(r.rules ?? []);
        setSaved(r.rules ?? []);
      })
      .catch((e) => {
        setRules([]);
        setError(errorText(e));
      });
  }, []);

  const rule = (groupId: number) => rules?.find((r) => r.groupId === groupId) ?? { groupId, groupTag: "", autoRegister: false };
  const setRule = (groupId: number, patch: Partial<AutopilotGroupRule>) => {
    if (!rules) return;
    const next = { ...rule(groupId), ...patch };
    setRules([...rules.filter((r) => r.groupId !== groupId), next].sort((a, b) => a.groupId - b.groupId));
    setNotice(null);
  };
  const clean = (list: AutopilotGroupRule[]) => list.map((r) => ({ ...r, groupTag: r.groupTag.trim() })).filter((r) => r.groupTag || r.autoRegister);
  const dirty = JSON.stringify(clean(rules ?? [])) !== JSON.stringify(clean(saved));
  const bad = (rules ?? []).some((r) => !groupTagValid(r.groupTag.trim()));
  const firstTag = useMemo(() => (rules ?? []).find((r) => r.groupTag.trim())?.groupTag.trim() || "Sales", [rules]);

  const save = () => {
    setBusy(true);
    setError(null);
    intuneApi
      .saveGroupRules(clean(rules ?? []))
      .then((r) => {
        setRules(r.rules ?? []);
        setSaved(r.rules ?? []);
        setNotice(t("common.saved"));
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };

  return (
    <Card title={t("intune.registration.rules.title")} description={t("intune.registration.rules.subtitle")}>
      <div className="space-y-5">
        {!rules || !groups ? (
          <Spinner />
        ) : groups.length === 0 ? (
          <p className="text-sm text-muted">{t("intune.registration.rules.noGroups")}</p>
        ) : (
          <div className="-mx-5 -mt-5 overflow-x-auto border-b border-line">
            <table className="w-full min-w-[560px] text-sm">
              <caption className="sr-only">{t("intune.registration.rules.title")}</caption>
              <thead className="border-b border-line text-left text-xs text-muted">
                <tr>
                  <th scope="col" className="py-2.5 pr-3 pl-5 font-medium">
                    {t("intune.registration.rules.group")}
                  </th>
                  <th scope="col" className="px-3 py-2.5 font-medium">
                    {t("intune.registration.groupTag")}
                  </th>
                  <th scope="col" className="px-3 py-2.5 font-medium">
                    {t("intune.registration.rules.auto")}
                  </th>
                  <th scope="col" className="py-2.5 pr-5 pl-3 font-medium">
                    <span className="sr-only">{t("intune.registration.rules.copyRule")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {groups.map((g) => {
                  const r = rule(g.id);
                  const tagBad = !groupTagValid(r.groupTag.trim());
                  return (
                    <tr key={g.id}>
                      <th scope="row" className="max-w-[220px] py-2.5 pr-3 pl-5 text-left font-medium">
                        <span className="block truncate">{g.name}</span>
                      </th>
                      <td className="px-3 py-2.5">
                        <Input
                          value={r.groupTag}
                          onChange={(e) => setRule(g.id, { groupTag: e.target.value })}
                          disabled={!manage}
                          maxLength={128}
                          placeholder={t("intune.registration.rules.noTag")}
                          aria-label={t("intune.registration.rules.tagFor", { group: g.name })}
                          aria-invalid={tagBad || undefined}
                          spellCheck={false}
                          autoComplete="off"
                          className="h-8 max-w-[220px]"
                        />
                      </td>
                      <td className="px-3 py-2.5">
                        <MiniSwitch
                          checked={r.autoRegister}
                          disabled={!manage}
                          onChange={(v) => setRule(g.id, { autoRegister: v })}
                          label={t("intune.registration.rules.autoFor", { group: g.name })}
                        />
                      </td>
                      <td className="py-2.5 pr-5 pl-3 text-right">{r.groupTag.trim() && <CopyRule tag={r.groupTag.trim()} group={g.name} />}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        <p className="text-xs text-muted">{t("intune.registration.rules.autoHint")}</p>
        {error && <Alert tone="danger">{error}</Alert>}
        {notice && <Alert tone="success">{notice}</Alert>}
        {manage && (
          <div className="flex flex-wrap items-center gap-3">
            <Button loading={busy} disabled={!dirty || bad} onClick={save}>
              {t("common.save")}
            </Button>
            {bad && <span className="text-xs text-danger">{t("intune.registration.groupTagInvalid")}</span>}
            {dirty && !bad && <span className="text-xs text-muted">{t("intune.settings.unsaved")}</span>}
          </div>
        )}

        <section aria-labelledby="ap-entra" className="rounded-lg border border-line bg-surface-muted/50 p-4">
          <h3 id="ap-entra" className="text-sm font-medium">
            {t("intune.registration.rules.entraTitle")}
          </h3>
          <p className="mt-1 max-w-prose text-xs text-muted">{t("intune.registration.rules.entraText")}</p>
          <ol className="mt-3 list-decimal space-y-1 pl-5 text-xs text-fg/90 marker:text-muted">
            <li>{t("intune.registration.rules.entraStep1")}</li>
            <li>{t("intune.registration.rules.entraStep2")}</li>
            <li>{t("intune.registration.rules.entraStep3", { tag: firstTag })}</li>
          </ol>
          <div className="mt-3">
            <CopyField value={entraRule(firstTag)} label={t("intune.registration.rules.ruleFor", { tag: firstTag })} />
          </div>
        </section>
      </div>
    </Card>
  );
}

/** A compact switch for table cells, named by aria-label. */
function MiniSwitch({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-5 w-9 shrink-0 rounded-full transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface disabled:cursor-not-allowed disabled:opacity-60 ${checked ? "bg-primary" : "bg-line"}`}
    >
      <span className={`absolute top-0.5 size-4 rounded-full bg-white shadow transition-transform motion-reduce:transition-none ${checked ? "translate-x-4" : "translate-x-0.5"}`} />
    </button>
  );
}

function CopyRule({ tag, group }: { tag: string; group: string }) {
  const { t } = useTranslation();
  const [copied, setCopied] = useState(false);
  const label = t("intune.registration.rules.copyRuleFor", { group });
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      onClick={() =>
        void navigator.clipboard?.writeText(entraRule(tag)).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        })
      }
      className="inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-xs font-medium whitespace-nowrap text-muted outline-none hover:bg-surface-muted hover:text-fg focus-visible:ring-2 focus-visible:ring-primary"
    >
      {copied ? <Check className="size-3.5 text-success" aria-hidden /> : <Copy className="size-3.5" aria-hidden />}
      <span aria-live="polite">{copied ? t("intune.registration.rules.copied") : t("intune.registration.rules.entraRule")}</span>
    </button>
  );
}

// ---- setup steps ----

function SetupSteps() {
  const { t, i18n } = useTranslation();
  const steps = ["register", "permissions", "credential", "ids", "test"] as const;
  return (
    <aside aria-labelledby="intune-steps" className="rounded-lg border border-line bg-surface p-5 shadow-card lg:sticky lg:top-4">
      <h2 id="intune-steps" className="text-base font-semibold">
        {t("intune.steps.title")}
      </h2>
      <ol className="mt-4 space-y-4">
        {steps.map((k, i) => (
          <li key={k} className="relative flex gap-3">
            {i < steps.length - 1 && <span className="absolute top-7 bottom-[-12px] left-[11px] w-px bg-line" aria-hidden />}
            <span className="relative grid size-6 shrink-0 place-items-center rounded-full bg-primary/10 text-xs font-semibold text-primary tabular-nums">{i + 1}</span>
            <div className="min-w-0 pt-0.5">
              <p className="text-sm font-medium">{t(`intune.steps.${k}`)}</p>
              <p className="mt-0.5 text-xs leading-relaxed text-muted">{t(`intune.steps.${k}Text`)}</p>
            </div>
          </li>
        ))}
      </ol>
      <a
        href={intuneGuideUrl(i18n.language)}
        target="_blank"
        rel="noreferrer"
        className="mt-5 inline-flex items-center gap-1.5 rounded-sm text-sm font-medium text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
      >
        {t("intune.steps.readGuide")}
        <ExternalLink className="size-3.5" aria-hidden />
        <span className="sr-only">{t("intune.opensNewTab")}</span>
      </a>
    </aside>
  );
}
