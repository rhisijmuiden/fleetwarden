import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type Ref } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import {
  ArrowUpCircle,
  Bug,
  ChevronDown,
  ExternalLink,
  Flame,
  Loader2,
  Package,
  Power,
  RefreshCw,
  Search,
  ServerOff,
  ShieldAlert,
  ShieldCheck,
  Wrench,
} from "lucide-react";
import {
  get,
  getText,
  post,
  put,
  type ApplianceCVE,
  type ApplianceCVEList,
  type ApplianceMode,
  type ApplianceStatus,
  type ApplianceView,
  type VulnSeverity,
} from "../../api";
import { Alert, Badge, Button, Card, Field, Input, Modal, PageHeader, Spinner, Switch, formatDate, useErrorText } from "../../components/ui";
import { KEVBadge, SeverityBadge } from "../vulnerabilities/util";

const runningStates = ["checking", "upgrading", "rebooting"];
const stateTone = { checking: "primary", upgrading: "primary", rebooting: "warning", completed: "success", failed: "danger" } as const;
const CVE_PAGE = 25;
const UPDATES_PREVIEW = 12;
const POLL_MS = 3000;

type Msg = { tone: "success" | "danger" | "warning" | "info"; text: string };
type Confirm = { kind: "upgrade"; mode: ApplianceMode } | { kind: "reboot" } | null;

// The label of a run: "Check", "Security updates", "Update everything", "Restart".
// Stable per language, so memoized children are not re-rendered for it.
function useRunLabel() {
  const { t } = useTranslation();
  return useCallback(
    (s: Pick<ApplianceStatus, "action" | "mode">) => (s.action === "upgrade" ? t(`appliance.run.upgrade_${s.mode === "security" ? "security" : "all"}`) : t(`appliance.run.${s.action}`)),
    [t],
  );
}

function validDate(iso: string | null | undefined) {
  return !!iso && !iso.startsWith("0001");
}

