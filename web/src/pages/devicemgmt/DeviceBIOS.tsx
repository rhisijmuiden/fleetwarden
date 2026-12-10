import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { Eye, RefreshCw, Search, SlidersHorizontal } from "lucide-react";
import { get, post, type BIOSActionName, type BIOSPassword, type BIOSState, type Device, type DeviceBIOS } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Input, Spinner, formatDate, useErrorText } from "../../components/ui";
import { timeAgo } from "../devices/util";
import { SettingStates } from "./Settings";
import { ActionDialog, BIOSStateBadge, PasswordStateBadge, PolicyBadge, RevealDialog, actionIcons, stateTone, vendorName } from "./util";

function stateOf(d: DeviceBIOS): BIOSState {
  const r = d.report;
  if (!d.reported || !r) return "unreported";
  if (!r.interface) return "unsupported";
  if (!r.adminPassword) return "open";
  return d.hasActivePassword ? "known" : "unknown";
}

export function DeviceBIOSTab({ device }: { device: Device }) {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const [data, setData] = useState<DeviceBIOS | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<BIOSActionName | null>(null);
  const [reveal, setReveal] = useState<BIOSPassword | null>(null);
  const [filter, setFilter] = useState("");
  const [applying, setApplying] = useState(false);
  const manage = can("bios.manage");

  const load = useCallback(() => {
    get<DeviceBIOS>(`/devices/${device.id}/bios`)
      .then(setData)
      .catch((e) => setError(errorText(e)));
  }, [device.id]);
  useEffect(() => {
    load();
    const id = setInterval(load, 10000);
    return () => clearInterval(id);
  }, [load]);

  const settings = useMemo(() => {
    const q = filter.trim().toLowerCase();
    const all = data?.report?.settings ?? [];
    return q ? all.filter((s) => s.name.toLowerCase().includes(q) || s.value.toLowerCase().includes(q)) : all;
  }, [data, filter]);

  if (error && !data) return <Alert tone="danger">{error}</Alert>;
  if (!data) return <Spinner />;

  const refresh = () => {
    setBusy(true);
    setError(null);
    post(`/devices/${device.id}/bios/refresh`)
      .then(() => {
        setNotice(t("bios.device.refreshRequested"));
        setTimeout(load, 4000);
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };

  const applySettings = () => {
    setApplying(true);
    setError(null);
    post(`/devices/${device.id}/bios/actions`, { action: "settings" })
      .then(() => {
        setNotice(t(device.online ? "bios.device.started" : "bios.device.queued", { action: t("bios.actions.settings") }));
        load();
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setApplying(false));
  };

  const rep = data.report;
  const state = stateOf(data);
  const differs = data.settings.filter((s) => s.status === "differs").length;
  const open = data.actions.some((a) => a.state === "queued" || a.state === "running");
  const actions: BIOSActionName[] =
    state === "open" ? (rep?.canSetFirst ? ["lock"] : []) : state === "known" ? ["rotate", "unlock"] : state === "unknown" ? ["takeover"] : [];
  const yes = (v: boolean | undefined) =>
    v === undefined ? <span className="text-muted">–</span> : <Badge tone={v ? "success" : "neutral"}>{v ? t("bios.device.set") : t("bios.device.notSet")}</Badge>;

  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}

      <Card
        title={t("bios.device.title")}
        description={
          data.collectedAt
            ? t("bios.device.collected", { when: `${formatDate(data.collectedAt, i18n.language)} (${timeAgo(data.collectedAt, i18n.language)})` })
            : t("bios.device.never")
        }
        actions={
          <>
            {manage &&
              actions.map((a) => {
                const Icon = actionIcons[a];
                return (
                  <Button key={a} size="sm" variant={a === "unlock" ? "secondary" : "primary"} icon={<Icon className="size-4" />} disabled={open} onClick={() => setDialog(a)}>
                    {t(`bios.actions.${a}`)}
                  </Button>
                );
              })}
            {can("devices.manage") && (
              <Button variant="secondary" size="sm" icon={<RefreshCw className="size-4" />} disabled={!device.online} loading={busy} onClick={refresh}>
                {t("bios.device.refresh")}
              </Button>
            )}
          </>
        }
      >
        {!rep ? (
          <p className="text-sm text-muted">{t("bios.device.neverHint")}</p>
        ) : (
          <div className="space-y-4">
            <dl className="grid grid-cols-2 gap-x-6 gap-y-4 text-sm sm:grid-cols-3 lg:grid-cols-6">
              <div>
                <dt className="text-xs text-muted">{t("bios.col.state")}</dt>
                <dd className="mt-1">
                  <BIOSStateBadge state={state} />
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted">{t("bios.col.interface")}</dt>
                <dd className="mt-1">{rep.interface ? t(`bios.interface.${rep.interface}`) : <span className="text-muted">{t("bios.interface.none")}</span>}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">{t("bios.col.admin")}</dt>
                <dd className="mt-1">{yes(rep.adminPassword)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">{t("bios.col.powerOn")}</dt>
                <dd className="mt-1">{yes(rep.powerOnPassword)}</dd>
              </div>
              <div>
                <dt className="text-xs text-muted">{t("bios.col.policy")}</dt>
                <dd className="mt-1">
                  <Link to="/device-management?tab=policies" className="hover:opacity-80">
                    <PolicyBadge mode={data.policy.mode} />
                  </Link>
                  <div className="mt-0.5 text-xs text-muted">{data.policy.groupName}</div>
                </dd>
              </div>
              <div>
                <dt className="text-xs text-muted">{t("bios.col.bios")}</dt>
                <dd className="mt-1 break-all">{device.hardware?.bios || "–"}</dd>
              </div>
            </dl>
            {rep.pendingReboot && <Alert tone="info">{t("bios.device.pendingReboot")}</Alert>}
            {state === "unsupported" && <Alert tone="info">{t("bios.device.unsupportedHint", { vendor: vendorName(rep.vendor) || device.manufacturer || "–" })}</Alert>}
            {state === "unknown" && <Alert tone="warning" title={t("bios.device.unknownTitle")}>{t("bios.device.unknownHint")}</Alert>}
            {state === "open" && !rep.canSetFirst && <Alert tone="info" title={t("bios.device.lenovoTitle")}>{t("bios.device.lenovoHint")}</Alert>}
            {rep.errors && rep.errors.length > 0 && (
              <Alert tone="warning" title={t("bios.device.partial")}>
                <ul className="space-y-0.5 font-mono text-xs break-all">
                  {rep.errors.map((e, i) => (
                    <li key={i}>{e}</li>
                  ))}
                </ul>
              </Alert>
            )}
          </div>
        )}
      </Card>

      {data.canPasswords && data.passwords.length > 0 && (
        <Card title={t("bios.passwords.deviceTitle")} description={t("bios.passwords.deviceHint")}>
          <ul className="-mx-5 -my-5 divide-y divide-line">
            {data.passwords.map((p) => (
              <li key={p.id} className="flex flex-wrap items-center gap-3 px-5 py-3 text-sm">
                <PasswordStateBadge state={p.state} />
                <span className="min-w-0 flex-1">
                  <span className="font-medium">{t(`bios.source.${p.source}`)}</span>
                  <span className="ml-2 text-xs text-muted">
                    {formatDate(p.activatedAt ?? p.createdAt, i18n.language)}
                    {p.retiredAt && ` – ${formatDate(p.retiredAt, i18n.language)}`}
                  </span>
                </span>
                {p.revealedAt && <span className="text-xs text-muted">{t("bios.passwords.revealedBy", { who: p.revealedBy, when: timeAgo(p.revealedAt, i18n.language) })}</span>}
                {p.state !== "failed" && (
                  <Button size="sm" variant="secondary" icon={<Eye className="size-3.5" />} onClick={() => setReveal(p)}>
                    {t("bios.passwords.show")}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </Card>
      )}

      {data.settings.length > 0 && (
        <Card
          title={t("bios.device.groupSettings")}
          description={
            differs > 0
              ? t("bios.device.groupSettingsDiffer", { count: differs, group: data.policy.groupName })
              : t("bios.device.groupSettingsOk", { group: data.policy.groupName })
          }
          actions={
            <>
              <Link to="/device-management?tab=settings" className="text-sm text-primary hover:underline">
                {t("bios.device.groupSettingsEdit")}
              </Link>
              {manage && differs > 0 && (
                <Button size="sm" icon={<SlidersHorizontal className="size-4" />} disabled={open} loading={applying} onClick={applySettings}>
                  {t("bios.device.applySettings")}
                </Button>
              )}
            </>
          }
        >
          <SettingStates states={data.settings} />
        </Card>
      )}

      {rep && rep.settings.length > 0 && (
        <Card
          title={t("bios.settings.title", { count: rep.settings.length })}
          description={t("bios.settings.hint")}
          actions={
            <div className="relative">
              <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted" />
              <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t("bios.settings.search")} className="w-56 pl-8" aria-label={t("bios.settings.search")} />
            </div>
          }
        >
          <div className="-mx-5 -my-5 max-h-[480px] overflow-auto">
            <table className="w-full min-w-[560px] text-sm">
              <thead className="sticky top-0 border-b border-line bg-surface text-left text-xs text-muted">
                <tr>
                  <th className="px-5 py-2.5 font-medium">{t("bios.settings.name")}</th>
                  <th className="px-3 py-2.5 font-medium">{t("bios.settings.value")}</th>
                  <th className="px-5 py-2.5 font-medium">{t("bios.settings.options")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {settings.map((s) => (
                  <tr key={s.name}>
                    <td className="px-5 py-2 font-medium break-all">
                      {s.name}
                      {s.readOnly && (
                        <span className="ml-2">
                          <Badge>{t("bios.settings.readOnly")}</Badge>
                        </span>
                      )}
                    </td>
                    <td className="px-3 py-2 font-mono text-xs break-all">{s.value || <span className="text-muted">–</span>}</td>
                    <td className="px-5 py-2 text-xs break-all text-muted">{s.options?.join(" · ") || "–"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      {data.actions.length > 0 && (
        <Card title={t("bios.device.history")}>
          <ul className="-mx-5 -my-5 divide-y divide-line">
            {data.actions.map((a) => {
              const Icon = actionIcons[a.action];
              return (
                <li key={a.id} className="flex flex-wrap items-center gap-3 px-5 py-3 text-sm">
                  <Icon className="size-4 text-muted" />
                  <span className="flex-1 font-medium">
                    {t(`bios.actions.${a.action}`)}
                    {a.trigger === "policy" && (
                      <span className="ml-2">
                        <Badge>{t("bios.device.byPolicy")}</Badge>
                      </span>
                    )}
                  </span>
                  {a.action === "settings" && a.results.length > 0 && (
                    <span className="text-xs text-muted" title={a.results.filter((r) => !r.ok).map((r) => `${r.name}: ${r.message ?? ""}`).join("\n")}>
                      {t("bios.device.settingsResult", { ok: a.results.filter((r) => r.ok).length, count: a.results.length })}
                    </span>
                  )}
                  {(a.code || a.message) && (
                    <span className="text-xs break-all text-muted">{a.code ? t(`bios.code.${a.code}`, { defaultValue: a.message }) : a.message}</span>
                  )}
                  <span className="text-xs text-muted">
                    {formatDate(a.createdAt, i18n.language)} · {a.requestedBy === "policy" ? t("bios.device.policy") : a.requestedBy}
                  </span>
                  <Badge tone={stateTone[a.state]}>{t(`bios.actionState.${a.state}`)}</Badge>
                </li>
              );
            })}
          </ul>
        </Card>
      )}

      {dialog && (
        <ActionDialog
          deviceId={device.id}
          host={device.hostname}
          action={dialog}
          policy={data.policy}
          online={device.online}
          onClose={() => setDialog(null)}
          onDone={(claimed) => {
            setNotice(t(claimed ? "bios.device.claimed" : device.online ? "bios.device.started" : "bios.device.queued", { action: t(`bios.actions.${dialog}`) }));
            load();
          }}
        />
      )}
      {reveal && (
        <RevealDialog
          password={reveal}
          onClose={() => {
            setReveal(null);
            load();
          }}
          onRotate={
            manage && state === "known"
              ? () => {
                  setReveal(null);
                  setDialog("rotate");
                }
              : undefined
          }
        />
      )}
    </div>
  );
}
