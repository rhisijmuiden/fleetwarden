// Profile migration: copy a user's profile to the server before a Windows PC
// is installed again, and put it back on the new Windows afterwards.
// Contract: docs/dev/osd-migration-contract.md.
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeft, ArrowRight, Ban, CloudOff, FolderSync, HardDriveDownload, KeyRound, Laptop, RefreshCw, RotateCcw, Search, Server, ShieldCheck, Trash2, UserRound, WifiOff } from "lucide-react";
import { ApiError, del, get, post, type Device, type DeviceList } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { useModules } from "../../modules";
import { Alert, Badge, Button, Card, Field, Input, Modal, Select, Spinner, Switch, formatDate } from "../../components/ui";
import { KindIcon, StatusDot } from "../devices/util";
import { Empty, PasswordDialog, TableShell, Th, formatBytes, td, timeAgo, useOsdError, validHostname } from "./util";
import {
  defaultMigrationOptions,
  maxMigrationExcludes,
  migrationBusyStates,
  migrationOpenStates,
  skipKeys,
  validExclude,
  waitReasons,
  type OSDAccountType,
  type OSDMigration,
  type OSDMigrationOptions,
  type OSDMigrationState,
  type OSDProfile,
  type OSDUserProfile,
} from "./types";

const num = (n: number, lang: string) => n.toLocaleString(lang === "nl" ? "nl-NL" : "en-GB");

const stateTone: Record<OSDMigrationState, "neutral" | "primary" | "success" | "warning" | "danger"> = {
  capture_queued: "neutral",
  capturing: "primary",
  captured: "primary",
  capture_failed: "danger",
  restore_queued: "neutral",
  restore_waiting: "warning",
  restoring: "primary",
  restored: "success",
  restore_failed: "danger",
  canceled: "neutral",
  expired: "neutral",
};

export function MigrationStateBadge({ state }: { state: OSDMigrationState }) {
  const { t } = useTranslation();
  const live = state === "capturing" || state === "restoring";
  return (
    <Badge tone={stateTone[state] ?? "neutral"}>
      {live && <span className="mr-1.5 inline-block size-1.5 animate-pulse rounded-full bg-current" aria-hidden />}
      {t(`osd.migrations.states.${state}`, { defaultValue: state })}
    </Badge>
  );
}

/** The waiting reason of a restore: the reason field when the server sends one, else a reason code in message. */
function waitReason(m: OSDMigration): string {
  const r = m.reason || m.message;
  return (waitReasons as readonly string[]).includes(r) ? r : "";
}

/** One plain sentence about where a migration stands. */
function useNote() {
  const { t } = useTranslation();
  return (m: OSDMigration): { text: string; tone: "muted" | "danger" | "warning" } | null => {
    const source = m.sourceHostname || m.hostname;
    const target = m.targetHostname || m.hostname;
    switch (m.state) {
      case "capture_queued":
        return { text: t("osd.migrations.notes.captureQueued", { host: source }), tone: "muted" };
      case "capturing":
        return { text: t("osd.migrations.notes.capturing"), tone: "muted" };
      case "captured":
        return { text: m.deploymentId ? t("osd.migrations.notes.capturedInstalling") : t("osd.migrations.notes.captured", { host: m.hostname || source }), tone: "muted" };
      case "restore_queued":
        return { text: t("osd.migrations.notes.restoreQueued", { host: target }), tone: "muted" };
      case "restore_waiting": {
        const r = waitReason(m);
        if (r) return { text: t(`osd.migrations.reasons.${r}`), tone: "warning" };
        return { text: m.message || t("osd.migrations.notes.restoreWaiting"), tone: "warning" };
      }
      case "restoring":
        return { text: t("osd.migrations.notes.restoring"), tone: "muted" };
      case "restored":
        return { text: t("osd.migrations.notes.restored"), tone: "muted" };
      case "capture_failed":
      case "restore_failed":
        return { text: m.message || t("osd.migrations.notes.failed"), tone: "danger" };
      case "canceled":
        return { text: t("osd.migrations.notes.canceled"), tone: "muted" };
      case "expired":
        return { text: t("osd.migrations.notes.expired"), tone: "muted" };
    }
    return null;
  };
}

type Seg = { fill: number; tone: "primary" | "success" | "danger" | "warning" | "idle" };

function segments(m: OSDMigration): [Seg, Seg] {
  const captureRatio = m.files > 0 ? m.filesDone / m.files : 0;
  const restoreRatio = m.size > 0 ? m.bytesDone / m.size : m.files > 0 ? m.filesDone / m.files : 0;
  const captured: Seg = { fill: 1, tone: "success" };
  const none: Seg = { fill: 0, tone: "idle" };
  switch (m.state) {
    case "capture_queued":
      return [none, none];
    case "capturing":
      return [{ fill: captureRatio, tone: "primary" }, none];
    case "capture_failed":
      return [{ fill: Math.max(captureRatio, 0.04), tone: "danger" }, none];
    case "captured":
    case "restore_queued":
      return [captured, none];
    case "restore_waiting":
      return [captured, { fill: 1, tone: "warning" }];
    case "restoring":
      return [captured, { fill: restoreRatio, tone: "primary" }];
    case "restore_failed":
      return [captured, { fill: Math.max(restoreRatio, 0.04), tone: "danger" }];
    case "restored":
      return [captured, { fill: 1, tone: "success" }];
    default:
      return [m.capturedAt ? { fill: 1, tone: "idle" } : none, m.restoredAt ? { fill: 1, tone: "idle" } : none];
  }
}