// Admin > Appliance: updates and known CVEs of the Debian system the
// FleetWarden server runs on. The root helper runs apt; this page asks for a
// run and follows its progress.
export function Appliance() {
  const { t, i18n } = useTranslation();
  const lang = i18n.language;
  const errorText = useErrorText();
  const runLabel = useRunLabel();
  const [data, setData] = useState<ApplianceView | null>(null);
  const [msg, setMsg] = useState<Msg | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<Confirm>(null);
  const [lost, setLost] = useState(false); // server not answering (restart)
  const [cveReload, setCveReload] = useState(0);
  const wasActive = useRef(false);
  // The last view as JSON: a poll that brings nothing new keeps the old
  // object, so the page and its tables do not render again.
  const lastJSON = useRef("");
  const show = useCallback((next: ApplianceView) => {
    const raw = JSON.stringify(next);
    if (raw === lastJSON.current) return;
    lastJSON.current = raw;
    setData(next);
  }, []);

  useEffect(() => {
    get<ApplianceView>("/appliance")
      .then(show)
      .catch((e) => setMsg({ tone: "danger", text: errorText(e) }));
  }, [show]);

  const active = !!data && (data.running || data.pending);
  // While a run is queued or running, poll every 3 s; otherwise not at all.
  // The next poll is planned when the previous one answered, so a slow
  // server never has requests piling up or answering out of order. A
  // reboot takes the server away for a while: keep polling and say so.
  useEffect(() => {
    if (!active) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const ctrl = new AbortController();
    const poll = () => {
      get<ApplianceView>("/appliance", ctrl.signal)
        .then((next) => {
          if (stopped) return;
          setLost(false);
          show(next);
        })
        .catch(() => {
          if (!stopped) setLost(true);
        })
        .finally(() => {
          if (!stopped) timer = setTimeout(poll, POLL_MS);
        });
    };
    timer = setTimeout(poll, POLL_MS);
    return () => {
      stopped = true;
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [active, show]);

  // When a run ends, say how it went and refresh the CVE list.
  useEffect(() => {
    if (!data) return;
    if (wasActive.current && !active) {
      const s = data.status;
      if (s.state === "failed") setMsg({ tone: "danger", text: t("appliance.result.failed", { run: runLabel(s), message: statusMessage(s.message) }) });
      else if (s.action === "upgrade") setMsg({ tone: "success", text: t("appliance.result.upgraded", { count: s.upgraded }) });
      else if (s.action === "check") setMsg({ tone: "success", text: t("appliance.result.checked") });
      setCveReload((n) => n + 1);
    }
    wasActive.current = active;
  }, [data, active]);

  const statusMessage = useCallback((m: string) => (m ? t(`appliance.messages.${m}`, { defaultValue: m }) : ""), [t]);

  const run = async (key: string, fn: () => Promise<ApplianceView>, ok?: string) => {
    setBusy(key);
    setMsg(null);
    try {
      const d = await fn();
      show(d);
      if (ok) setMsg({ tone: "success", text: ok });
    } catch (e) {
      setMsg({ tone: "danger", text: errorText(e) });
    } finally {
      setBusy(null);
    }
  };

  if (!data) return msg ? <Alert tone="danger">{msg.text}</Alert> : <Spinner />;

  if (!data.supported) {
    return (
      <div className="space-y-6">
        <PageHeader title={t("appliance.title")} description={t("appliance.subtitle")} />
        <Card>
          <div className="mx-auto flex max-w-xl flex-col items-center gap-3 py-10 text-center">
            <span className="grid size-12 place-items-center rounded-full bg-surface-muted text-muted">
              <ServerOff className="size-6" />
            </span>
            <h2 className="text-base font-semibold">{t(`appliance.unsupported.${data.unsupportedReason || "not_debian"}.title`)}</h2>
            <p className="text-sm text-muted">{t(`appliance.unsupported.${data.unsupportedReason || "not_debian"}.body`)}</p>
            {data.os?.name && <p className="text-xs text-muted">{t("appliance.unsupported.detected", { os: data.os.name })}</p>}
          </div>
        </Card>
      </div>
    );
  }

  const st = data.state;
  const sm = data.summary;
  const container = data.os.container || !!st?.container;
  const rebootRequired = !!st?.rebootRequired;
  const disabledHint = active ? t("appliance.busyHint") : undefined;

  const doUpgrade = (mode: ApplianceMode) => run(`upgrade-${mode}`, () => post<ApplianceView>("/appliance/upgrade", { mode }));
  const doReboot = () => run("reboot", () => post<ApplianceView>("/appliance/reboot"));
  const doCheck = () => run("check", () => post<ApplianceView>("/appliance/check"));

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("appliance.title")}
        description={t("appliance.subtitle")}
        actions={
          <>
            <Button variant="secondary" icon={<RefreshCw className="size-4" />} loading={busy === "check"} disabled={active} title={disabledHint} onClick={doCheck}>
              {t("appliance.actions.check")}
            </Button>
            <Button variant="secondary" icon={<ArrowUpCircle className="size-4" />} loading={busy === "upgrade-all"} disabled={active || sm.upgradable === 0} title={disabledHint} onClick={() => setConfirm({ kind: "upgrade", mode: "all" })}>
              {t("appliance.actions.upgradeAll")}
            </Button>
            <Button icon={<ShieldCheck className="size-4" />} loading={busy === "upgrade-security"} disabled={active || sm.security === 0} title={disabledHint} onClick={() => setConfirm({ kind: "upgrade", mode: "security" })}>
              {t("appliance.actions.upgradeSecurity")}
            </Button>
          </>
        }
      />

      <div aria-live="polite" className="space-y-3 empty:hidden">
        {msg && <Alert tone={msg.tone}>{msg.text}</Alert>}
      </div>

      {active && <RunProgress data={data} lost={lost} />}

      {!active && rebootRequired && (
        <Alert tone="warning" title={t("appliance.reboot.requiredTitle")}>
          <div className="space-y-2">
            <p>
              {container ? t("appliance.reboot.container") : t("appliance.reboot.requiredBody")}
              {st && st.rebootPackages.length > 0 && <> {t("appliance.reboot.packages", { packages: st.rebootPackages.join(", ") })}</>}
            </p>
            {!container && (
              <Button size="sm" variant="danger" icon={<Power className="size-4" />} loading={busy === "reboot"} onClick={() => setConfirm({ kind: "reboot" })}>
                {t("appliance.actions.reboot")}
              </Button>
            )}
          </div>
        </Alert>
      )}

      {st?.error && <Alert tone="danger" title={t("appliance.checkError")}>{statusMessage(st.error)}</Alert>}

      <Overview data={data} />

      {!data.cveSourceSyncedAt && (
        <Alert tone="info" title={t("appliance.cveSource.neverTitle")}>
          {t("appliance.cveSource.neverBody")}{" "}
          <Link to="/vulnerabilities?tab=sources" className="font-medium text-primary underline-offset-2 hover:underline">
            {t("appliance.cveSource.link")}
          </Link>
        </Alert>
      )}

      <div className="grid grid-cols-1 gap-6 xl:grid-cols-3">
        <UpdatesCard data={data} className="min-w-0 xl:col-span-2" />
        <SettingsCard data={data} container={container} onSaved={show} />
      </div>

      <CveCard reload={cveReload} synced={data.cveSourceSyncedAt} />

      <HistoryCard history={data.history} runLabel={runLabel} statusMessage={statusMessage} lang={lang} />

      <Modal
        open={confirm !== null}
        onClose={() => setConfirm(null)}
        title={confirm?.kind === "reboot" ? t("appliance.confirm.rebootTitle") : confirm?.mode === "security" ? t("appliance.confirm.securityTitle", { count: sm.security }) : t("appliance.confirm.allTitle", { count: sm.upgradable })}
        footer={
          <>
            <Button variant="secondary" onClick={() => setConfirm(null)}>
              {t("common.cancel")}
            </Button>
            {confirm?.kind === "reboot" ? (
              <Button
                variant="danger"
                icon={<Power className="size-4" />}
                onClick={() => {
                  setConfirm(null);
                  void doReboot();
                }}
              >
                {t("appliance.actions.rebootNow")}
              </Button>
            ) : (
              <Button
                icon={<ArrowUpCircle className="size-4" />}
                onClick={() => {
                  const mode = confirm?.kind === "upgrade" ? confirm.mode : "security";
                  setConfirm(null);
                  void doUpgrade(mode);
                }}
              >
                {t("appliance.actions.install")}
              </Button>
            )}
          </>
        }
      >
        <p className="text-sm">{confirm?.kind === "reboot" ? t("appliance.confirm.rebootBody") : t("appliance.confirm.upgradeBody")}</p>
        {confirm?.kind === "upgrade" && confirm.mode === "all" && <p className="text-sm text-muted">{t("appliance.confirm.allNote")}</p>}
      </Modal>
    </div>
  );
}

