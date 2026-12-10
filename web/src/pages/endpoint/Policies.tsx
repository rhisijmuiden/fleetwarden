import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeft, CheckCircle2, Circle, Pencil, Play, Plus, Search, ShieldPlus, Trash2, XCircle } from "lucide-react";
import { del, get, post, type EndpointPolicy, type EndpointPolicyList, type EndpointPolicyView, type PolicyDeviceState } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Input, Modal, PageHeader, Spinner, formatDate, useErrorText } from "../../components/ui";
import { PlatformBadge } from "../devices/util";
import { stepDef, stepDefs, templates } from "./steps";

// Endpoint Management: policies made with the wizard. Each policy becomes
// configurations and a profile that agents apply and keep in place.

// stepOrder sorts steps as the wizard shows them.
const stepOrder = (k: string) => {
  const i = stepDefs.findIndex((s) => s.key === k);
  return i < 0 ? 99 : i;
};

export function StepChips({ p }: { p: EndpointPolicy }) {
  const { t } = useTranslation();
  const keys = Object.keys(p.answers).sort((a, b) => stepOrder(a) - stepOrder(b));
  if (keys.length === 0) return <span className="text-xs text-muted">{t("endpoint.stepsHidden", { count: p.configIds.length })}</span>;
  return (
    <div className="flex max-w-[360px] flex-wrap gap-1.5">
      {keys.map((k) => {
        const Icon = stepDef(k)?.icon ?? ShieldPlus;
        return (
          <span key={k} className="inline-flex items-center gap-1 rounded-sm bg-primary/10 px-1.5 py-0.5 text-xs font-medium text-primary">
            <Icon className="size-3.5" /> {t(`endpoint.steps.${k}.title`, { defaultValue: k })}
          </span>
        );
      })}
    </div>
  );
}

// Compliance shows how many target devices have the whole policy applied.
export function Compliance({ p }: { p: EndpointPolicy }) {
  const { t } = useTranslation();
  if (p.devices === 0) return <span className="text-xs text-muted">{t("endpoint.noDevices")}</span>;
  const pct = (n: number) => `${(100 * n) / p.devices}%`;
  return (
    <div className="w-40 space-y-1">
      <div className="flex h-1.5 overflow-hidden rounded-full bg-line">
        <span className="bg-success" style={{ width: pct(p.compliant) }} />
        <span className="bg-danger" style={{ width: pct(p.failed) }} />
      </div>
      <p className="text-xs text-muted tabular-nums">{t("endpoint.compliantOf", { compliant: p.compliant, devices: p.devices })}</p>
    </div>
  );
}

