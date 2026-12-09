import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Activity, Download, Plus, RefreshCw, RotateCcw, Search, Server, Trash2, X } from "lucide-react";
import {
  get,
  post,
  put,
  type Device,
  type DeviceServer,
  type ServerActionName,
  type ServerFeature,
  type WatchedService,
} from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Input, Modal, Select, Spinner, Switch, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { FeatureStateBadge, ServiceStateBadge, actionTone } from "./util";

type FeatureFilter = "all" | "installed" | "available";

export function DeviceServerTab({ device }: { device: Device }) {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const manage = can("devices.manage");
  const [data, setData] = useState<DeviceServer | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [confirm, setConfirm] = useState<ServerActionName | null>(null);

  const load = useCallback(() => {
    get<DeviceServer>(`/devices/${device.id}/server`)
      .then((d) => {
        setData(d);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [device.id]);
  useEffect(() => {
    load();
    const id = setInterval(load, 10000);
    return () => clearInterval(id);
  }, [load]);

  if (error && !data) return <Alert tone="danger">{error}</Alert>;
  if (!data) return <Spinner />;

  const rep = data.report;
  const features = rep?.features ?? [];
  const installed = features.filter((f) => f.state === "installed" || f.state === "install-pending");
  const roles = installed.filter((f) => f.type === "role");
  const down = data.watched.filter((w) => ["stopped", "failed", "restart_failed", "missing"].includes(w.state));
  const openAction = data.actions.find((a) => a.state === "queued" || a.state === "running");

  const refresh = () => {
    setBusy("refresh");
    setError(null);
    post(`/devices/${device.id}/server/refresh`)
      .then(() => {
        setNotice(t("servers.device.refreshRequested"));
        setTimeout(load, 4000);
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(""));
  };

  const selInstall = features.filter((f) => selected.has(f.name) && f.state !== "installed");
  const selRemove = features.filter((f) => selected.has(f.name) && f.state === "installed");

  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}

      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <Server className="size-4 text-primary" />
            {t("servers.device.title")}
          </span>
        }
        description={
          data.collectedAt
            ? t("servers.device.collected", { when: `${formatDate(data.collectedAt, i18n.language)} (${timeAgo(data.collectedAt, i18n.language)})` })
            : t("servers.device.never")
        }
        actions={
          manage && (
            <Button variant="secondary" size="sm" icon={<RefreshCw className="size-4" />} disabled={!device.online} loading={busy === "refresh"} onClick={refresh}>
              {t("servers.device.refresh")}
            </Button>
          )
        }
      >
        {!rep ? (
          <p className="text-sm text-muted">{t("servers.device.neverHint")}</p>
        ) : (
          <dl className="grid grid-cols-2 gap-x-6 gap-y-4 text-sm sm:grid-cols-3 lg:grid-cols-5">
            <div>
              <dt className="text-xs text-muted">{t("servers.col.edition")}</dt>
              <dd className="mt-1 font-medium">{device.osName || "–"}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">{t("servers.col.roles")}</dt>
              <dd className="mt-1 font-medium tabular-nums">{roles.length}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">{t("servers.col.installed")}</dt>
              <dd className="mt-1 font-medium tabular-nums">{installed.length}</dd>
            </div>
            <div>
              <dt className="text-xs text-muted">{t("servers.col.restart")}</dt>
              <dd className="mt-1">
                {rep.pendingReboot ? (
                  <span title={(rep.pendingReasons ?? []).map((r) => t(`servers.pending.${r}`)).join(", ")}>
                    <Badge tone="warning">{t("servers.device.restartPending")}</Badge>
                  </span>
                ) : (
                  <Badge tone="success">{t("servers.device.noRestart")}</Badge>
                )}
              </dd>
            </div>
            <div>
              <dt className="text-xs text-muted">{t("servers.col.services")}</dt>
              <dd className="mt-1">
                {data.watched.length === 0 ? (
                  <span className="text-muted">–</span>
                ) : down.length > 0 ? (
                  <Badge tone="danger">{t("servers.servicesDown", { count: down.length })}</Badge>
                ) : (
                  <Badge tone="success">{t("servers.servicesOk", { count: data.watched.length })}</Badge>
                )}
              </dd>
            </div>
          </dl>
        )}
        {rep?.pendingReboot && (rep.pendingReasons?.length ?? 0) > 0 && (
          <p className="mt-4 text-xs text-muted">
            {t("servers.device.pendingBecause", { reasons: (rep.pendingReasons ?? []).map((r) => t(`servers.pending.${r}`)).join(", ") })}
          </p>
        )}
        {rep?.errors && rep.errors.length > 0 && (
          <div className="mt-4">
            <Alert tone="warning" title={t("servers.device.partial")}>
              <ul className="list-disc pl-4 text-xs">
                {rep.errors.map((e) => (
                  <li key={e}>{e}</li>
                ))}
              </ul>
            </Alert>
          </div>
        )}
      </Card>

      {rep && (
        <FeaturesCard
          features={features}
          manage={manage}
          selected={selected}
          setSelected={setSelected}
          locked={!!openAction}
          onInstall={() => setConfirm("features.install")}
          onRemove={() => setConfirm("features.remove")}
          selInstall={selInstall.length}
          selRemove={selRemove.length}
        />
      )}

      <WatchedCard device={device} watched={data.watched} manage={manage} onSaved={load} onError={setError} />

      <Card title={t("servers.actions.title")} description={t("servers.actions.subtitle")}>
        {data.actions.length === 0 ? (
          <p className="text-sm text-muted">{t("servers.actions.none")}</p>
        ) : (
          <ul className="-my-2 divide-y divide-line">
            {data.actions.map((a) => (
              <li key={a.id} className="flex flex-wrap items-start justify-between gap-3 py-3 text-sm">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    {a.action === "features.install" ? <Download className="size-4 text-primary" /> : <Trash2 className="size-4 text-danger" />}
                    <span className="font-medium">{t(`servers.actions.${a.action === "features.install" ? "install" : "remove"}`)}</span>
                    <Badge tone={actionTone[a.state]}>{t(`servers.actions.states.${a.state}`)}</Badge>
                    {a.restartNeeded && <Badge tone="warning">{t("servers.actions.restartNeeded")}</Badge>}
                  </div>
                  <p className="mt-1 font-mono text-xs break-all text-muted">{a.names.join(", ")}</p>
                  {a.message && <p className="mt-1 text-xs text-muted">{a.message}</p>}
                </div>
                <div className="text-right text-xs text-muted">
                  <div>{formatDate(a.createdAt, i18n.language)}</div>
                  <div>{a.requestedBy === "system" ? t("servers.actions.bySystem") : a.requestedBy}</div>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Card>

      {confirm && (
        <ConfirmAction
          device={device}
          action={confirm}
          features={confirm === "features.install" ? selInstall : selRemove}
          onClose={() => setConfirm(null)}
          onDone={() => {
            setNotice(t(device.online ? "servers.actions.started" : "servers.actions.queued"));
            setSelected(new Set());
            setConfirm(null);
            load();
          }}
        />
      )}
    </div>
  );
}

function FeaturesCard({
  features,
  manage,
  selected,
  setSelected,
  locked,
  onInstall,
  onRemove,
  selInstall,
  selRemove,
}: {
  features: ServerFeature[];
  manage: boolean;
  selected: Set<string>;
  setSelected: (s: Set<string>) => void;
  locked: boolean;
  onInstall: () => void;
  onRemove: () => void;
  selInstall: number;
  selRemove: number;
}) {
  const { t } = useTranslation();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<FeatureFilter>("installed");

  const rows = useMemo(() => {
    const q = search.trim().toLowerCase();
    const isIn = (f: ServerFeature) => f.state === "installed" || f.state === "install-pending";
    return features.filter((f) => {
      if (filter === "installed" && !isIn(f)) return false;
      if (filter === "available" && isIn(f)) return false;
      return !q || f.displayName.toLowerCase().includes(q) || f.name.toLowerCase().includes(q);
    });
  }, [features, search, filter]);

  const toggle = (name: string) => {
    const next = new Set(selected);
    if (next.has(name)) next.delete(name);
    else next.add(name);
    setSelected(next);
  };

  return (
    <Card
      title={t("servers.features.title")}
      description={t("servers.features.subtitle")}
      actions={
        <div className="flex flex-wrap gap-2">
          <div className="relative">
            <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted" />
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t("servers.features.search")} className="w-56 pl-8"
              aria-label={t("servers.features.search")} />
          </div>
          <div className="w-40">
            <Select value={filter} onChange={(e) => setFilter(e.target.value as FeatureFilter)} aria-label={t("servers.features.show")}>
              {(["installed", "available", "all"] as FeatureFilter[]).map((f) => (
                <option key={f} value={f}>
                  {t(`servers.features.filter.${f}`)}
                </option>
              ))}
            </Select>
          </div>
        </div>
      }
    >
      {locked && (
        <div className="mb-4">
          <Alert tone="info">{t("servers.features.busy")}</Alert>
        </div>
      )}
      {rows.length === 0 ? (
        <p className="py-6 text-center text-sm text-muted">{t("servers.features.none")}</p>
      ) : (
        <div className="-mx-5 -my-5 max-h-[32rem] overflow-y-auto">
          <ul className="divide-y divide-line text-sm">
            {rows.map((f) => {
              const pending = f.state === "install-pending" || f.state === "uninstall-pending";
              const canPick = manage && !locked && !pending;
              return (
                <li key={f.name} className={`flex items-center gap-3 px-5 py-2 ${selected.has(f.name) ? "bg-primary/5" : "hover:bg-surface-muted/50"}`}>
                  {manage && (
                    <input
                      type="checkbox"
                      className="size-4 shrink-0 accent-primary"
                      checked={selected.has(f.name)}
                      disabled={!canPick}
                      onChange={() => toggle(f.name)}
                      aria-label={f.displayName}
                    />
                  )}
                  <div className="min-w-0 flex-1" style={{ paddingLeft: filter === "all" && !search ? `${(f.depth - 1) * 1.25}rem` : undefined }}>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className={f.type === "role" ? "font-medium" : ""}>{f.displayName}</span>
                      {f.type !== "role-service" && <Badge tone={f.type === "role" ? "primary" : "neutral"}>{t(`servers.features.types.${f.type}`)}</Badge>}
                    </div>
                    <div className="font-mono text-xs text-muted">{f.name}</div>
                  </div>
                  <FeatureStateBadge state={f.state} />
                </li>
              );
            })}
          </ul>
        </div>
      )}
      {manage && (selInstall > 0 || selRemove > 0) && (
        <div className="sticky bottom-0 -mx-5 mt-5 -mb-5 flex flex-wrap items-center justify-between gap-3 rounded-b-lg border-t border-line bg-surface/95 px-5 py-3 backdrop-blur">
          <span className="text-sm text-muted">{t("servers.features.selected", { count: selInstall + selRemove })}</span>
          <div className="flex flex-wrap gap-2">
            <Button variant="ghost" size="sm" icon={<X className="size-4" />} onClick={() => setSelected(new Set())}>
              {t("common.cancel")}
            </Button>
            {selRemove > 0 && (
              <Button variant="secondary" size="sm" icon={<Trash2 className="size-4" />} onClick={onRemove}>
                {t("servers.features.removeN", { count: selRemove })}
              </Button>
            )}
            {selInstall > 0 && (
              <Button size="sm" icon={<Download className="size-4" />} onClick={onInstall}>
                {t("servers.features.installN", { count: selInstall })}
              </Button>
            )}
          </div>
        </div>
      )}
    </Card>
  );
}

function ConfirmAction({
  device,
  action,
  features,
  onClose,
  onDone,
}: {
  device: Device;
  action: ServerActionName;
  features: ServerFeature[];
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [tools, setTools] = useState(true);
  const [restart, setRestart] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const install = action === "features.install";
  const submit = () => {
    setBusy(true);
    setError(null);
    post(`/devices/${device.id}/server/actions`, { action, names: features.map((f) => f.name), managementTools: install && tools, restart })
      .then(onDone)
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t(install ? "servers.confirm.installTitle" : "servers.confirm.removeTitle", { host: device.hostname })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button variant={install ? "primary" : "danger"} loading={busy} onClick={submit}>
            {t(install ? "servers.features.installN" : "servers.features.removeN", { count: features.length })}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <ul className="max-h-48 space-y-1 overflow-y-auto rounded-md border border-line bg-surface-muted/40 p-3 text-sm">
          {features.map((f) => (
            <li key={f.name} className="flex justify-between gap-3">
              <span>{f.displayName}</span>
              <span className="font-mono text-xs text-muted">{f.name}</span>
            </li>
          ))}
        </ul>
        {install && <Switch checked={tools} onChange={setTools} label={t("servers.confirm.tools")} description={t("servers.confirm.toolsHint")} />}
        <Switch checked={restart} onChange={setRestart} label={t("servers.confirm.restart")} description={t("servers.confirm.restartHint")} />
        {!install && <Alert tone="warning">{t("servers.confirm.removeWarning")}</Alert>}
      </div>
    </Modal>
  );
}

function WatchedCard({
  device,
  watched,
  manage,
  onSaved,
  onError,
}: {
  device: Device;
  watched: WatchedService[];
  manage: boolean;
  onSaved: () => void;
  onError: (e: string) => void;
}) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);

  const save = (list: { name: string; restart: boolean }[]) => {
    setBusy(true);
    put(`/devices/${device.id}/server/watch`, { services: list })
      .then(onSaved)
      .catch((e) => onError(errorText(e)))
      .finally(() => setBusy(false));
  };
  const current = watched.map((w) => ({ name: w.name, restart: w.restart }));
  const add = () => {
    const n = name.trim();
    if (!n) return;
    save([...current, { name: n, restart: true }]);
    setName("");
  };

  return (
    <Card
      title={
        <span className="inline-flex items-center gap-2">
          <Activity className="size-4 text-primary" />
          {t("servers.watch.title")}
        </span>
      }
      description={t("servers.watch.subtitle")}
    >
      {watched.length === 0 ? (
        <p className="text-sm text-muted">{t("servers.watch.none")}</p>
      ) : (
        <div className="-mx-5 -mt-5 overflow-x-auto">
          <table className="w-full min-w-[640px] text-sm">
            <thead className="border-b border-line text-left text-xs text-muted">
              <tr>
                <th className="px-5 py-2.5 font-medium">{t("servers.watch.service")}</th>
                <th className="px-3 py-2.5 font-medium">{t("servers.watch.state")}</th>
                <th className="px-3 py-2.5 font-medium">{t("servers.watch.autoRestart")}</th>
                <th className="px-3 py-2.5 font-medium">{t("servers.watch.lastEvent")}</th>
                <th className="px-5 py-2.5" />
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {watched.map((w) => (
                <tr key={w.name}>
                  <td className="px-5 py-2.5">
                    <div className="font-medium">{w.displayName || w.name}</div>
                    {w.displayName && w.displayName !== w.name && <div className="font-mono text-xs text-muted">{w.name}</div>}
                  </td>
                  <td className="px-3 py-2.5">
                    <ServiceStateBadge state={w.state} />
                  </td>
                  <td className="px-3 py-2.5">
                    <button
                      type="button"
                      role="switch"
                      aria-checked={w.restart}
                      aria-label={t("servers.watch.autoRestart")}
                      disabled={!manage || busy}
                      onClick={() => save(current.map((c) => (c.name === w.name ? { ...c, restart: !c.restart } : c)))}
                      className={`relative inline-flex h-5 w-9 rounded-full transition-colors disabled:opacity-50 ${w.restart ? "bg-primary" : "bg-line"}`}
                    >
                      <span className={`absolute top-0.5 size-4 rounded-full bg-white shadow transition-transform ${w.restart ? "translate-x-4" : "translate-x-0.5"}`} />
                    </button>
                  </td>
                  <td className="px-3 py-2.5 text-xs text-muted">
                    {w.lastEvent ? (
                      <>
                        <span className="text-fg">{t(`servers.watch.events.${w.lastEvent}`)}</span>
                        {w.changedAt && ` · ${timeAgo(w.changedAt, i18n.language)}`}
                        {w.lastMessage && <div className="truncate" title={w.lastMessage}>{w.lastMessage}</div>}
                      </>
                    ) : (
                      "–"
                    )}
                  </td>
                  <td className="px-5 py-2.5 text-right">
                    {manage && (
                      <Button variant="ghost" size="sm" icon={<Trash2 className="size-4" />} disabled={busy}
                        onClick={() => save(current.filter((c) => c.name !== w.name))} aria-label={t("servers.watch.remove")} />
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {manage && (
        <form
          className="mt-5 flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            add();
          }}
        >
          <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t("servers.watch.addPlaceholder")} className="max-w-xs"
            aria-label={t("servers.watch.add")} list="fw-server-services" />
          <datalist id="fw-server-services">
            {["NTDS", "DNS", "DHCPServer", "W3SVC", "Spooler", "LanmanServer", "vmms", "MSSQLSERVER", "Netlogon", "DFSR", "WinRM"].map((s) => (
              <option key={s} value={s} />
            ))}
          </datalist>
          <Button type="submit" variant="secondary" size="sm" icon={<Plus className="size-4" />} disabled={!name.trim()} loading={busy}>
            {t("servers.watch.add")}
          </Button>
          <span className="text-xs text-muted">{t("servers.watch.addHint")}</span>
        </form>
      )}
      {watched.some((w) => w.state === "restart_failed") && (
        <p className="mt-4 inline-flex items-center gap-1.5 text-xs text-muted">
          <RotateCcw className="size-3.5" />
          {t("servers.watch.restartFailedHint")}
        </p>
      )}
    </Card>
  );
}