// Status headline, OS facts and the summary tiles.
const Overview = memo(function Overview({ data }: { data: ApplianceView }) {
  const { t, i18n } = useTranslation();
  const sm = data.summary;
  const st = data.state;
  const posture: { tone: "success" | "warning" | "danger"; icon: ReactNode; title: string } =
    sm.kev > 0
      ? { tone: "danger", icon: <ShieldAlert className="size-6" />, title: t("appliance.posture.kev", { count: sm.kev }) }
      : sm.security > 0
        ? { tone: "warning", icon: <ShieldAlert className="size-6" />, title: t("appliance.posture.security", { count: sm.security }) }
        : sm.upgradable > 0
          ? { tone: "success", icon: <ShieldCheck className="size-6" />, title: t("appliance.posture.updates", { count: sm.upgradable }) }
          : { tone: "success", icon: <ShieldCheck className="size-6" />, title: t("appliance.posture.ok") };
  const ring = { success: "bg-success/10 text-success", warning: "bg-warning/10 text-warning", danger: "bg-danger/10 text-danger" }[posture.tone];
  const virt = data.os.virtualization && data.os.virtualization !== "none" ? data.os.virtualization : t("appliance.os.bareMetal");
  const facts: [string, ReactNode][] = [
    [t("appliance.os.system"), data.os.name || "–"],
    [t("appliance.os.kernel"), <span className="font-mono text-xs">{data.os.kernel || "–"}</span>],
    [
      t("appliance.os.platform"),
      <span className="inline-flex flex-wrap items-center gap-1.5">
        {virt}
        {data.os.container && <Badge tone="neutral">{t("appliance.os.container")}</Badge>}
      </span>,
    ],
    [t("appliance.os.packages"), <span className="tabular-nums">{data.packages.toLocaleString(i18n.language)}</span>],
  ];
  const tiles = [
    { key: "upgradable", value: sm.upgradable, icon: Package, tone: sm.upgradable ? "text-primary" : "text-muted" },
    { key: "security", value: sm.security, icon: ShieldAlert, tone: sm.security ? "text-warning" : "text-muted" },
    { key: "cves", value: sm.cves, icon: Bug, tone: sm.cves ? "text-fg" : "text-muted", sub: sm.critical || sm.high ? t("appliance.tiles.cvesSub", { critical: sm.critical, high: sm.high }) : undefined },
    { key: "cvesFixable", value: sm.cvesFixable, icon: Wrench, tone: sm.cvesFixable ? "text-success" : "text-muted" },
    { key: "kev", value: sm.kev, icon: Flame, tone: sm.kev ? "text-danger" : "text-muted" },
  ];
  return (
    <Card>
      <div className="space-y-5">
        <div className="flex flex-col gap-5 lg:flex-row lg:items-start lg:justify-between">
          <div className="flex items-start gap-4">
            <span className={`grid size-12 shrink-0 place-items-center rounded-full ${ring}`}>{posture.icon}</span>
            <div className="min-w-0">
              <h2 className="text-lg font-semibold tracking-tight">{posture.title}</h2>
              <p className="mt-0.5 text-sm text-muted">
                {validDate(st?.checkedAt) ? t("appliance.lastCheck", { date: formatDate(st!.checkedAt, i18n.language) }) : t("appliance.neverChecked")}
              </p>
            </div>
          </div>
          <dl className="grid grid-cols-[auto_1fr] gap-x-5 gap-y-1.5 text-sm lg:max-w-md">
            {facts.map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="text-muted">{k}</dt>
                <dd className="min-w-0 font-medium break-words">{v}</dd>
              </div>
            ))}
          </dl>
        </div>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-5">
          {tiles.map(({ key, value, icon: Icon, tone, sub }) => (
            <div key={key} className="flex items-center gap-3 rounded-lg border border-line px-4 py-3">
              <Icon className={`size-5 shrink-0 ${tone}`} aria-hidden />
              <div className="min-w-0">
                <div className="text-xl font-semibold tabular-nums">{value}</div>
                <div className="text-xs text-muted">{t(`appliance.tiles.${key}`)}</div>
                {sub && <div className="text-xs text-muted">{sub}</div>}
              </div>
            </div>
          ))}
        </div>
      </div>
    </Card>
  );
});