const segCls: Record<Seg["tone"], string> = {
  primary: "bg-primary",
  success: "bg-success",
  danger: "bg-danger",
  warning: "bg-warning/50",
  idle: "bg-muted/40",
};

/**
 * The way a profile travels: old Windows -> server -> new Windows, with the
 * capture and the restore as the two legs.
 */
function MigrationTrack({ m }: { m: OSDMigration }) {
  const { t, i18n } = useTranslation();
  const [a, b] = segments(m);
  const lang = i18n.language;
  const source = m.sourceHostname || m.hostname || "–";
  const target = m.targetHostname || m.hostname || "–";
  const node = (done: boolean, active: boolean, failed: boolean, icon: ReactNode, label: string) => (
    <span
      className={`grid size-7 shrink-0 place-items-center rounded-full border ${failed ? "border-danger/40 bg-danger/10 text-danger" : done ? "border-success/40 bg-success/10 text-success" : active ? "border-primary/40 bg-primary/10 text-primary" : "border-line bg-surface-muted text-muted"}`}
      title={label}
    >
      {icon}
    </span>
  );
  const leg = (s: Seg, label: string) => (
    <div
      className="h-1.5 min-w-10 flex-1 overflow-hidden rounded-full bg-surface-muted"
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(s.fill * 100)}
      aria-label={label}
    >
      <div className={`h-full ${segCls[s.tone]} transition-[width] duration-700`} style={{ width: `${Math.round(Math.min(1, Math.max(0, s.fill)) * 100)}%` }} />
    </div>
  );
  const capturing = m.state === "capturing";
  const restoring = m.state === "restoring";
  let caption: string;
  if (capturing) {
    caption =
      m.files > 0
        ? t("osd.migrations.progress.capturing", { bytes: formatBytes(m.size, lang), done: num(m.filesDone, lang), total: num(m.files, lang) })
        : t("osd.migrations.progress.scanning", { bytes: formatBytes(m.size, lang) });
  } else if (restoring) {
    caption =
      m.size > 0
        ? t("osd.migrations.progress.restoring", { done: formatBytes(m.bytesDone, lang), total: formatBytes(m.size, lang), files: num(m.filesDone, lang) })
        : t("osd.migrations.progress.restoringFiles", { files: num(m.filesDone, lang) });
  } else if (m.size > 0) {
    caption = t("osd.migrations.progress.total", { bytes: formatBytes(m.size, lang), files: num(m.files, lang) });
  } else {
    caption = "";
  }
  const pct = capturing && m.files > 0 ? Math.round((m.filesDone / m.files) * 100) : restoring && m.size > 0 ? Math.round((m.bytesDone / m.size) * 100) : null;
  return (
    <div className="min-w-64 space-y-1.5">
      <div className="flex items-center gap-1.5">
        {node(a.fill >= 1 && a.tone !== "danger", capturing, m.state === "capture_failed", <Laptop className="size-3.5" />, t("osd.migrations.track.source"))}
        {leg(a, t("osd.migrations.track.capture"))}
        {node(b.fill >= 1 && (b.tone === "success" || b.tone === "idle"), a.tone === "success" && m.state !== "restored", false, <Server className="size-3.5" />, t("osd.migrations.track.server"))}
        {leg(b, t("osd.migrations.track.restore"))}
        {node(m.state === "restored", restoring || m.state === "restore_waiting", m.state === "restore_failed", <Laptop className="size-3.5" />, t("osd.migrations.track.target"))}
      </div>
      <div className="flex items-baseline justify-between gap-3 text-xs">
        <span className="truncate font-medium" title={source}>
          {source}
        </span>
        <span className={`truncate text-right ${m.targetDeviceId ? "font-medium" : "text-muted"}`} title={m.targetDeviceId ? target : t("osd.migrations.track.afterInstall")}>
          {target}
        </span>
      </div>
      {caption && (
        <p className="flex justify-between gap-2 text-xs text-muted tabular-nums">
          <span>{caption}</span>
          {pct !== null && <span className="font-medium text-fg">{pct}%</span>}
        </p>
      )}
    </div>
  );
}

