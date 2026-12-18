// Updates > Auto-approval: test devices install the automatically approved
// updates first; the rest follows once they installed them without errors.
// Also holds "catch up" for devices that missed their maintenance window.
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { Check, CircleCheck, CircleX, FlaskConical, Hourglass, Plus, Search, Trash2, Users, X } from "lucide-react";
import { get, put, type AutoApproval, type AutoApprovalSettings, type DeviceGroup, type DeviceList, type PatchCategory, type PilotState } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Field, Input, Spinner, Switch, formatDate, useErrorText } from "../../components/ui";
import { StatusDot, timeAgo } from "../devices/util";
import { CategoryBadge } from "./util";

const gateable: PatchCategory[] = ["security", "critical", "cumulative", "definition", "feature", "other"];

const stateTone: Record<PilotState, "primary" | "danger" | "success" | "warning" | "neutral"> = {
  testing: "primary",
  failed: "danger",
  passed: "success",
  fallback: "warning",
  notNeeded: "neutral",
};

export function AutoApprovalTab() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const manage = can("patches.manage");
  const approve = can("patches.approve");
  const [data, setData] = useState<AutoApproval | null>(null);
  const [form, setForm] = useState<AutoApprovalSettings | null>(null);
  const [groups, setGroups] = useState<DeviceGroup[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const [n, setN] = useState(0);

  useEffect(() => {
    get<AutoApproval>("/patches/auto-approval")
      .then((d) => {
        setData(d);
        setForm((f) => f ?? d.settings);
      })
      .catch((e) => setError(errorText(e)));
  }, [n]);
  useEffect(() => {
    get<DeviceGroup[]>("/groups")
      .then(setGroups)
      .catch(() => setGroups([]));
  }, []);

  const dirty = useMemo(() => !!data && !!form && JSON.stringify(data.settings) !== JSON.stringify(form), [data, form]);
  if (error && !data) return <Alert tone="danger">{error}</Alert>;
  if (!data || !form) return <Spinner />;
  const set = (p: Partial<AutoApprovalSettings>) => {
    setSaved(false);
    setForm({ ...form, ...p });
  };
  const save = () => {
    setBusy(true);
    setError(null);
    put<AutoApprovalSettings>("/patches/auto-approval", form)
      .then((s) => {
        setForm(s);
        setSaved(true);
        setN((x) => x + 1);
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };
  const decide = (id: string, d: "approved" | "declined") =>
    put("/patches/decision", { updateId: id, decision: d })
      .then(() => setN((x) => x + 1))
      .catch((e) => setError(errorText(e)));

  const counts = {
    testing: data.updates.filter((u) => u.state === "testing").length,
    released: data.updates.filter((u) => u.released).length,
    failed: data.updates.filter((u) => u.state === "failed").length,
  };
  const noTestDevices = form.testDevices.length === 0 && form.testGroups.length === 0;

  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      {saved && <Alert tone="success">{t("autoApproval.saved")}</Alert>}

      <section className="grid gap-4 rounded-lg border border-line bg-surface p-5 shadow-card md:grid-cols-3">
        {[
          { icon: FlaskConical, key: "step1" },
          { icon: CircleCheck, key: "step2" },
          { icon: Users, key: "step3" },
        ].map(({ icon: Icon, key }, i) => (
          <div key={key} className="flex gap-3">
            <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <Icon className="size-4.5" />
            </span>
            <div>
              <p className="text-sm font-semibold">
                {i + 1}. {t(`autoApproval.how.${key}.title`)}
              </p>
              <p className="mt-0.5 text-sm text-muted">{t(`autoApproval.how.${key}.text`)}</p>
            </div>
          </div>
        ))}
      </section>

      <div className="grid gap-6 xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
        <Card
          title={t("autoApproval.title")}
          description={t("autoApproval.hint")}
          actions={
            manage && (
              <Button onClick={save} loading={busy} disabled={!dirty || (form.enabled && noTestDevices)}>
                {t("common.save")}
              </Button>
            )
          }
        >
          <fieldset disabled={!manage} className="space-y-5">
            <Switch checked={form.enabled} onChange={(v) => set({ enabled: v })} label={t("autoApproval.enabled")} description={t("autoApproval.enabledHint")} />
            {form.enabled && noTestDevices && <Alert tone="warning">{t("autoApproval.needTestDevices")}</Alert>}
            <div>
              <p className="text-sm font-medium">{t("autoApproval.categories")}</p>
              <p className="mb-2 text-xs text-muted">{t("autoApproval.categoriesHint")}</p>
              <div className="flex flex-wrap gap-2">
                {gateable.map((c) => {
                  const active = form.categories.includes(c);
                  return (
                    <button
                      key={c}
                      type="button"
                      aria-pressed={active}
                      onClick={() => set({ categories: active ? form.categories.filter((x) => x !== c) : [...form.categories, c] })}
                      className={`inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-sm transition-colors ${active ? "border-primary/40 bg-primary/10 text-primary" : "border-line text-muted hover:text-fg"}`}
                    >
                      {active && <Check className="size-3.5" />}
                      {t(`patches.categories.${c}`)}
                    </button>
                  );
                })}
              </div>
            </div>
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label={t("autoApproval.minSuccess")} hint={t("autoApproval.minSuccessHint")}>
                {(id) => <Input id={id} type="number" min={1} max={100} value={form.minSuccess} onChange={(e) => set({ minSuccess: Number(e.target.value) || 1 })} />}
              </Field>
              <Field label={t("autoApproval.waitHours")} hint={t("autoApproval.waitHoursHint")}>
                {(id) => <Input id={id} type="number" min={0} max={720} value={form.waitHours} onChange={(e) => set({ waitHours: Math.max(0, Number(e.target.value) || 0) })} />}
              </Field>
              <Field label={t("autoApproval.fallbackDays")} hint={t("autoApproval.fallbackDaysHint")}>
                {(id) => <Input id={id} type="number" min={0} max={90} value={form.fallbackDays} onChange={(e) => set({ fallbackDays: Math.max(0, Number(e.target.value) || 0) })} />}
              </Field>
            </div>
            <Switch checked={form.stopOnFailure} onChange={(v) => set({ stopOnFailure: v })} label={t("autoApproval.stopOnFailure")} description={t("autoApproval.stopOnFailureHint")} />
            <div className="border-t border-line pt-5">
              <Switch checked={form.catchUp} onChange={(v) => set({ catchUp: v })} label={t("autoApproval.catchUp")} description={t("autoApproval.catchUpHint")} />
              {form.catchUp && (
                <div className="mt-3 max-w-xs pl-12">
                  <Field label={t("autoApproval.catchUpHours")} hint={t("autoApproval.catchUpHoursHint")}>
                    {(id) => <Input id={id} type="number" min={1} max={336} value={form.catchUpHours} onChange={(e) => set({ catchUpHours: Number(e.target.value) || 72 })} />}
                  </Field>
                </div>
              )}
            </div>
          </fieldset>
        </Card>

        <Card title={t("autoApproval.testDevices")} description={t("autoApproval.testDevicesHint")}>
          <div className="space-y-4">
            {manage && <DevicePicker exclude={form.testDevices} onAdd={(id) => set({ testDevices: [...form.testDevices, id] })} />}
            {manage && (
              <Field label={t("autoApproval.testGroups")} hint={t("autoApproval.testGroupsHint")}>
                {() => (
                  <div className="flex flex-wrap gap-1.5">
                    {groups.map((g) => {
                      const active = form.testGroups.includes(g.id);
                      return (
                        <button
                          key={g.id}
                          type="button"
                          aria-pressed={active}
                          onClick={() => set({ testGroups: active ? form.testGroups.filter((x) => x !== g.id) : [...form.testGroups, g.id] })}
                          className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs transition-colors ${active ? "border-primary/40 bg-primary/10 text-primary" : "border-line text-muted hover:text-fg"}`}
                        >
                          {active && <Check className="size-3" />}
                          {g.name}
                        </button>
                      );
                    })}
                  </div>
                )}
              </Field>
            )}
            {dirty && <p className="text-xs text-muted">{t("autoApproval.saveToSeeDevices")}</p>}
            {data.testDevices.length === 0 ? (
              <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("autoApproval.noTestDevices")}</p>
            ) : (
              <ul className="divide-y divide-line rounded-md border border-line">
                {data.testDevices.map((d) => {
                  const online = !!d.lastSeenAt && Date.now() - new Date(d.lastSeenAt).getTime() < 3 * 60 * 1000;
                  return (
                    <li key={d.id} className="flex items-center gap-3 px-3 py-2 text-sm">
                      <StatusDot online={online} />
                      <div className="min-w-0 flex-1">
                        <Link to={`/devices/${d.id}?tab=updates`} className="font-medium hover:text-primary">
                          {d.hostname}
                        </Link>
                        <div className="text-xs text-muted">
                          {d.direct ? t("autoApproval.addedByHand") : t("autoApproval.viaGroup", { group: d.groupName })}
                          {" · "}
                          {d.patchScanAt ? t("autoApproval.scanned", { when: timeAgo(d.patchScanAt, i18n.language) }) : t("devices.notScannedYet")}
                        </div>
                      </div>
                      {d.missing > 0 && (
                        <Link to={`/devices/${d.id}?tab=updates`} className="rounded-md bg-warning/10 px-1.5 py-0.5 text-xs font-semibold text-warning tabular-nums">
                          {d.missing}
                        </Link>
                      )}
                      {manage && d.direct && (
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={t("autoApproval.remove")}
                          title={t("autoApproval.remove")}
                          icon={<Trash2 className="size-4" />}
                          onClick={() => set({ testDevices: form.testDevices.filter((x) => x !== d.id) })}
                        />
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
        </Card>
      </div>

      <Card
        title={t("autoApproval.pilot")}
        description={data.settings.enabled ? t("autoApproval.pilotHint") : t("autoApproval.pilotOff")}
        actions={
          <div className="flex flex-wrap gap-2 text-xs">
            <Badge tone="primary">{t("autoApproval.countTesting", { count: counts.testing })}</Badge>
            <Badge tone="success">{t("autoApproval.countReleased", { count: counts.released })}</Badge>
            {counts.failed > 0 && <Badge tone="danger">{t("autoApproval.countFailed", { count: counts.failed })}</Badge>}
          </div>
        }
      >
        {data.updates.length === 0 ? (
          <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("autoApproval.noUpdates")}</p>
        ) : (
          <div className="-mx-5 -my-5 max-h-[70vh] overflow-auto">
            <table className="w-full min-w-[900px] text-sm">
              <thead className="sticky top-0 z-[1] border-b border-line bg-surface text-left text-xs text-muted uppercase">
                <tr>
                  <th className="px-5 py-3 font-medium">{t("patches.update")}</th>
                  <th className="px-3 py-3 font-medium">{t("patches.category")}</th>
                  <th className="px-3 py-3 text-right font-medium">{t("autoApproval.devicesMissing")}</th>
                  <th className="px-3 py-3 font-medium">{t("autoApproval.testResult")}</th>
                  <th className="px-3 py-3 font-medium">{t("autoApproval.rest")}</th>
                  <th className="px-5 py-3 text-right font-medium">
                    <span className="sr-only">{t("common.actions")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {data.updates.map((u) => (
                  <tr key={u.updateId}>
                    <td className="px-5 py-2">
                      <div className="font-medium">{u.title}</div>
                      <div className="text-xs text-muted">{[u.kb, t("autoApproval.firstSeen", { when: timeAgo(u.firstSeenAt, i18n.language) })].filter(Boolean).join(" · ")}</div>
                    </td>
                    <td className="px-3 py-2">
                      <CategoryBadge category={u.category} />
                    </td>
                    <td className="px-3 py-2 text-right tabular-nums">{u.devices}</td>
                    <td className="px-3 py-2">
                      <Badge tone={stateTone[u.state]}>{t(`autoApproval.state.${u.state}`)}</Badge>
                      <div className="mt-0.5 flex gap-2 text-xs text-muted">
                        {u.ok > 0 && (
                          <span className="inline-flex items-center gap-1 text-success">
                            <CircleCheck className="size-3" /> {u.ok}
                          </span>
                        )}
                        {u.failed > 0 && (
                          <span className="inline-flex items-center gap-1 text-danger">
                            <CircleX className="size-3" /> {u.failed}
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="px-3 py-2 whitespace-nowrap">
                      {u.released ? (
                        <span className="text-success">{t("autoApproval.released")}</span>
                      ) : u.releaseAt ? (
                        <span className="inline-flex items-center gap-1 text-muted">
                          <Hourglass className="size-3.5" /> {formatDate(u.releaseAt, i18n.language)}
                        </span>
                      ) : (
                        <span className="text-muted">{t("autoApproval.waiting")}</span>
                      )}
                    </td>
                    <td className="px-5 py-2">
                      {approve && (
                        <div className="flex justify-end gap-1">
                          <Button variant="ghost" size="sm" icon={<Check className="size-4" />} title={t("autoApproval.approveAll")} onClick={() => decide(u.updateId, "approved")}>
                            {t("autoApproval.approveAllShort")}
                          </Button>
                          <Button
                            variant="ghost"
                            size="sm"
                            icon={<X className="size-4" />}
                            aria-label={t("patches.decline")}
                            title={t("patches.decline")}
                            onClick={() => decide(u.updateId, "declined")}
                          />
                        </div>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}

// DevicePicker finds a device by name and adds it as a test device.
function DevicePicker({ exclude, onAdd }: { exclude: string[]; onAdd: (id: string) => void }) {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const [hits, setHits] = useState<DeviceList["items"]>([]);
  useEffect(() => {
    if (q.trim().length < 2) {
      setHits([]);
      return;
    }
    const ctl = new AbortController();
    const timer = setTimeout(() => {
      const p = new URLSearchParams({ search: q.trim(), limit: "8" });
      get<DeviceList>(`/devices?${p}`, ctl.signal)
        .then((l) => setHits(l.items))
        .catch(() => undefined);
    }, 200);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [q]);
  return (
    <div className="relative">
      <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
      <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("autoApproval.addDevice")} aria-label={t("autoApproval.addDevice")} className="pl-9" />
      {hits.length > 0 && (
        <ul className="absolute inset-x-0 top-full z-20 mt-1 max-h-72 overflow-auto rounded-md border border-line bg-surface py-1 shadow-lg">
          {hits.map((d) => {
            const added = exclude.includes(d.id);
            return (
              <li key={d.id}>
                <button
                  type="button"
                  disabled={added}
                  onClick={() => {
                    onAdd(d.id);
                    setQ("");
                  }}
                  className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-sm hover:bg-surface-muted disabled:opacity-50"
                >
                  <StatusDot online={d.online} />
                  <span className="font-medium">{d.hostname}</span>
                  <span className="text-xs text-muted">{d.groupName}</span>
                  <span className="ml-auto text-xs text-muted">{added ? t("autoApproval.alreadyAdded") : <Plus className="size-3.5" />}</span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