export function EndpointPolicies() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const { can } = useAuth();
  const manage = can("config.manage");
  const groups = useGroups();
  const [list, setList] = useState<EndpointPolicyList | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  useEffect(() => {
    get<EndpointPolicyList>("/endpoint/policies")
      .then(setList)
      .catch((e) => setError(errorText(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const groupName = (id: number) => groups?.find((g) => g.id === id)?.name ?? `#${id}`;
  const items = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return (list?.items ?? []).filter((p) => !f || p.name.toLowerCase().includes(f) || p.description.toLowerCase().includes(f));
  }, [list, filter]);
  const totals = useMemo(() => {
    const all = list?.items ?? [];
    return { policies: all.length, compliant: all.reduce((n, p) => n + p.compliant, 0), devices: all.reduce((n, p) => n + p.devices, 0), failed: all.reduce((n, p) => n + p.failed, 0) };
  }, [list]);

  const newButton = manage && (
    <Link to="/endpoint-management/new">
      <Button icon={<Plus className="size-4" />}>{t("endpoint.new")}</Button>
    </Link>
  );

  return (
    <div className="space-y-6">
      <PageHeader title={t("endpoint.title")} description={t("endpoint.subtitle")} actions={newButton} />
      {error && <Alert tone="danger">{error}</Alert>}
      {!list ? (
        <Spinner />
      ) : list.items.length === 0 ? (
        <Card>
          <div className="flex flex-col items-center gap-4 py-10 text-center">
            <span className="grid size-14 place-items-center rounded-2xl bg-primary/10 text-primary">
              <ShieldPlus className="size-7" />
            </span>
            <div>
              <p className="text-lg font-semibold">{t("endpoint.emptyTitle")}</p>
              <p className="mx-auto mt-1 max-w-lg text-sm text-muted">{t("endpoint.emptyText")}</p>
            </div>
            {manage && (
              <div className="grid w-full max-w-4xl gap-3 pt-2 sm:grid-cols-2 lg:grid-cols-4">
                {templates
                  .filter((tp) => tp.key !== "blank")
                  .map((tp) => (
                    <Link
                      key={tp.key}
                      to={`/endpoint-management/new?template=${tp.key}`}
                      className="group rounded-xl border border-line p-4 text-left transition-all hover:-translate-y-0.5 hover:border-primary hover:shadow-card"
                    >
                      <tp.icon className="size-5 text-primary" />
                      <p className="mt-2 text-sm font-medium">{t(`endpoint.templates.${tp.key}.title`)}</p>
                      <p className="mt-0.5 text-xs text-muted">{t(`endpoint.templates.${tp.key}.text`)}</p>
                    </Link>
                  ))}
              </div>
            )}
          </div>
        </Card>
      ) : (
        <>
          <div className="grid gap-4 sm:grid-cols-4">
            {[
              { label: t("endpoint.stats.policies"), value: totals.policies },
              { label: t("endpoint.stats.assignments"), value: totals.devices },
              { label: t("endpoint.stats.compliant"), value: totals.compliant, tone: "text-success" },
              { label: t("endpoint.stats.failed"), value: totals.failed, tone: totals.failed ? "text-danger" : "" },
            ].map((s) => (
              <div key={s.label} className="rounded-lg border border-line bg-surface px-5 py-4 shadow-card">
                <p className="text-xs text-muted">{s.label}</p>
                <p className={`mt-1 text-2xl font-semibold tabular-nums ${s.tone ?? ""}`}>{s.value}</p>
              </div>
            ))}
          </div>
          <Card>
            <div className="space-y-4">
              <div className="relative max-w-sm">
                <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted" />
                <Input className="pl-9" placeholder={t("endpoint.search")} value={filter} onChange={(e) => setFilter(e.target.value)} aria-label={t("endpoint.search")} />
              </div>
              <div className="-mx-5 -mb-5 overflow-x-auto">
                <table className="w-full min-w-[900px] text-sm">
                  <thead className="border-y border-line text-left text-xs text-muted uppercase">
                    <tr>
                      <th className="px-5 py-3 font-medium">{t("endpoint.cols.name")}</th>
                      <th className="px-3 py-3 font-medium">{t("endpoint.cols.steps")}</th>
                      <th className="px-3 py-3 font-medium">{t("endpoint.cols.groups")}</th>
                      <th className="px-3 py-3 font-medium">{t("endpoint.cols.compliance")}</th>
                      <th className="px-5 py-3 font-medium">{t("endpoint.cols.changed")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line">
                    {items.map((p) => (
                      <tr key={p.id} className="hover:bg-surface-muted/50">
                        <td className="px-5 py-3">
                          <div className="flex items-center gap-2">
                            <Link to={`/endpoint-management/${p.id}`} className="font-medium hover:text-primary">
                              {p.name}
                            </Link>
                            <PlatformBadge platform={p.platform} />
                            {p.deviceKind && <Badge tone="primary">{t(`endpoint.kinds.${p.deviceKind}`)}</Badge>}
                            {!p.enabled && <Badge>{t("endpoint.disabled")}</Badge>}
                          </div>
                          {p.description && <p className="mt-0.5 max-w-sm truncate text-xs text-muted">{p.description}</p>}
                        </td>
                        <td className="px-3 py-3">
                          <StepChips p={p} />
                        </td>
                        <td className="max-w-[200px] px-3 py-3 text-muted">
                          <div className="truncate">{p.groupIds.length ? p.groupIds.map(groupName).join(", ") : <span className="text-warning">{t("endpoint.noGroups")}</span>}</div>
                        </td>
                        <td className="px-3 py-3">
                          <Compliance p={p} />
                        </td>
                        <td className="px-5 py-3 whitespace-nowrap text-muted">
                          <div>{formatDate(p.updatedAt, i18n.language)}</div>
                          <div className="text-xs">{p.updatedBy || p.createdBy}</div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          </Card>
        </>
      )}
    </div>
  );
}

const stateIcon: Record<PolicyDeviceState["state"], { icon: typeof Circle; tone: string }> = {
  compliant: { icon: CheckCircle2, tone: "text-success" },
  failed: { icon: XCircle, tone: "text-danger" },
  pending: { icon: Circle, tone: "text-muted" },
  disabled: { icon: Circle, tone: "text-muted" },
};

export function EndpointPolicyDetail() {
  const { id } = useParams();
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const errorText = useErrorText();
  const { can } = useAuth();
  const manage = can("config.manage");
  const groups = useGroups();
  const [view, setView] = useState<EndpointPolicyView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const load = useCallback(() => {
    get<EndpointPolicyView>(`/endpoint/policies/${id}`)
      .then(setView)
      .catch((e) => setError(errorText(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);
  useEffect(load, [load]);
  if (error && !view) return <Alert tone="danger">{error}</Alert>;
  if (!view) return <Spinner />;
  const p = view.policy;
  const groupName = (gid: number) => groups?.find((g) => g.id === gid)?.name ?? `#${gid}`;

  const apply = async () => {
    setBusy(true);
    setError(null);
    try {
      const r = await post<{ sent: number }>(`/endpoint/policies/${id}/apply`);
      setNotice(t("endpoint.applySent", { count: r.sent }));
      setTimeout(load, 3000);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    setBusy(true);
    try {
      await del(`/endpoint/policies/${id}`);
      navigate("/endpoint-management");
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };

  return (
    <div className="space-y-6">
      <Link to="/endpoint-management" className="inline-flex items-center gap-1.5 text-sm text-muted hover:text-fg">
        <ArrowLeft className="size-4" /> {t("endpoint.title")}
      </Link>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">{p.name}</h1>
          {p.description && <p className="mt-1 text-sm text-muted">{p.description}</p>}
          <div className="mt-2 flex flex-wrap items-center gap-2 text-sm text-muted">
            <PlatformBadge platform={p.platform} />
            {p.deviceKind && <Badge tone="primary">{t(`endpoint.kinds.${p.deviceKind}`)}</Badge>}
            {!p.enabled && <Badge>{t("endpoint.disabled")}</Badge>}
            <span>{p.groupIds.length ? p.groupIds.map(groupName).join(", ") : t("endpoint.noGroups")}</span>
          </div>
        </div>
        {manage && (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" icon={<Play className="size-4" />} loading={busy} onClick={apply} disabled={!p.enabled || p.devices === 0}>
              {t("endpoint.applyNow")}
            </Button>
            <Link to={`/endpoint-management/${id}/edit`}>
              <Button variant="secondary" icon={<Pencil className="size-4" />}>
                {t("endpoint.editWizard")}
              </Button>
            </Link>
            <Button variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => setConfirm(true)}>
              {t("common.delete")}
            </Button>
          </div>
        )}
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}
      {p.repaired > 0 && <Alert tone="warning" title={t("endpoint.repairedTitle", { count: p.repaired })}>{t("configs.repairedHint")}</Alert>}

      <div className="grid gap-4 sm:grid-cols-4">
        {[
          { label: t("endpoint.stats.targets"), value: p.devices },
          { label: t("endpoint.stats.compliant"), value: p.compliant, tone: "text-success" },
          { label: t("endpoint.stats.failed"), value: p.failed, tone: p.failed ? "text-danger" : "" },
          { label: t("endpoint.stats.repaired"), value: p.repaired, tone: p.repaired ? "text-warning" : "" },
        ].map((s) => (
          <div key={s.label} className="rounded-lg border border-line bg-surface px-5 py-4 shadow-card">
            <p className="text-xs text-muted">{s.label}</p>
            <p className={`mt-1 text-2xl font-semibold tabular-nums ${s.tone ?? ""}`}>{s.value}</p>
          </div>
        ))}
      </div>

      <div className="grid gap-6 xl:grid-cols-[360px_1fr]">
        <Card title={t("endpoint.contents")}>
          {Object.keys(p.answers).length === 0 ? (
            <p className="text-sm text-muted">{t("endpoint.stepsHidden", { count: p.configIds.length })}</p>
          ) : (
            <ol className="space-y-4">
              {Object.entries(p.answers)
                .sort(([a], [b]) => stepOrder(a) - stepOrder(b))
                .map(([k, v]) => {
                const def = stepDef(k);
                const Icon = def?.icon ?? ShieldPlus;
                const lines = def?.summary(v, t) ?? [];
                return (
                  <li key={k} className="flex gap-3">
                    <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                      <Icon className="size-4" />
                    </span>
                    <div className="min-w-0">
                      <p className="text-sm font-medium">{t(`endpoint.steps.${k}.title`, { defaultValue: k })}</p>
                      {lines.length > 0 && <p className="text-xs text-muted">{lines.join(" · ")}</p>}
                    </div>
                  </li>
                );
              })}
            </ol>
          )}
          <p className="mt-4 border-t border-line pt-3 text-xs text-muted">
            {t("endpoint.madeOf", { count: p.configIds.length })}{" "}
            {p.profileId && (
              <Link to={`/configurations/profiles/${p.profileId}`} className="text-primary hover:underline">
                {t("endpoint.openProfile")}
              </Link>
            )}
          </p>
        </Card>
        <Card title={t("endpoint.devices")}>
          {view.devices.length === 0 ? (
            <p className="text-sm text-muted">{p.groupIds.length ? t("endpoint.noDevices") : t("endpoint.noGroupsHint")}</p>
          ) : (
            <div className="-mx-5 -my-5 overflow-x-auto">
              <table className="w-full min-w-[560px] text-sm">
                <thead className="border-b border-line text-left text-xs text-muted uppercase">
                  <tr>
                    <th className="px-5 py-3 font-medium">{t("endpoint.cols.device")}</th>
                    <th className="px-3 py-3 font-medium">{t("endpoint.cols.state")}</th>
                    <th className="px-5 py-3 font-medium">{t("endpoint.cols.reported")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {view.devices.map((d) => {
                    const s = stateIcon[d.state];
                    return (
                      <tr key={d.deviceId} className="align-top hover:bg-surface-muted/50">
                        <td className="px-5 py-3">
                          <Link to={`/devices/${d.deviceId}`} className="inline-flex items-center gap-2 font-medium hover:text-primary">
                            <span className={`size-2 rounded-full ${d.online ? "bg-success" : "bg-line"}`} />
                            {d.hostname}
                          </Link>
                          <p className="text-xs text-muted">{groupName(d.groupId)}</p>
                        </td>
                        <td className="px-3 py-3">
                          <span className={`inline-flex items-center gap-1.5 ${s.tone}`}>
                            <s.icon className="size-4" /> {t(`endpoint.states.${d.state}`)}
                          </span>
                          <p className="text-xs text-muted tabular-nums">{t("endpoint.appliedOf", { applied: d.applied, total: d.total })}</p>
                          {d.message && <p className="mt-1 max-w-md text-xs whitespace-pre-line text-muted">{d.message}</p>}
                        </td>
                        <td className="px-5 py-3 whitespace-nowrap text-muted">{formatDate(d.reportedAt, i18n.language)}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      </div>

      <Modal
        open={confirm}
        onClose={() => setConfirm(false)}
        title={t("endpoint.deleteTitle")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setConfirm(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" loading={busy} onClick={remove}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <p className="text-sm">{t("endpoint.deleteText", { name: p.name })}</p>
      </Modal>
    </div>
  );
}
