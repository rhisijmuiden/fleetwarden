import { Fragment, useCallback, useEffect, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import {
  ChevronDown,
  ChevronRight,
  Hand,
  OctagonPause,
  Play,
  RefreshCw,
  Search,
  ShieldAlert,
  TriangleAlert,
} from "lucide-react";
import {
  del,
  get,
  post,
  put,
  type DevicePatches,
  type PatchDeviceRow,
  type PatchPause,
  type WUSettings,
} from "../../api";
import { useAuth } from "../../auth";
import { useModules } from "../../modules";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  Modal,
  Select,
  Spinner,
  Switch,
  formatDate,
  useErrorText,
} from "../../components/ui";
import { PlatformBadge, StatusDot, timeAgo } from "../devices/util";
import { CategoryBadge, RunState } from "./util";

// ---- Emergency stop ----

export function usePatchPause() {
  const [pause, setPause] = useState<PatchPause | null>(null);
  const load = useCallback(() => {
    get<PatchPause>("/patches/pause")
      .then(setPause)
      .catch(() => setPause(null));
  }, []);
  useEffect(() => {
    load();
    const id = setInterval(load, 30000);
    return () => clearInterval(id);
  }, [load]);
  return { pause, reload: load };
}

// PauseBanner shows the emergency stop on every Updates tab, and the button for it.
export function PauseBanner() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const { pause, reload } = usePatchPause();
  const [open, setOpen] = useState(false);
  const [days, setDays] = useState(7);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const manage = can("patches.manage");
  if (!pause) return null;

  const stop = async () => {
    setBusy(true);
    setError(null);
    try {
      await put("/patches/pause", { days, reason });
      setOpen(false);
      setReason("");
      reload();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const resume = async () => {
    setBusy(true);
    try {
      await del("/patches/pause");
      reload();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  if (pause.active) {
    return (
      <div className="flex flex-wrap items-center gap-4 rounded-xl border border-danger/40 bg-danger/10 px-5 py-4">
        <div className="flex size-10 shrink-0 items-center justify-center rounded-full bg-danger text-white">
          <OctagonPause className="size-5" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="font-semibold text-danger">
            {t("wu.pause.activeTitle", {
              date: formatDate(pause.until, i18n.language),
            })}
          </div>
          <div className="text-sm text-muted">
            {t("wu.pause.activeText", {
              by: pause.by || "–",
              at: formatDate(pause.at, i18n.language),
            })}
            {pause.reason && <span className="ml-1">“{pause.reason}”</span>}
          </div>
          {error && <div className="mt-1 text-sm text-danger">{error}</div>}
        </div>
        {manage && (
          <Button
            variant="secondary"
            icon={<Play className="size-4" />}
            loading={busy}
            onClick={resume}
          >
            {t("wu.pause.resume")}
          </Button>
        )}
      </div>
    );
  }
  if (!manage) return null;
  return (
    <>
      <div className="flex justify-end">
        <Button
          variant="secondary"
          size="sm"
          icon={<Hand className="size-4 text-danger" />}
          onClick={() => setOpen(true)}
        >
          {t("wu.pause.button")}
        </Button>
      </div>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t("wu.pause.title")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="danger"
              loading={busy}
              onClick={stop}
              icon={<OctagonPause className="size-4" />}
            >
              {t("wu.pause.confirm", { count: days })}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <p className="text-sm text-muted">{t("wu.pause.text")}</p>
          <ul className="list-disc space-y-1 pl-5 text-sm">
            <li>{t("wu.pause.effects.jobs")}</li>
            <li>{t("wu.pause.effects.windows")}</li>
            <li>{t("wu.pause.effects.scans")}</li>
          </ul>
          <Field label={t("wu.pause.days")}>
            {(id) => (
              <Select
                id={id}
                value={days}
                onChange={(e) => setDays(Number(e.target.value))}
              >
                {[1, 3, 7, 14, 21, 35].map((d) => (
                  <option key={d} value={d}>
                    {t("wu.pause.dayOption", { count: d })}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label={t("wu.pause.reason")} hint={t("wu.pause.reasonHint")}>
            {(id) => (
              <Input
                id={id}
                value={reason}
                maxLength={300}
                onChange={(e) => setReason(e.target.value)}
              />
            )}
          </Field>
          {error && <Alert tone="danger">{error}</Alert>}
        </div>
      </Modal>
    </>
  );
}

// ---- Devices tab ----

type DeviceStatus =
  | "running"
  | "scanError"
  | "notScanned"
  | "reboot"
  | "missing"
  | "upToDate";

function deviceStatus(d: PatchDeviceRow): DeviceStatus {
  if (d.runState) return "running";
  if (d.scanError) return "scanError";
  if (!d.scanAt) return "notScanned";
  if (d.critical + d.security + d.other > 0) return "missing";
  if (d.rebootPending) return "reboot";
  return "upToDate";
}

const statusTone: Record<
  DeviceStatus,
  "neutral" | "primary" | "success" | "warning" | "danger"
> = {
  running: "primary",
  scanError: "danger",
  notScanned: "neutral",
  reboot: "warning",
  missing: "warning",
  upToDate: "success",
};

function Count({ n, tone, label }: { n: number; tone: string; label: string }) {
  return (
    <span
      title={label}
      className={`inline-flex min-w-7 justify-center rounded-md px-1.5 py-0.5 text-xs font-semibold tabular-nums ${n ? tone : "bg-surface-muted text-muted"}`}
    >
      {n}
    </span>
  );
}

export function PatchDevicesTab() {
  const { t, i18n } = useTranslation();
  const { on } = useModules();
  const errorText = useErrorText();
  const [rows, setRows] = useState<PatchDeviceRow[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [platform, setPlatform] = useState("");
  const [filter, setFilter] = useState<"" | DeviceStatus | "conflict">("");
  const [openId, setOpenId] = useState<string | null>(null);
  const both = on("windows-update") && on("linux-updates");

  const load = useCallback(() => {
    const q = new URLSearchParams();
    if (search) q.set("search", search);
    if (platform) q.set("platform", platform);
    get<PatchDeviceRow[]>(`/patches/devices?${q}`)
      .then((r) => {
        setRows(r);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [search, platform]);
  useEffect(() => {
    const id = setTimeout(load, 250);
    const iv = setInterval(load, 30000);
    return () => {
      clearTimeout(id);
      clearInterval(iv);
    };
  }, [load]);

  if (error) return <Alert tone="danger">{error}</Alert>;
  if (!rows) return <Spinner />;
  const shown = rows.filter(
    (d) =>
      !filter ||
      (filter === "conflict"
        ? d.conflicts.length > 0
        : deviceStatus(d) === filter),
  );
  const counts = {
    missing: rows.filter((d) => deviceStatus(d) === "missing").length,
    upToDate: rows.filter((d) => deviceStatus(d) === "upToDate").length,
    conflict: rows.filter((d) => d.conflicts.length > 0).length,
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <div className="relative w-full max-w-xs">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
          <Input
            className="pl-9"
            placeholder={t("wu.devices.search")}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
        {both && (
          <Select
            value={platform}
            onChange={(e) => setPlatform(e.target.value)}
            className="w-40"
          >
            <option value="">{t("wu.devices.allPlatforms")}</option>
            <option value="windows">Windows</option>
            <option value="linux">Linux</option>
          </Select>
        )}
        <div className="flex flex-wrap gap-1.5">
          {(["", "missing", "upToDate", "conflict"] as const).map((f) => (
            <button
              key={f || "all"}
              onClick={() => setFilter(f)}
              className={`rounded-full border px-3 py-1 text-xs font-medium transition-colors ${filter === f ? "border-primary bg-primary/10 text-primary" : "border-line text-muted hover:text-fg"}`}
            >
              {t(`wu.devices.filter.${f || "all"}`)}
              {f && (
                <span className="ml-1 tabular-nums opacity-70">
                  {counts[f as keyof typeof counts]}
                </span>
              )}
            </button>
          ))}
        </div>
      </div>
      {shown.length === 0 ? (
        <p className="rounded-md border border-dashed border-line px-4 py-8 text-center text-sm text-muted">
          {t("wu.devices.empty")}
        </p>
      ) : (
        <div className="overflow-x-auto rounded-lg border border-line bg-surface">
          <table className="w-full min-w-[980px] text-sm">
            <thead className="bg-surface-muted text-left text-xs text-muted uppercase">
              <tr>
                <th className="w-8 px-3 py-2" />
                <th className="px-3 py-2">{t("wu.devices.device")}</th>
                <th className="px-3 py-2">{t("wu.devices.build")}</th>
                <th className="px-3 py-2">{t("wu.devices.source")}</th>
                <th className="px-3 py-2">{t("wu.devices.missing")}</th>
                <th className="px-3 py-2">{t("wu.devices.status")}</th>
                <th className="px-3 py-2">{t("wu.devices.lastScan")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {shown.map((d) => {
                const st = deviceStatus(d);
                const open = openId === d.id;
                return (
                  <Fragment key={d.id}>
                    <tr
                      className={`cursor-pointer hover:bg-surface-muted/60 ${open ? "bg-surface-muted/60" : ""}`}
                      onClick={() => setOpenId(open ? null : d.id)}
                    >
                      <td className="px-3 py-2 text-muted">
                        {open ? (
                          <ChevronDown className="size-4" />
                        ) : (
                          <ChevronRight className="size-4" />
                        )}
                      </td>
                      <td className="px-3 py-2">
                        <div className="flex items-center gap-2">
                          <StatusDot online={d.online} />
                          <Link
                            to={`/devices/${d.id}?tab=updates`}
                            onClick={(e) => e.stopPropagation()}
                            className="font-medium hover:text-primary"
                          >
                            {d.hostname}
                          </Link>
                          {both && <PlatformBadge platform={d.platform} />}
                        </div>
                        <div className="text-xs text-muted">
                          {d.groupName}
                          {d.policyName
                            ? ` · ${d.policyName}`
                            : ` · ${t("wu.devices.noPolicy")}`}
                        </div>
                      </td>
                      <td className="px-3 py-2">
                        {d.osVersion && (
                          <span className="font-medium">{d.osVersion}</span>
                        )}
                        <div className="font-mono text-xs text-muted">
                          {d.osBuild || "–"}
                        </div>
                      </td>
                      <td className="px-3 py-2">
                        <div>
                          {d.source
                            ? t(`wu.source.${d.source}`, {
                                defaultValue: d.source,
                              })
                            : "–"}
                        </div>
                        {d.conflicts.length > 0 && (
                          <div className="mt-0.5 flex flex-wrap gap-1">
                            {d.conflicts.map((c) => (
                              <span
                                key={c}
                                title={t(`wu.conflict.${c}.text`)}
                                className="inline-flex items-center gap-1 text-xs font-medium text-warning"
                              >
                                <TriangleAlert className="size-3" />
                                {t(`wu.conflict.${c}.label`)}
                              </span>
                            ))}
                          </div>
                        )}
                      </td>
                      <td className="px-3 py-2">
                        <div className="flex gap-1">
                          <Count
                            n={d.critical}
                            tone="bg-danger/15 text-danger"
                            label={t("wu.devices.critical")}
                          />
                          <Count
                            n={d.security}
                            tone="bg-warning/15 text-warning"
                            label={t("wu.devices.securityCount")}
                          />
                          <Count
                            n={d.other}
                            tone="bg-primary/10 text-primary"
                            label={t("wu.devices.other")}
                          />
                        </div>
                      </td>
                      <td className="px-3 py-2">
                        {d.runState ? (
                          <RunState run={{ state: d.runState, message: "" }} />
                        ) : (
                          <Badge tone={statusTone[st]}>
                            {t(`wu.devices.state.${st}`)}
                          </Badge>
                        )}
                        {d.rebootPending && st !== "reboot" && (
                          <div className="mt-0.5 text-xs text-warning">
                            {t("wu.devices.state.reboot")}
                          </div>
                        )}
                      </td>
                      <td
                        className="px-3 py-2 text-muted"
                        title={formatDate(d.scanAt, i18n.language)}
                      >
                        {timeAgo(d.scanAt, i18n.language)}
                        {d.scanError && (
                          <div
                            className="max-w-56 truncate text-xs text-danger"
                            title={d.scanError}
                          >
                            {d.scanError}
                          </div>
                        )}
                      </td>
                    </tr>
                    {open && (
                      <tr>
                        <td
                          colSpan={7}
                          className="bg-surface-muted/40 px-6 py-4"
                        >
                          <DeviceUpdates device={d} onChange={load} />
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      <div className="flex flex-wrap gap-4 text-xs text-muted">
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-sm bg-danger/60" />{" "}
          {t("wu.devices.critical")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-sm bg-warning/60" />{" "}
          {t("wu.devices.securityCount")}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span className="size-2.5 rounded-sm bg-primary/40" />{" "}
          {t("wu.devices.other")}
        </span>
      </div>
    </div>
  );
}

function DeviceUpdates({
  device,
  onChange,
}: {
  device: PatchDeviceRow;
  onChange: () => void;
}) {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const [data, setData] = useState<DevicePatches | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    get<DevicePatches>(`/devices/${device.id}/patches`)
      .then(setData)
      .catch((e) => setError(errorText(e)));
  }, [device.id, device.scanAt]);
  const scan = async () => {
    setBusy(true);
    try {
      await post(`/devices/${device.id}/patches/scan`);
      onChange();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  if (error) return <Alert tone="danger">{error}</Alert>;
  if (!data) return <Spinner />;
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="text-sm text-muted">
          {data.policy
            ? t("wu.devices.policyLine", { name: data.policy.name })
            : t("wu.devices.noPolicyLine")}
        </div>
        {can("devices.manage") && device.online && (
          <Button
            size="sm"
            variant="secondary"
            icon={<RefreshCw className="size-4" />}
            loading={busy}
            onClick={scan}
          >
            {t("wu.devices.scanNow")}
          </Button>
        )}
      </div>
      {data.updates.length === 0 ? (
        <p className="text-sm text-muted">
          {data.scanAt ? t("wu.devices.none") : t("wu.devices.notScannedYet")}
        </p>
      ) : (
        <ul className="divide-y divide-line rounded-md border border-line bg-surface">
          {data.updates.map((u) => {
            const st =
              u.decision === "declined"
                ? "declined"
                : u.approved
                  ? "approved"
                  : u.approvedFrom
                    ? "scheduled"
                    : "waiting";
            const tone =
              st === "approved"
                ? "success"
                : st === "declined"
                  ? "danger"
                  : st === "scheduled"
                    ? "primary"
                    : "neutral";
            return (
              <li
                key={u.updateId}
                className="flex flex-wrap items-center gap-3 px-3 py-2 text-sm"
              >
                <CategoryBadge category={u.category} />
                <span className="min-w-0 flex-1 truncate" title={u.title}>
                  {u.kb && (
                    <span className="mr-2 font-mono text-xs text-muted">
                      {u.kb}
                    </span>
                  )}
                  {u.title}
                </span>
                {u.severity && (
                  <span className="text-xs text-muted">{u.severity}</span>
                )}
                <Badge tone={tone}>
                  {t(`wu.devices.kb.${st}`, {
                    date: formatDate(u.approvedFrom, i18n.language),
                  })}
                </Badge>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

// ---- Takeover settings ----

const featureVersions = ["23H2", "24H2", "25H2"];

export function TakeoverSettingsTab() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const [s, setS] = useState<WUSettings | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const manage = can("patches.manage");
  useEffect(() => {
    get<WUSettings>("/patches/windows/settings")
      .then(setS)
      .catch((e) => setError(errorText(e)));
  }, []);
  if (error && !s) return <Alert tone="danger">{error}</Alert>;
  if (!s) return <Spinner />;
  const set = (p: Partial<WUSettings>) => {
    setSaved(false);
    setS({ ...s, ...p });
  };
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      setS(await put<WUSettings>("/patches/windows/settings", s));
      setSaved(true);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const pinned = s.pinVersion !== "";

  return (
    <div className="max-w-3xl space-y-6">
      <Alert tone="info">
        {t("wu.settings.scope")}{" "}
        <Link
          to="/patches?tab=policies"
          className="font-medium text-primary hover:underline"
        >
          {t("wu.settings.policiesLink")}
        </Link>
      </Alert>
      <fieldset disabled={!manage} className="space-y-6">
        <Card
          title={t("wu.settings.takeoverTitle")}
          description={t("wu.settings.takeoverText")}
        >
          <div className="space-y-4">
            <Switch
              checked={s.microsoftUpdate}
              onChange={(v) => set({ microsoftUpdate: v })}
              label={t("wu.settings.microsoftUpdate")}
              description={t("wu.settings.microsoftUpdateHint")}
            />
            <Switch
              checked={s.hideCheckForUpdates}
              onChange={(v) => set({ hideCheckForUpdates: v })}
              label={t("wu.settings.hide")}
              description={t("wu.settings.hideHint")}
            />
          </div>
        </Card>
        <Card
          title={t("wu.settings.pinTitle")}
          description={t("wu.settings.pinText")}
        >
          <div className="space-y-4">
            <Switch
              checked={pinned}
              onChange={(v) =>
                set(
                  v
                    ? { pinProduct: "Windows 11", pinVersion: "24H2" }
                    : { pinProduct: "", pinVersion: "" },
                )
              }
              label={t("wu.settings.pin")}
              description={t("wu.settings.pinHint")}
            />
            {pinned && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t("wu.settings.product")}>
                  {(id) => (
                    <Select
                      id={id}
                      value={s.pinProduct || "Windows 11"}
                      onChange={(e) =>
                        set({
                          pinProduct: e.target
                            .value as WUSettings["pinProduct"],
                        })
                      }
                    >
                      <option>Windows 11</option>
                      <option>Windows 10</option>
                    </Select>
                  )}
                </Field>
                <Field
                  label={t("wu.settings.version")}
                  hint={t("wu.settings.versionHint")}
                >
                  {(id) => (
                    <>
                      <Input
                        id={id}
                        list="wu-versions"
                        value={s.pinVersion}
                        onChange={(e) =>
                          set({ pinVersion: e.target.value.toUpperCase() })
                        }
                      />
                      <datalist id="wu-versions">
                        {featureVersions.map((v) => (
                          <option key={v} value={v} />
                        ))}
                      </datalist>
                    </>
                  )}
                </Field>
              </div>
            )}
          </div>
        </Card>
        <Card
          title={t("wu.settings.conflictsTitle")}
          description={t("wu.settings.conflictsText")}
        >
          <div className="grid gap-3 sm:grid-cols-2">
            {(["report", "override"] as const).map((m) => (
              <button
                key={m}
                type="button"
                onClick={() => set({ conflicts: m })}
                className={`rounded-lg border p-4 text-left transition-colors ${s.conflicts === m ? "border-primary bg-primary/5 ring-1 ring-primary" : "border-line hover:border-primary/50"}`}
              >
                <div className="flex items-center gap-2 font-medium">
                  {m === "report" ? (
                    <ShieldAlert className="size-4 text-warning" />
                  ) : (
                    <TriangleAlert className="size-4 text-danger" />
                  )}
                  {t(`wu.settings.conflicts.${m}`)}
                </div>
                <div className="mt-1 text-xs text-muted">
                  {t(`wu.settings.conflicts.${m}Hint`)}
                </div>
              </button>
            ))}
          </div>
          <p className="mt-3 text-xs text-muted">
            {t("wu.settings.intuneNote")}
          </p>
        </Card>
      </fieldset>
      {error && <Alert tone="danger">{error}</Alert>}
      {manage && (
        <div className="flex items-center gap-3">
          <Button loading={busy} onClick={save}>
            {t("common.save")}
          </Button>
          {saved && (
            <span className="text-sm text-success">
              {t("wu.settings.saved")}
            </span>
          )}
        </div>
      )}
    </div>
  );
}