// Live progress of the queued or running run, with the apt output.
function RunProgress({ data, lost }: { data: ApplianceView; lost: boolean }) {
  const { t, i18n } = useTranslation();
  const runLabel = useRunLabel();
  const s = data.status;
  const queued = data.pending && !runningStates.includes(s.state);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);
  const started = validDate(s.startedAt) ? new Date(s.startedAt).getTime() : null;
  const elapsed = started && !queued ? Math.max(0, Math.round((now - started) / 1000)) : null;
  const elapsedText = elapsed == null ? "" : elapsed < 60 ? t("appliance.progress.seconds", { count: elapsed }) : t("appliance.progress.minutes", { count: Math.floor(elapsed / 60) });

  // Steps of the run; an upgrade checks first, then installs.
  const steps = queued ? [] : s.action === "upgrade" ? ["checking", "upgrading"] : s.action === "reboot" ? ["rebooting"] : ["checking"];
  const current = steps.indexOf(s.state);

  return (
    <section aria-live="polite" className="rounded-lg border border-primary/30 bg-primary/5 px-5 py-4">
      <div className="flex flex-wrap items-start gap-3">
        <Loader2 className="mt-0.5 size-5 shrink-0 animate-spin text-primary" aria-hidden />
        <div className="min-w-0 flex-1 space-y-1">
          <p className="font-medium">{queued ? t("appliance.progress.queued") : t("appliance.progress.running", { run: runLabel(s) })}</p>
          <p className="text-sm text-muted">
            {queued
              ? t("appliance.progress.queuedHint")
              : t("appliance.progress.meta", { by: s.requestedBy === "system" ? t("appliance.bySystem") : s.requestedBy || "–", when: formatDate(s.startedAt, i18n.language) }) + (elapsedText ? ` (${elapsedText})` : "")}
          </p>
        </div>
      </div>
      {steps.length > 1 && (
        <ol className="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-sm" aria-label={t("appliance.progress.steps")}>
          {steps.map((step, i) => {
            const done = i < current;
            const here = i === current;
            return (
              <li key={step} className="flex items-center gap-2" aria-current={here ? "step" : undefined}>
                <span
                  className={`grid size-6 place-items-center rounded-full text-xs font-semibold tabular-nums ${done ? "bg-success text-white" : here ? "bg-primary text-primary-contrast" : "bg-line text-muted"}`}
                  aria-hidden
                >
                  {i + 1}
                </span>
                <span className={here ? "font-medium" : "text-muted"}>
                  {t(`appliance.steps.${step}`)}
                  {done && <span className="sr-only"> ({t("appliance.progress.done")})</span>}
                </span>
              </li>
            );
          })}
        </ol>
      )}
      {s.state === "rebooting" && <p className="mt-3 text-sm">{t("appliance.progress.rebooting")}</p>}
      {lost && <p className="mt-3 text-sm text-warning">{t("appliance.progress.lost")}</p>}
      {!queued && s.id && s.state !== "rebooting" && <LiveLog id={s.id} />}
    </section>
  );
}