function SkippedList({ skipped }: { skipped: OSDMigration["skipped"] }) {
  const { t, i18n } = useTranslation();
  const items = skipKeys.map((k) => [k, skipped?.[k] ?? 0] as const).filter(([, n]) => n > 0);
  if (!items.length) return null;
  return (
    <ul className="mt-1.5 flex flex-wrap gap-1" aria-label={t("osd.migrations.skippedTitle")}>
      {items.map(([k, n]) => (
        <li key={k} className="rounded-sm bg-surface-muted px-1.5 py-0.5 text-[11px] text-muted" title={t(`osd.migrations.skippedHint.${k}`)}>
          {t(`osd.migrations.skipped.${k}`, { count: n, n: num(n, i18n.language) })}
        </li>
      ))}
    </ul>
  );
}

function AccountBadges({ type, admin }: { type: OSDAccountType; admin: boolean }) {
  const { t } = useTranslation();
  return (
    <>
      {type && <Badge>{t(`osd.migrations.accountTypes.${type}`)}</Badge>}
      {admin && (
        <Badge tone="warning">
          <ShieldCheck className="mr-1 size-3" aria-hidden />
          {t("osd.migrations.admin")}
        </Badge>
      )}
    </>
  );
}

export function MigrationsTab() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const note = useNote();
  const [params] = useSearchParams();
  const highlight = Number(params.get("migration")) || 0;
  const [filter, setFilter] = useState<"open" | "all">("open");
  const [list, setList] = useState<OSDMigration[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [restore, setRestore] = useState<OSDMigration | null>(null);
  const [password, setPassword] = useState<OSDMigration | null>(null);
  const deploy = can("osdeploy.deploy");

  const load = useCallback(() => {
    get<{ migrations: OSDMigration[] }>("/osdeploy/migrations")
      .then((r) => {
        setList(r.migrations ?? []);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(() => {
    load();
    const id = setInterval(load, 5000);
    return () => clearInterval(id);
  }, [load]);

  const shown = useMemo(
    () => (list ?? []).filter((m) => filter === "all" || migrationOpenStates.includes(m.state) || m.id === highlight || (m.state === "restored" && !m.purgedAt)),
    [list, filter, highlight],
  );

  const userLabel = (m: OSDMigration) => m.userName || t("osd.migrations.mainUser");
  const act = (m: OSDMigration, kind: "capture" | "cancel" | "delete") => {
    const name = userLabel(m);
    if (kind !== "capture" && !confirm(t(`osd.migrations.confirm.${kind}`, { name }))) return;
    setError(null);
    (kind === "delete" ? del(`/osdeploy/migrations/${m.id}`) : post(`/osdeploy/migrations/${m.id}/${kind}`))
      .then(() => {
        setNotice(t(`osd.migrations.done.${kind}`, { name }));
        load();
      })
      .catch((e) => setError(errorText(e)));
  };

  if (error && !list) return <Alert tone="danger">{error}</Alert>;
  if (!list) return <Spinner />;

  const newButton = deploy && (
    <Button icon={<FolderSync className="size-4" />} onClick={() => setCreating(true)}>
      {t("osd.migrations.new")}
    </Button>
  );

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {error && <Alert tone="danger">{error}</Alert>}
      <Card
        title={t("osd.migrations.title")}
        description={t("osd.migrations.hint")}
        actions={
          <>
            <div className="inline-flex rounded-md border border-line p-0.5" role="radiogroup" aria-label={t("osd.deployments.filter")}>
              {(["open", "all"] as const).map((f) => (
                <button
                  key={f}
                  type="button"
                  role="radio"
                  aria-checked={filter === f}
                  onClick={() => setFilter(f)}
                  className={`h-7 rounded-sm px-3 text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-primary ${filter === f ? "bg-primary text-primary-contrast" : "text-muted hover:text-fg"}`}
                >
                  {t(`osd.migrations.filters.${f}`)}
                </button>
              ))}
            </div>
            {newButton}
          </>
        }
      >
        {shown.length === 0 ? (
          <Empty icon={<FolderSync className="size-5" />} title={filter === "open" && list.length ? t("osd.migrations.emptyOpen") : t("osd.migrations.empty")} action={newButton}>
            {t("osd.migrations.emptyHint")}
          </Empty>
        ) : (
          <TableShell
            minWidth={1040}
            head={
              <>
                <Th>{t("osd.migrations.user")}</Th>
                <Th>{t("osd.migrations.route")}</Th>
                <Th>{t("osd.migrations.state")}</Th>
                <Th>{t("osd.migrations.dates")}</Th>
                <Th className="text-right">
                  <span className="sr-only">{t("common.actions")}</span>
                </Th>
              </>
            }
          >
            {shown.map((m) => {
              const n = note(m);
              const hasData = !!m.capturedAt && !m.purgedAt;
              const canCapture = deploy && (m.state === "capture_failed" || m.state === "canceled") && !!m.sourceDeviceId;
              const canRestore = deploy && hasData && ["captured", "restore_queued", "restore_waiting", "restore_failed", "restored"].includes(m.state);
              const canCancel = deploy && migrationOpenStates.includes(m.state);
              const canDelete = deploy && !migrationBusyStates.includes(m.state);
              return (
                <tr key={m.id} className={m.id === highlight ? "bg-primary/5" : undefined}>
                  <td className={td}>
                    <div className="flex items-start gap-2.5">
                      <span className="grid size-8 shrink-0 place-items-center rounded-full bg-primary/10 text-primary">
                        <UserRound className="size-4" />
                      </span>
                      <div className="min-w-0">
                        <div className={`min-w-40 font-medium [overflow-wrap:anywhere] ${m.userName ? "" : "text-muted italic"}`}>{userLabel(m)}</div>
                        <div className="mt-1 flex flex-wrap gap-1">
                          <AccountBadges type={m.accountType} admin={m.wasAdmin} />
                        </div>
                      </div>
                    </div>
                  </td>
                  <td className={td}>
                    <MigrationTrack m={m} />
                    <SkippedList skipped={m.skipped} />
                  </td>
                  <td className={`${td} max-w-72`}>
                    <MigrationStateBadge state={m.state} />
                    {n && <p className={`mt-1.5 text-xs break-words ${n.tone === "danger" ? "text-danger" : n.tone === "warning" ? "text-fg" : "text-muted"}`}>{n.text}</p>}
                    {m.deploymentId && (
                      <Link to="/os-deployment?tab=deployments" className="mt-1 inline-block text-xs text-primary hover:underline">
                        {t("osd.migrations.viewDeployment")}
                      </Link>
                    )}
                  </td>
                  <td className={`${td} text-xs text-muted`}>
                    <div title={formatDate(m.createdAt, i18n.language)}>{t("osd.migrations.createdBy", { when: timeAgo(m.createdAt, i18n.language), user: m.createdBy || "–" })}</div>
                    <div className="mt-1">{m.purgedAt ? t("osd.migrations.purged") : m.expiresAt ? t("osd.migrations.expires", { date: formatDate(m.expiresAt, i18n.language) }) : ""}</div>
                  </td>
                  <td className={`${td} text-right whitespace-nowrap`}>
                    <div className="inline-flex gap-1">
                      {m.hasPassword && can("security.keys") && (
                        <Button size="sm" variant="ghost" icon={<KeyRound className="size-4" />} onClick={() => setPassword(m)}>
                          {t("osd.migrations.password")}
                        </Button>
                      )}
                      {canCapture && (
                        <Button size="sm" variant="secondary" icon={<RefreshCw className="size-4" />} onClick={() => act(m, "capture")}>
                          {t("osd.migrations.captureAgain")}
                        </Button>
                      )}
                      {canRestore && (
                        <Button size="sm" variant="secondary" icon={<RotateCcw className="size-4" />} onClick={() => setRestore(m)}>
                          {t("osd.migrations.restoreTo")}
                        </Button>
                      )}
                      {canCancel && (
                        <Button
                          size="sm"
                          variant="ghost"
                          icon={<Ban className="size-4" />}
                          onClick={() => act(m, "cancel")}
                          title={t("osd.migrations.cancel")}
                          aria-label={t("osd.migrations.cancel")}
                        />
                      )}
                      {canDelete && (
                        <Button
                          size="sm"
                          variant="ghost"
                          className="hover:text-danger"
                          icon={<Trash2 className="size-4" />}
                          onClick={() => act(m, "delete")}
                          title={t("common.delete")}
                          aria-label={t("common.delete")}
                        />
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </TableShell>
        )}
      </Card>

      {creating && (
        <NewMigrationDialog
          onClose={() => setCreating(false)}
          onDone={(m) => {
            setCreating(false);
            setNotice(t("osd.migrations.done.create", { name: m.userName || t("osd.migrations.mainUser"), host: m.hostname }));
            load();
          }}
        />
      )}
      {restore && (
        <RestoreDialog
          m={restore}
          onClose={() => setRestore(null)}
          onDone={(host) => {
            setRestore(null);
            setNotice(t("osd.migrations.done.restore", { name: userLabel(restore), host }));
            load();
          }}
        />
      )}
      {password && (
        <PasswordDialog
          title={t("osd.migrations.passwordTitle", { name: password.userName })}
          hint={t("osd.migrations.passwordHint")}
          load={() =>
            get<{ userName: string; password: string }>(`/osdeploy/migrations/${password.id}/password`).then((v) => ({
              account: v.userName.includes("\\") ? v.userName : `${password.targetHostname || password.hostname}\\${v.userName}`,
              password: v.password,
            }))
          }
          onClose={() => setPassword(null)}
        />
      )}
    </div>
  );
}

/** Searchable list of Windows devices; one can be picked. */
function DevicePicker({ value, onChange, onlineOnly, label }: { value: Device | null; onChange: (d: Device) => void; onlineOnly: boolean; label: string }) {
  const { t } = useTranslation();
  const [search, setSearch] = useState("");
  const [devices, setDevices] = useState<Device[] | null>(null);
  useEffect(() => {
    const ctl = new AbortController();
    const q = new URLSearchParams({ platform: "windows", limit: "30" });
    if (onlineOnly) q.set("status", "online");
    if (search.trim()) q.set("search", search.trim());
    const id = setTimeout(() => {
      get<DeviceList>(`/devices?${q}`, ctl.signal)
        .then((l) => setDevices(l.items.filter((d) => d.platform === "windows")))
        .catch(() => setDevices((d) => d ?? []));
    }, 200);
    return () => {
      clearTimeout(id);
      ctl.abort();
    };
  }, [search, onlineOnly]);
  return (
    <fieldset className="space-y-3">
      <legend className="mb-1.5 text-sm font-medium">{label}</legend>
      <div className="relative">
        <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted" />
        <Input className="pl-9" autoFocus placeholder={t("osd.migrations.searchDevice")} aria-label={t("osd.migrations.searchDevice")} value={search} onChange={(e) => setSearch(e.target.value)} />
      </div>
      {!devices ? (
        <Spinner />
      ) : devices.length === 0 ? (
        <p className="rounded-md border border-dashed border-line px-3 py-4 text-center text-sm text-muted">{onlineOnly ? t("osd.migrations.noOnlineDevices") : t("osd.migrations.noDevices")}</p>
      ) : (
        <div className="max-h-72 space-y-1 overflow-y-auto rounded-md border border-line p-1.5">
          {devices.map((d) => (
            <label key={d.id} className={`flex cursor-pointer items-center gap-3 rounded-md px-2.5 py-2 hover:bg-surface-muted ${value?.id === d.id ? "bg-primary/5 ring-1 ring-primary/40" : ""}`}>
              <input type="radio" name="osd-mig-device" className="size-4 accent-primary" checked={value?.id === d.id} onChange={() => onChange(d)} />
              <span className="grid size-8 shrink-0 place-items-center rounded-md bg-primary/10 text-primary">
                <KindIcon device={d} className="size-4" />
              </span>
              <span className="min-w-0 flex-1">
                <span className="flex items-center gap-2 text-sm font-medium">
                  {d.hostname}
                  <StatusDot online={d.online} />
                </span>
                <span className="block truncate text-xs text-muted">{[d.osName, d.model].filter(Boolean).join(" · ") || "–"}</span>
              </span>
              {d.loggedInUser && (
                <span className="hidden max-w-40 truncate text-xs text-muted sm:block" title={d.loggedInUser}>
                  <UserRound className="mr-1 inline size-3.5" aria-hidden />
                  {d.loggedInUser}
                </span>
              )}
            </label>
          ))}
        </div>
      )}
    </fieldset>
  );
}

/** The user profiles on a device, asked live from its agent. */
function ProfilePicker({ device, value, onChange }: { device: Device; value: string; onChange: (p: OSDUserProfile) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const [profiles, setProfiles] = useState<OSDUserProfile[] | null>(null);
  const [error, setError] = useState<{ code: string; text: string } | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    setProfiles(null);
    setError(null);
    get<{ profiles: OSDUserProfile[] }>(`/osdeploy/devices/${device.id}/profiles`)
      .then((r) => {
        const list = [...(r.profiles ?? [])].sort((a, b) => Number(b.main) - Number(a.main) || (b.lastUsed ?? "").localeCompare(a.lastUsed ?? ""));
        setProfiles(list);
        const main = list.find((p) => p.main) ?? list[0];
        if (main) onChange(main);
      })
      .catch((e) => setError({ code: e instanceof ApiError ? e.code : "", text: errorText(e) }));
  }, [device.id, attempt]);

  if (error) {
    const offline = error.code === "agent_offline" || error.code === "agent_timeout";
    return (
      <div className="flex flex-col items-center gap-2 rounded-md border border-dashed border-line px-4 py-6 text-center">
        <span className="grid size-10 place-items-center rounded-full bg-warning/10 text-warning">{offline ? <WifiOff className="size-5" /> : <CloudOff className="size-5" />}</span>
        <p className="text-sm font-medium">{offline ? t(`osd.migrations.profiles.${error.code}Title`, { host: device.hostname }) : t("osd.migrations.profiles.errorTitle")}</p>
        <p className="max-w-sm text-xs text-muted">{offline ? t(`osd.migrations.profiles.${error.code}Text`) : error.text}</p>
        <Button size="sm" variant="secondary" icon={<RefreshCw className="size-4" />} onClick={() => setAttempt((a) => a + 1)}>
          {t("osd.migrations.profiles.retry")}
        </Button>
      </div>
    );
  }
  if (!profiles)
    return (
      <div className="flex items-center gap-3 rounded-md border border-line px-4 py-4 text-sm text-muted" role="status">
        <RefreshCw className="size-4 animate-spin" aria-hidden />
        {t("osd.migrations.profiles.loading", { host: device.hostname })}
      </div>
    );
  if (profiles.length === 0) return <p className="rounded-md border border-dashed border-line px-3 py-4 text-center text-sm text-muted">{t("osd.migrations.profiles.none")}</p>;
  return (
    <div className="max-h-72 space-y-1 overflow-y-auto rounded-md border border-line p-1.5">
      {profiles.map((p) => {
        const selected = value === p.sid;
        return (
          <label key={p.sid} className={`flex cursor-pointer items-start gap-3 rounded-md px-2.5 py-2 hover:bg-surface-muted ${selected ? "bg-primary/5 ring-1 ring-primary/40" : ""}`}>
            <input type="radio" name="osd-mig-profile" className="mt-1 size-4 accent-primary" checked={selected} onChange={() => onChange(p)} />
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-center gap-1.5">
                <span className={`text-sm font-medium [overflow-wrap:anywhere] ${p.userName ? "" : "text-muted italic"}`}>{p.userName || t("osd.migrations.profiles.unknownAccount")}</span>
                {p.main && <Badge tone="primary">{t("osd.migrations.profiles.main")}</Badge>}
                {p.loaded && <Badge tone="success">{t("osd.migrations.profiles.signedIn")}</Badge>}
                <AccountBadges type={p.accountType} admin={p.admin} />
              </span>
              <span className="mt-0.5 block truncate font-mono text-[11px] text-muted" title={p.path}>
                {p.path}
              </span>
            </span>
            <span className="shrink-0 text-right text-xs text-muted">
              <span className="block font-medium text-fg tabular-nums">{p.sizeBytes ? `≈ ${formatBytes(p.sizeBytes, i18n.language)}` : "–"}</span>
              <span className="block">{p.lastUsed ? t("osd.migrations.profiles.lastUsed", { when: timeAgo(p.lastUsed, i18n.language) }) : ""}</span>
            </span>
          </label>
        );
      })}
    </div>
  );
}

/**
 * Start a reinstall with profile migration: pick the device (unless given),
 * the user profile, the OS deployment profile and the options.
 */
export function NewMigrationDialog({ device: given, onClose, onDone }: { device?: Device; onClose: () => void; onDone: (m: OSDMigration) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const groups = useGroups();
  const [step, setStep] = useState<"device" | "setup">(given ? "setup" : "device");
  const [device, setDevice] = useState<Device | null>(given ?? null);
  const [user, setUser] = useState<OSDUserProfile | null>(null);
  const [osProfiles, setOsProfiles] = useState<OSDProfile[] | null>(null);
  const [profileId, setProfileId] = useState(0);
  const [hostname, setHostname] = useState(given?.hostname.toUpperCase() ?? "");
  const [groupId, setGroupId] = useState("");
  const [opts, setOpts] = useState<OSDMigrationOptions>(defaultMigrationOptions);
  const [limit, setLimit] = useState(String(defaultMigrationOptions.limitGB));
  const [excludes, setExcludes] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    get<OSDProfile[]>("/osdeploy/profiles")
      .then((l) => {
        const usable = l.filter((p) => p.sourceId);
        setOsProfiles(usable);
        setProfileId((id) => id || usable[0]?.id || 0);
      })
      .catch(() => setOsProfiles([]));
  }, []);

  const profile = osProfiles?.find((p) => p.id === profileId);
  const excludeList = excludes
    .split("\n")
    .map((s) => s.trim().replace(/^\/+/, ""))
    .filter(Boolean);
  const badExcludes = excludeList.filter((p) => !validExclude(p));
  const limitN = Number(limit);
  const limitOk = Number.isInteger(limitN) && limitN >= 1 && limitN <= 500;
  const hostOk = validHostname(hostname.trim());
  const needGroup = !groupId && profile && profile.groupId == null;
  const ready = !!device && !!user && hostOk && !!profileId && !needGroup && limitOk && badExcludes.length === 0 && excludeList.length <= maxMigrationExcludes;
  const local = user?.accountType === "local";

  const pickDevice = (d: Device) => {
    if (d.id !== device?.id) {
      setDevice(d);
      setUser(null);
      setHostname(d.hostname.toUpperCase());
    }
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!device || !user || !ready) return;
    setBusy(true);
    setError(null);
    post<OSDMigration>("/osdeploy/migrations", {
      deviceId: device.id,
      userSid: user.sid,
      profileId,
      hostname: hostname.trim(),
      groupId: groupId ? Number(groupId) : null,
      options: { ...opts, limitGB: limitN, excludes: excludeList },
    })
      .then(onDone)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };

  const stepper = (
    <ol className="flex items-center gap-2 text-xs" aria-label={t("osd.migrations.create.steps")}>
      {(["device", "setup"] as const).map((s, i) => (
        <li key={s} className="flex items-center gap-2" aria-current={step === s ? "step" : undefined}>
          {i > 0 && <span className="h-px w-6 bg-line" aria-hidden />}
          <span className={`grid size-5 place-items-center rounded-full text-[11px] font-semibold ${step === s ? "bg-primary text-primary-contrast" : "bg-surface-muted text-muted"}`}>{i + 1}</span>
          <span className={step === s ? "font-medium" : "text-muted"}>{t(`osd.migrations.create.step.${s}`)}</span>
        </li>
      ))}
    </ol>
  );

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("osd.migrations.create.title")}
      footer={
        step === "device" ? (
          <>
            <Button variant="secondary" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button disabled={!device} onClick={() => setStep("setup")} icon={<ArrowRight className="size-4" />}>
              {t("osd.migrations.create.next")}
            </Button>
          </>
        ) : (
          <>
            {!given && (
              <Button variant="ghost" className="mr-auto" icon={<ArrowLeft className="size-4" />} onClick={() => setStep("device")}>
                {t("osd.migrations.create.back")}
              </Button>
            )}
            <Button variant="secondary" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" form="osd-migration" loading={busy} disabled={!ready} icon={<FolderSync className="size-4" />}>
              {t("osd.migrations.create.submit")}
            </Button>
          </>
        )
      }
    >
      {!given && stepper}
      {step === "device" && (
        <>
          <p className="text-sm text-muted">{t("osd.migrations.create.intro")}</p>
          <DevicePicker value={device} onChange={pickDevice} onlineOnly label={t("osd.migrations.create.device")} />
        </>
      )}
      {step === "setup" && device && (
        <form id="osd-migration" onSubmit={submit} className="space-y-5">
          {error && <Alert tone="danger">{error}</Alert>}
          <div className="flex items-center gap-3 rounded-md bg-surface-muted/60 px-3 py-2.5">
            <span className="grid size-9 shrink-0 place-items-center rounded-md bg-primary/10 text-primary">
              <KindIcon device={device} className="size-4" />
            </span>
            <div className="min-w-0 flex-1">
              <p className="flex items-center gap-2 text-sm font-medium">
                {device.hostname} <StatusDot online={device.online} />
              </p>
              <p className="truncate text-xs text-muted">{[device.osName, [device.manufacturer, device.model].filter(Boolean).join(" "), device.serial].filter(Boolean).join(" · ")}</p>
            </div>
          </div>

          <section className="space-y-2" aria-labelledby="osd-mig-user">
            <h3 id="osd-mig-user" className="text-sm font-semibold">
              {t("osd.migrations.create.user")}
            </h3>
            <ProfilePicker device={device} value={user?.sid ?? ""} onChange={setUser} />
            {user && (
              <p className="flex gap-2 text-xs text-muted">
                <Laptop className="mt-px size-3.5 shrink-0" aria-hidden />
                {local ? t("osd.migrations.create.sidLocal") : t("osd.migrations.create.sidSame")}
              </p>
            )}
            {user && <p className="text-xs text-muted">{t("osd.migrations.create.trustNote")}</p>}
          </section>

          <section className="space-y-3" aria-labelledby="osd-mig-install">
            <h3 id="osd-mig-install" className="text-sm font-semibold">
              {t("osd.migrations.create.install")}
            </h3>
            {osProfiles && osProfiles.length === 0 && <Alert tone="warning">{t("osd.approve.noProfiles")}</Alert>}
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("osd.fields.profile")}>
                {(id) => (
                  <Select id={id} value={profileId} onChange={(e) => setProfileId(Number(e.target.value))} required>
                    {(osProfiles ?? []).map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.name}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
              <Field label={t("osd.fields.hostname")} hint={hostname && !hostOk ? <span className="text-danger">{t("osd.fields.hostnameInvalid")}</span> : t("osd.migrations.create.hostnameHint")}>
                {(id) => (
                  <Input
                    id={id}
                    value={hostname}
                    maxLength={15}
                    required
                    onChange={(e) => setHostname(e.target.value.toUpperCase())}
                    className="font-mono uppercase"
                    aria-invalid={!!hostname && !hostOk}
                  />
                )}
              </Field>
              <Field
                className="sm:col-span-2"
                label={t("osd.fields.group")}
                hint={needGroup ? <span className="text-danger">{t("osd.fields.groupRequired")}</span> : t("osd.fields.groupOverrideHint")}
              >
                {(id) => (
                  <Select id={id} value={groupId} onChange={(e) => setGroupId(e.target.value)}>
                    <option value="">{profile?.groupName ? t("osd.fields.profileGroup", { name: profile.groupName }) : t("osd.fields.noGroup")}</option>
                    {(groups ?? []).map((g) => (
                      <option key={g.id} value={g.id}>
                        {g.name}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            </div>
          </section>

          <section className="space-y-3" aria-labelledby="osd-mig-opts">
            <h3 id="osd-mig-opts" className="text-sm font-semibold">
              {t("osd.migrations.create.options")}
            </h3>
            <div className="space-y-3 rounded-md border border-line px-4 py-3.5">
              <Switch
                checked={opts.skipOneDrive}
                onChange={(v) => setOpts({ ...opts, skipOneDrive: v })}
                label={t("osd.migrations.options.skipOneDrive")}
                description={t("osd.migrations.options.skipOneDriveHint")}
              />
              <Switch
                checked={opts.skipOutlookCache}
                onChange={(v) => setOpts({ ...opts, skipOutlookCache: v })}
                label={t("osd.migrations.options.skipOutlookCache")}
                description={t("osd.migrations.options.skipOutlookCacheHint")}
              />
              <div className="border-t border-line pt-3">
                <Switch
                  checked={opts.recreateLocalAccount}
                  onChange={(v) => setOpts({ ...opts, recreateLocalAccount: v, restoreAdmin: v && opts.restoreAdmin })}
                  label={t("osd.migrations.options.recreateLocalAccount")}
                  description={t("osd.migrations.options.recreateLocalAccountHint")}
                />
              </div>
              {opts.recreateLocalAccount && (
                <div className="pl-12">
                  <Switch
                    checked={opts.restoreAdmin}
                    onChange={(v) => setOpts({ ...opts, restoreAdmin: v })}
                    label={t("osd.migrations.options.restoreAdmin")}
                    description={t("osd.migrations.options.restoreAdminHint")}
                  />
                </div>
              )}
            </div>
            <div className="grid gap-4 sm:grid-cols-[10rem_1fr]">
              <Field
                label={t("osd.migrations.options.limit")}
                hint={!limitOk ? <span className="text-danger">{t("osd.migrations.options.limitInvalid")}</span> : t("osd.migrations.options.limitHint")}
              >
                {(id) => (
                  <div className="relative">
                    <Input id={id} type="number" min={1} max={500} step={1} value={limit} onChange={(e) => setLimit(e.target.value)} className="pr-10 tabular-nums" aria-invalid={!limitOk} />
                    <span className="pointer-events-none absolute top-2 right-3 text-sm text-muted">GB</span>
                  </div>
                )}
              </Field>
              <Field
                label={t("osd.migrations.options.excludes")}
                hint={
                  badExcludes.length ? (
                    <span className="text-danger">{t("osd.migrations.options.excludesInvalid", { list: badExcludes.join(", ") })}</span>
                  ) : excludeList.length > maxMigrationExcludes ? (
                    <span className="text-danger">{t("osd.migrations.options.excludesTooMany", { max: maxMigrationExcludes })}</span>
                  ) : (
                    t("osd.migrations.options.excludesHint")
                  )
                }
              >
                {(id) => (
                  <textarea
                    id={id}
                    rows={3}
                    value={excludes}
                    onChange={(e) => setExcludes(e.target.value)}
                    placeholder={"Downloads\nAppData/Local/Spotify"}
                    spellCheck={false}
                    aria-invalid={badExcludes.length > 0}
                    className="w-full rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs text-fg outline-none placeholder:text-muted/70 focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
                  />
                )}
              </Field>
            </div>
          </section>

          <Alert tone="info" title={t("osd.migrations.create.nextTitle")}>
            <p>{t("osd.migrations.create.nextText")}</p>
            {user?.sizeBytes ? <p className="mt-1 text-xs text-muted">{t("osd.migrations.create.sizeNote", { size: formatBytes(user.sizeBytes, i18n.language) })}</p> : null}
          </Alert>
        </form>
      )}
    </Modal>
  );
}

function RestoreDialog({ m, onClose, onDone }: { m: OSDMigration; onClose: () => void; onDone: (host: string) => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const [device, setDevice] = useState<Device | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const submit = () => {
    setBusy(true);
    setError(null);
    post<OSDMigration>(`/osdeploy/migrations/${m.id}/restore`, device ? { deviceId: device.id } : {})
      .then(() => onDone(device?.hostname ?? (m.targetHostname || m.hostname)))
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("osd.migrations.restore.title", { name: m.userName || t("osd.migrations.mainUser") })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button loading={busy} disabled={!device && !m.targetDeviceId} icon={<RotateCcw className="size-4" />} onClick={submit}>
            {t("osd.migrations.restore.submit", { host: device?.hostname ?? (m.targetHostname || "–") })}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <p className="text-sm text-muted">{m.targetDeviceId ? t("osd.migrations.restore.hintTarget", { host: m.targetHostname }) : t("osd.migrations.restore.hint")}</p>
      <DevicePicker value={device} onChange={setDevice} onlineOnly={false} label={t("osd.migrations.restore.device")} />
      {m.accountType === "local" && <p className="text-xs text-muted">{t("osd.migrations.create.sidLocal")}</p>}
    </Modal>
  );
}

/** "Reinstall with profile migration" on the page of a Windows device. */
export function ReinstallButton({ device }: { device: Device }) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const { on } = useModules();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  if (device.platform !== "windows" || !on("osdeploy") || !can("osdeploy.deploy")) return null;
  return (
    <>
      <Button
        variant="secondary"
        icon={<HardDriveDownload className="size-4" />}
        disabled={!device.online}
        title={device.online ? t("osd.migrations.reinstallHint") : t("devices.offlineHint")}
        onClick={() => setOpen(true)}
      >
        {t("osd.migrations.reinstall")}
      </Button>
      {open && <NewMigrationDialog device={device} onClose={() => setOpen(false)} onDone={(m) => navigate(`/os-deployment?tab=migrations&migration=${m.id}`)} />}
    </>
  );
}