function LiveLog({ id }: { id: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  const ref = useRef<HTMLPreElement>(null);
  // Like the page's poll: the next read is planned when the last one
  // answered (the log can be 2 MiB), and stops when the block closes.
  useEffect(() => {
    if (!open) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const ctrl = new AbortController();
    const fetchLog = () =>
      getText(`/appliance/logs/${encodeURIComponent(id)}`, ctrl.signal)
        .then((next) => {
          if (!stopped) setText(next);
        })
        .catch(() => undefined)
        .finally(() => {
          if (!stopped) timer = setTimeout(fetchLog, POLL_MS);
        });
    fetchLog();
    return () => {
      stopped = true;
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [open, id]);
  useEffect(() => {
    if (ref.current) ref.current.scrollTop = ref.current.scrollHeight;
  }, [text]);
  return (
    <div className="mt-3">
      <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} className="inline-flex items-center gap-1 rounded-sm text-sm font-medium text-primary outline-none focus-visible:ring-2 focus-visible:ring-primary">
        <ChevronDown className={`size-4 transition-transform ${open ? "rotate-180" : ""}`} aria-hidden />
        {open ? t("appliance.log.hideLive") : t("appliance.log.showLive")}
      </button>
      {open && <LogBlock ref={ref} text={text} />}
    </div>
  );
}

function LogBlock({ text, ref, loading }: { text: string; ref?: Ref<HTMLPreElement>; loading?: boolean }) {
  const { t } = useTranslation();
  return (
    <pre ref={ref} tabIndex={0} aria-label={t("appliance.log.label")} className="mt-2 max-h-80 overflow-auto rounded-md border border-line bg-surface-muted p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all text-fg/90 outline-none focus-visible:ring-2 focus-visible:ring-primary">
      {loading ? t("common.loading") : text || t("appliance.log.empty")}
    </pre>
  );
}

// Available package updates; security updates first.
const UpdatesCard = memo(function UpdatesCard({ data, className }: { data: ApplianceView; className?: string }) {
  const { t } = useTranslation();
  const [all, setAll] = useState(false);
  const upgradable = data.state?.upgradable;
  const list = useMemo(() => [...(upgradable ?? [])].sort((a, b) => Number(b.security) - Number(a.security) || a.package.localeCompare(b.package)), [upgradable]);
  const shown = all ? list : list.slice(0, UPDATES_PREVIEW);
  return (
    <Card className={className} title={t("appliance.updates.title")} description={t("appliance.updates.hint")}>
      {!data.state ? (
        <p className="text-sm text-muted">{t("appliance.updates.notChecked")}</p>
      ) : list.length === 0 ? (
        <p className="flex items-center gap-2 text-sm text-muted">
          <ShieldCheck className="size-4 text-success" aria-hidden />
          {t("appliance.updates.none")}
        </p>
      ) : (
        <>
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="border-b border-line text-left text-xs text-muted uppercase">
                <tr>
                  <th className="px-5 py-3 font-medium">{t("appliance.cols.package")}</th>
                  <th className="px-3 py-3 font-medium">{t("appliance.cols.installed")}</th>
                  <th className="px-3 py-3 font-medium">{t("appliance.cols.candidate")}</th>
                  <th className="px-5 py-3 font-medium">{t("appliance.cols.origin")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {shown.map((u) => (
                  <tr key={u.package}>
                    <td className="px-5 py-2.5">
                      <span className="flex flex-wrap items-center gap-2">
                        <span className="font-medium">{u.package}</span>
                        {u.security && <Badge tone="warning">{t("appliance.updates.security")}</Badge>}
                      </span>
                    </td>
                    <td className="px-3 py-2.5 font-mono text-xs whitespace-nowrap text-muted">{u.installed || "–"}</td>
                    <td className="px-3 py-2.5 font-mono text-xs whitespace-nowrap">{u.candidate}</td>
                    <td className="max-w-56 truncate px-5 py-2.5 text-xs text-muted" title={u.origin}>
                      {u.origin}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {list.length > UPDATES_PREVIEW && (
              <div className="border-t border-line px-5 py-3">
                <Button size="sm" variant="ghost" onClick={() => setAll(!all)}>
                  {all ? t("appliance.showLess") : t("appliance.showAll", { count: list.length })}
                </Button>
              </div>
            )}
          </div>
        </>
      )}
    </Card>
  );
});

function SettingsCard({ data, container, onSaved }: { data: ApplianceView; container: boolean; onSaved: (d: ApplianceView) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [form, setForm] = useState(data.settings);
  const [saving, setSaving] = useState(false);
  const [note, setNote] = useState<Msg | null>(null);
  useEffect(() => setForm(data.settings), [data.settings.autoSecurity, data.settings.autoTime, data.settings.autoReboot]);
  const timeOk = /^([01]\d|2[0-3]):[0-5]\d$/.test(form.autoTime);
  const dirty = form.autoSecurity !== data.settings.autoSecurity || form.autoTime !== data.settings.autoTime || form.autoReboot !== data.settings.autoReboot;
  const save = async () => {
    setSaving(true);
    setNote(null);
    try {
      const d = await put<ApplianceView>("/appliance/settings", { autoSecurity: form.autoSecurity, autoTime: form.autoTime, autoReboot: container ? false : form.autoReboot });
      onSaved(d);
      setNote({ tone: "success", text: t("common.saved") });
    } catch (e) {
      setNote({ tone: "danger", text: errorText(e) });
    } finally {
      setSaving(false);
    }
  };
  return (
    <Card className="min-w-0" title={t("appliance.settings.title")} description={t("appliance.settings.hint")}>
      <div className="space-y-4">
        <Switch checked={form.autoSecurity} onChange={(v) => setForm({ ...form, autoSecurity: v })} label={t("appliance.settings.autoSecurity")} description={t("appliance.settings.autoSecurityHint")} />
        <Field label={t("appliance.settings.autoTime")} hint={timeOk ? t("appliance.settings.autoTimeHint") : <span className="text-danger">{t("errors.invalid_time")}</span>}>
          {(id) => (
            <Input id={id} type="time" className="max-w-36" value={form.autoTime} disabled={!form.autoSecurity} aria-invalid={!timeOk} onChange={(e) => setForm({ ...form, autoTime: e.target.value })} />
          )}
        </Field>
        {container ? (
          <p className="rounded-md bg-surface-muted px-3 py-2 text-xs text-muted">{t("appliance.settings.containerNote")}</p>
        ) : (
          <div className={form.autoSecurity ? "" : "pointer-events-none opacity-50"} aria-disabled={!form.autoSecurity}>
            <Switch checked={form.autoReboot} onChange={(v) => setForm({ ...form, autoReboot: v })} label={t("appliance.settings.autoReboot")} description={t("appliance.settings.autoRebootHint")} />
          </div>
        )}
        {validDate(data.settings.lastAutoRun) && <p className="text-xs text-muted">{t("appliance.settings.lastAutoRun", { date: formatDate(data.settings.lastAutoRun, i18n.language) })}</p>}
        {note && <Alert tone={note.tone}>{note.text}</Alert>}
        <Button size="sm" disabled={!dirty || !timeOk} loading={saving} onClick={save}>
          {t("common.save")}
        </Button>
      </div>
    </Card>
  );
}

const severityMap: Record<ApplianceCVE["severity"], VulnSeverity> = { critical: "critical", high: "high", medium: "medium", low: "low", unknown: "none" };

// Known CVEs in the installed packages (Debian security tracker data).
// Memoized: its props are plain values, so polls during a run and messages
// above do not render the table again.
const CveCard = memo(function CveCard({ reload, synced }: { reload: number; synced: string | null }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [q, setQ] = useState("");
  const [query, setQuery] = useState("");
  const [fixable, setFixable] = useState(false);
  const [list, setList] = useState<ApplianceCVEList | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [limit, setLimit] = useState(CVE_PAGE);

  useEffect(() => {
    const id = setTimeout(() => setQuery(q.trim()), 300);
    return () => clearTimeout(id);
  }, [q]);
  useEffect(() => {
    const ctrl = new AbortController();
    const params = new URLSearchParams();
    if (fixable) params.set("fixable", "1");
    if (query) params.set("q", query);
    const qs = params.toString();
    // Aborting the previous request when the search changes keeps an old
    // answer from overwriting a newer one.
    get<ApplianceCVEList>(`/appliance/cves${qs ? `?${qs}` : ""}`, ctrl.signal)
      .then((l) => {
        if (ctrl.signal.aborted) return;
        setList(l);
        setError(null);
        setLimit(CVE_PAGE);
      })
      .catch((e) => {
        if (!ctrl.signal.aborted && e?.name !== "AbortError") setError(errorText(e));
      });
    return () => ctrl.abort();
  }, [query, fixable, reload]);

  const items = list?.items ?? [];
  const shown = items.slice(0, limit);
  return (
    <Card
      title={t("appliance.cves.title")}
      description={synced ? t("appliance.cves.hint", { date: formatDate(synced, i18n.language) }) : t("appliance.cves.hintNever")}
    >
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
          <div className="relative w-full max-w-xs">
            <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" aria-hidden />
            <Input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("appliance.cves.search")} aria-label={t("appliance.cves.search")} className="pl-9" />
          </div>
          <Switch checked={fixable} onChange={setFixable} label={t("appliance.cves.fixableOnly")} />
          {list && (
            <span className="text-xs text-muted sm:ml-auto" aria-live="polite">
              {t("appliance.cves.count", { count: list.total })}
            </span>
          )}
        </div>
        {error && <Alert tone="danger">{error}</Alert>}
        {!list && !error ? (
          <Spinner />
        ) : items.length === 0 ? (
          <p className="py-6 text-center text-sm text-muted">{query || fixable ? t("appliance.cves.noMatch") : synced ? t("appliance.cves.none") : t("appliance.cves.noData")}</p>
        ) : (
          <div className="-mx-5 -mb-5 overflow-x-auto border-t border-line">
            <table className="w-full text-sm">
              <thead className="border-b border-line text-left text-xs text-muted uppercase">
                <tr>
                  <th className="px-5 py-3 font-medium">{t("appliance.cols.cve")}</th>
                  <th className="px-3 py-3 font-medium">{t("appliance.cols.package")}</th>
                  <th className="px-3 py-3 font-medium">{t("appliance.cols.installed")}</th>
                  <th className="px-3 py-3 font-medium">{t("appliance.cols.fixedIn")}</th>
                  <th className="px-5 py-3 font-medium">{t("appliance.cols.severity")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {shown.map((c) => (
                  <tr key={`${c.cve}-${c.package}`} className="align-top">
                    <td className="max-w-md px-5 py-2.5">
                      <a
                        href={`https://security-tracker.debian.org/tracker/${encodeURIComponent(c.cve)}`}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 rounded-sm font-medium whitespace-nowrap text-primary outline-none hover:underline focus-visible:ring-2 focus-visible:ring-primary"
                      >
                        {c.cve}
                        <ExternalLink className="size-3" aria-hidden />
                        <span className="sr-only">{t("appliance.cves.opensTracker")}</span>
                      </a>
                      {c.summary && (
                        <p className="mt-0.5 line-clamp-2 text-xs text-muted" title={c.summary}>
                          {c.summary}
                        </p>
                      )}
                    </td>
                    <td className="px-3 py-2.5">
                      <div className="font-medium">{c.package}</div>
                      {c.sourcePackage && c.sourcePackage !== c.package && <div className="text-xs text-muted">{t("appliance.cves.source", { name: c.sourcePackage })}</div>}
                    </td>
                    <td className="px-3 py-2.5 font-mono text-xs whitespace-nowrap text-muted">{c.installed}</td>
                    <td className="px-3 py-2.5 text-xs whitespace-nowrap">
                      {c.fixAvailable && c.fixedVersion ? <span className="font-mono text-success">{c.fixedVersion}</span> : <span className="text-muted">{t("appliance.cves.noFix")}</span>}
                    </td>
                    <td className="px-5 py-2.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <SeverityBadge severity={severityMap[c.severity] ?? "none"} score={c.cvss || undefined} />
                        {c.kev && <KEVBadge />}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {items.length > limit && (
              <div className="flex flex-wrap items-center gap-3 border-t border-line px-5 py-3">
                <Button size="sm" variant="secondary" onClick={() => setLimit(limit + CVE_PAGE)}>
                  {t("appliance.cves.more", { count: Math.min(CVE_PAGE, items.length - limit) })}
                </Button>
                <span className="text-xs text-muted">{t("appliance.cves.shown", { shown: shown.length, total: items.length })}</span>
              </div>
            )}
            {list && list.total > items.length && items.length <= limit && <p className="border-t border-line px-5 py-3 text-xs text-muted">{t("appliance.cves.capped", { count: items.length, total: list.total })}</p>}
          </div>
        )}
      </div>
    </Card>
  );
});

const HistoryCard = memo(function HistoryCard({
  history,
  runLabel,
  statusMessage,
  lang,
}: {
  history: ApplianceStatus[];
  runLabel: (s: ApplianceStatus) => string;
  statusMessage: (m: string) => string;
  lang: string;
}) {
  const { t } = useTranslation();
  return (
    <Card title={t("appliance.history.title")} description={t("appliance.history.hint")}>
      {history.length === 0 ? (
        <p className="text-sm text-muted">{t("appliance.history.none")}</p>
      ) : (
        <ul className="-mx-5 -my-5 divide-y divide-line">
          {history.map((h) => (
            <HistoryRow key={h.id} h={h} label={runLabel(h)} message={statusMessage(h.message)} lang={lang} />
          ))}
        </ul>
      )}
    </Card>
  );
});

function HistoryRow({ h, label, message, lang }: { h: ApplianceStatus; label: string; message: string; lang: string }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [open, setOpen] = useState(false);
  const [log, setLog] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const toggle = () => {
    const next = !open;
    setOpen(next);
    if (next && log == null) {
      setLoading(true);
      getText(`/appliance/logs/${encodeURIComponent(h.id)}`)
        .then(setLog)
        .catch((e) => setLog(errorText(e)))
        .finally(() => setLoading(false));
    }
  };
  const state = h.state || "completed";
  const logId = `log-${h.id}`;
  return (
    <li className="px-5 py-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium">{label}</span>
            <Badge tone={stateTone[state as keyof typeof stateTone] ?? "neutral"}>{t(`appliance.states.${state}`)}</Badge>
            {h.action === "upgrade" && state === "completed" && <span className="text-xs text-muted">{t("appliance.history.upgraded", { count: h.upgraded })}</span>}
          </div>
          <p className="mt-0.5 text-xs text-muted">
            {t("appliance.history.meta", { when: formatDate(h.startedAt, lang), by: h.requestedBy === "system" ? t("appliance.bySystem") : h.requestedBy || "–" })}
            {message && <span className={state === "failed" ? "text-danger" : ""}> – {message}</span>}
          </p>
        </div>
        {h.action !== "reboot" && (
          <Button size="sm" variant="ghost" aria-expanded={open} aria-controls={logId} icon={<ChevronDown className={`size-4 transition-transform ${open ? "rotate-180" : ""}`} />} onClick={toggle}>
            {open ? t("appliance.log.hide") : t("appliance.log.show")}
          </Button>
        )}
      </div>
      {open && (
        <div id={logId}>
          <LogBlock text={log ?? ""} loading={loading} />
        </div>
      )}
    </li>
  );
}
