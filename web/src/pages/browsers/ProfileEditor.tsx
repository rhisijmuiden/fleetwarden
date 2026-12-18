import { useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle, ArrowLeft, ChevronRight, Copy, Download, FileJson, Play, Search, Trash2, Upload } from "lucide-react";
import {
  del,
  get,
  post,
  put,
  type ManagedBrowser,
  type BrowserCatalog,
  type BrowserPolicyValue,
  type BrowserProfile,
  type BrowserProfileView,
  type CatalogPolicy,
  type DeviceBrowserState,
} from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Field, Input, Modal, Spinner, Switch, useErrorText } from "../../components/ui";
import { StatusDot, timeAgo } from "../devices/util";
import { ConfigStateBadge, useStateMessage } from "../configurations/util";
import { BrowserMark, ProfileProgress, browserNames, useCatalog } from "./Browsers";
import { PolicyInfo, PolicyRow, valueProblem } from "./editors";
import { quickSections, templates } from "./quick";

type Tab = "quick" | "all" | "settings" | "devices";

function emptyProfile(browser: ManagedBrowser, template: string | null): BrowserProfile {
  const tpl = template === "business" ? templates.business[browser] : {};
  return {
    id: 0,
    name: "",
    description: "",
    browser,
    policies: structuredClone(tpl),
    enabled: true,
    groupIds: [],
    priority: 100,
    revision: 0,
    createdBy: "",
    updatedBy: "",
    createdAt: "",
    updatedAt: "",
    devices: 0,
    applied: 0,
    failed: 0,
    repaired: 0,
  };
}

export function BrowserProfileEditor() {
  const { id } = useParams();
  const [params] = useSearchParams();
  const { t } = useTranslation();
  const navigate = useNavigate();
  const errorText = useErrorText();
  const { can } = useAuth();
  const manage = can("config.manage");
  const [p, setP] = useState<BrowserProfile | null>(null);
  const [saved, setSaved] = useState<string>("");
  const [devices, setDevices] = useState<DeviceBrowserState[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [tab, setTab] = useState<Tab>("quick");
  const [info, setInfo] = useState<CatalogPolicy | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [importing, setImporting] = useState(false);
  const catalog = useCatalog(p?.browser);

  useEffect(() => {
    if (id) {
      get<BrowserProfileView>(`/browsers/profiles/${id}`)
        .then((v) => {
          setP(v.profile);
          setSaved(JSON.stringify(v.profile));
          setDevices(v.devices);
        })
        .catch((e) => setError(errorText(e)));
    } else {
      const b = params.get("browser") === "chrome" ? "chrome" : "edge";
      const fresh = emptyProfile(b, params.get("template"));
      setP(fresh);
      setSaved("");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  // Devices refresh while the tab is open.
  useEffect(() => {
    if (!id || tab !== "devices") return;
    const tick = setInterval(() => {
      get<BrowserProfileView>(`/browsers/profiles/${id}`)
        .then((v) => setDevices(v.devices))
        .catch(() => {});
    }, 10000);
    return () => clearInterval(tick);
  }, [id, tab]);

  const byName = useMemo(() => new Map((catalog?.policies ?? []).map((x) => [x.name, x])), [catalog]);
  if (error && !p) return <Alert tone="danger">{error}</Alert>;
  if (!p || !catalog) return <Spinner />;

  const dirty = JSON.stringify(p) !== saved;
  const count = Object.keys(p.policies).length;
  const setPolicy = (name: string, v: BrowserPolicyValue | undefined) => {
    const next = { ...p.policies };
    if (v === undefined) delete next[name];
    else next[name] = v;
    setP({ ...p, policies: next });
  };
  const problems = Object.entries(p.policies).filter(([n, v]) => {
    const cp = byName.get(n);
    return cp ? valueProblem(cp, v.value) !== null : false;
  });

  const save = async () => {
    setBusy(true);
    setError(null);
    setNotice(null);
    const body = { name: p.name, description: p.description, browser: p.browser, policies: p.policies, enabled: p.enabled, groupIds: p.groupIds, priority: p.priority };
    try {
      if (id) {
        const out = await put<BrowserProfile>(`/browsers/profiles/${id}`, body);
        setP(out);
        setSaved(JSON.stringify(out));
        setNotice(t("browsers.saved"));
      } else {
        const out = await post<BrowserProfile>("/browsers/profiles", body);
        setSaved(JSON.stringify(out));
        navigate(`/browsers/profiles/${out.id}`, { replace: true });
      }
    } catch (e) {
      setError(errorText(e));
      window.scrollTo({ top: 0, behavior: "smooth" });
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    setBusy(true);
    try {
      await del(`/browsers/profiles/${id}`);
      navigate("/browsers");
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  };
  const apply = async () => {
    setBusy(true);
    try {
      const r = await post<{ sent: number }>(`/browsers/profiles/${id}/apply`);
      setNotice(t("browsers.applySent", { count: r.sent }));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  // A copy starts without groups, so it reaches no device until assigned.
  const duplicate = async () => {
    setBusy(true);
    try {
      const out = await post<BrowserProfile>("/browsers/profiles", {
        name: t("browsers.copyName", { name: p.name }),
        description: p.description,
        browser: p.browser,
        policies: p.policies,
        enabled: p.enabled,
        groupIds: [],
        priority: p.priority,
      });
      navigate(`/browsers/profiles/${out.id}`);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const exportJSON = () => {
    const out: Record<string, unknown> = {};
    for (const [n, v] of Object.entries(p.policies)) out[n] = v.value;
    const blob = new Blob([JSON.stringify(out, null, 2)], { type: "application/json" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `${p.browser}-${(p.name || "profile").replace(/[^\w.-]+/g, "_")}.json`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  const tabs: { key: Tab; label: string; hidden?: boolean }[] = [
    { key: "quick", label: t("browsers.tabs.quick") },
    { key: "all", label: t("browsers.tabs.all", { count }) },
    { key: "settings", label: t("browsers.tabs.settings") },
    { key: "devices", label: t("browsers.tabs.devices", { count: devices.length }), hidden: !id },
  ];

  return (
    <div className="space-y-6 pb-20">
      <Link to="/browsers" className="inline-flex items-center gap-1.5 text-sm text-muted hover:text-fg">
        <ArrowLeft className="size-4" /> {t("browsers.title")}
      </Link>
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex items-center gap-4">
          <BrowserMark browser={p.browser} size="lg" />
          <div>
            <h1 className="text-2xl font-semibold tracking-tight">{p.name || t("browsers.new")}</h1>
            <p className="text-sm text-muted">
              {browserNames[p.browser]} · {t("browsers.policyCount", { count })}
              {id ? ` · ${t("browsers.revision", { n: p.revision })}` : ""}
            </p>
          </div>
          {id && (
            <div className="ml-4 hidden border-l border-line pl-6 md:block">
              <ProfileProgress p={p} />
            </div>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-1">
          {manage && (
            <Button variant="ghost" size="sm" icon={<Upload className="size-4" />} onClick={() => setImporting(true)}>
              {t("browsers.import.button")}
            </Button>
          )}
          <Button variant="ghost" size="sm" icon={<Download className="size-4" />} onClick={exportJSON}>
            {t("browsers.export")}
          </Button>
          {id && manage && (
            <>
              <Button variant="ghost" size="sm" icon={<Copy className="size-4" />} onClick={duplicate}>
                {t("browsers.duplicate")}
              </Button>
              <Button variant="secondary" size="sm" icon={<Play className="size-4" />} loading={busy} disabled={dirty} onClick={apply}>
                {t("browsers.applyNow")}
              </Button>
              <Button variant="ghost" size="sm" icon={<Trash2 className="size-4" />} onClick={() => setConfirm(true)}>
                {t("common.delete")}
              </Button>
            </>
          )}
        </div>
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}

      <nav className="flex gap-6 border-b border-line">
        {tabs
          .filter((x) => !x.hidden)
          .map((x) => (
            <button
              key={x.key}
              type="button"
              onClick={() => setTab(x.key)}
              className={`-mb-px border-b-2 px-1 pb-2.5 text-sm font-medium ${tab === x.key ? "border-primary text-primary" : "border-transparent text-muted hover:text-fg"}`}
            >
              {x.label}
            </button>
          ))}
      </nav>

      {tab === "quick" && (
        <div className="grid gap-6 2xl:grid-cols-2">
          {quickSections.map((s) => {
            const pols = s.policies[p.browser].map((n) => byName.get(n)).filter((x): x is CatalogPolicy => !!x);
            if (pols.length === 0) return null;
            const Icon = s.icon;
            return (
              <Card
                key={s.key}
                title={
                  <span className="flex items-center gap-2">
                    <span className="grid size-7 place-items-center rounded-lg bg-primary/10 text-primary">
                      <Icon className="size-4" />
                    </span>
                    {t(`browsers.quick.${s.key}.title`)}
                  </span>
                }
                description={t(`browsers.quick.${s.key}.${p.browser === "chrome" && s.key === "favorites" ? "hintChrome" : "hint"}`)}
              >
                <div className="space-y-2">
                  {pols.map((cp) => (
                    <PolicyRow key={cp.name} browser={p.browser} policy={cp} value={p.policies[cp.name]} disabled={!manage} onInfo={setInfo} onChange={(v) => setPolicy(cp.name, v)} />
                  ))}
                </div>
              </Card>
            );
          })}
        </div>
      )}

      {tab === "all" && <AllPolicies catalog={catalog} browser={p.browser} profile={p} manage={manage} onChange={setPolicy} onInfo={setInfo} />}

      {tab === "settings" && <SettingsTab p={p} manage={manage} onChange={(patch) => setP({ ...p, ...patch })} />}

      {tab === "devices" && <DevicesTab devices={devices} />}

      {manage && (dirty || !id) && (
        <div className="fixed right-0 bottom-0 left-0 z-30 border-t border-line bg-surface/90 backdrop-blur lg:left-64">
          <div className="mx-auto flex w-full max-w-[160rem] flex-wrap items-center justify-between gap-3 px-6 py-3">
            <p className="flex items-center gap-2 text-sm text-muted">
              {problems.length > 0 ? (
                <span className="flex items-center gap-1.5 text-danger">
                  <AlertTriangle className="size-4" /> {t("browsers.problems", { count: problems.length })}
                </span>
              ) : !p.name.trim() ? (
                <span className="text-warning">{t("browsers.needName")}</span>
              ) : (
                t("browsers.unsaved")
              )}
            </p>
            <div className="flex gap-2">
              <Button variant="secondary" onClick={() => (id ? (setP(JSON.parse(saved)), setError(null)) : navigate("/browsers"))}>
                {id ? t("browsers.discard") : t("common.cancel")}
              </Button>
              <Button loading={busy} disabled={problems.length > 0 || !p.name.trim()} onClick={save}>
                {t("common.save")}
              </Button>
            </div>
          </div>
        </div>
      )}

      <PolicyInfo browser={p.browser} policy={info} onClose={() => setInfo(null)} />
      <ImportDialog
        open={importing}
        browser={p.browser}
        known={byName}
        onClose={() => setImporting(false)}
        onImport={(pols) => {
          setP({ ...p, policies: { ...p.policies, ...pols } });
          setImporting(false);
          setTab("all");
        }}
      />
      <Modal
        open={confirm}
        onClose={() => setConfirm(false)}
        title={t("browsers.deleteTitle")}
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
        <p className="text-sm">{t("browsers.deleteText", { name: p.name })}</p>
      </Modal>
    </div>
  );
}

// ---- all policies: the Group Policy tree with search ----

function AllPolicies({
  catalog,
  browser,
  profile,
  manage,
  onChange,
  onInfo,
}: {
  catalog: BrowserCatalog;
  browser: ManagedBrowser;
  profile: BrowserProfile;
  manage: boolean;
  onChange: (n: string, v: BrowserPolicyValue | undefined) => void;
  onInfo: (p: CatalogPolicy) => void;
}) {
  const { t } = useTranslation();
  const [query, setQuery] = useState("");
  const [cat, setCat] = useState<string>("__configured");
  const [showDeprecated, setShowDeprecated] = useState(false);
  const [limit, setLimit] = useState(60);

  // Category tree: the root ("Microsoft Edge") is folded away.
  const roots = catalog.categories.filter((c) => !c.parent);
  const rootIDs = new Set(roots.map((c) => c.id));
  const children = (pid: string) => catalog.categories.filter((c) => c.parent === pid).sort((a, b) => a.name.localeCompare(b.name));
  const top = roots.flatMap((r) => children(r.id));
  const below = (id: string): Set<string> => {
    const out = new Set([id]);
    for (const c of children(id)) for (const x of below(c.id)) out.add(x);
    return out;
  };
  const configured = (cid: string) => {
    const ids = below(cid);
    return catalog.policies.filter((x) => ids.has(x.category) && profile.policies[x.name]).length;
  };

  const custom = Object.keys(profile.policies).filter((n) => !catalog.policies.some((x) => x.name === n));
  const q = query.trim().toLowerCase();
  const shown = useMemo(() => {
    const ids = cat === "__configured" || cat === "__all" ? null : below(cat);
    return catalog.policies.filter((x) => {
      if (q) return x.name.toLowerCase().includes(q) || x.caption.toLowerCase().includes(q);
      if (cat === "__configured") return !!profile.policies[x.name];
      if (ids && !ids.has(x.category) && !(rootIDs.has(x.category) && cat === "__general")) return false;
      if (!showDeprecated && x.deprecated && !profile.policies[x.name]) return false;
      return true;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalog, q, cat, showDeprecated, profile.policies]);
  useEffect(() => setLimit(60), [q, cat]);

  const catBtn = (key: string, label: string, n?: number, depth = 0) => (
    <button
      key={key}
      type="button"
      onClick={() => {
        setCat(key);
        setQuery("");
      }}
      style={{ paddingLeft: 12 + depth * 14 }}
      className={`flex w-full items-center gap-2 rounded-md py-1.5 pr-2 text-left text-sm ${cat === key && !q ? "bg-primary/10 font-medium text-primary" : "text-muted hover:bg-surface-muted hover:text-fg"}`}
    >
      <span className="min-w-0 flex-1 truncate" title={label}>
        {label}
      </span>
      {n ? <span className="rounded-full bg-primary px-1.5 text-[10px] leading-4 font-semibold text-primary-contrast">{n}</span> : null}
    </button>
  );
  const tree = (id: string, depth: number): React.ReactNode[] =>
    children(id).flatMap((c) => [catBtn(c.id, c.name, configured(c.id), depth), ...(cat === c.id || below(c.id).has(cat) ? tree(c.id, depth + 1) : [])]);
  const generalCount = catalog.policies.filter((x) => rootIDs.has(x.category)).length;

  return (
    <div className="grid gap-6 lg:grid-cols-[300px_1fr]">
      <Card className="h-fit lg:sticky lg:top-4">
        <div className="-mx-2 max-h-[70vh] space-y-0.5 overflow-y-auto">
          {catBtn("__configured", t("browsers.all.configured"), Object.keys(profile.policies).length)}
          {catBtn("__all", t("browsers.all.everything"))}
          {generalCount > 0 && catBtn("__general", t("browsers.all.general"))}
          <div className="my-2 border-t border-line" />
          {top.flatMap((c) => [catBtn(c.id, c.name, configured(c.id)), ...(cat === c.id || below(c.id).has(cat) ? tree(c.id, 1) : [])])}
        </div>
      </Card>
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-3">
          <div className="relative min-w-64 flex-1">
            <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted" />
            <Input className="pl-9" placeholder={t("browsers.all.search", { count: catalog.policies.length })} value={query} onChange={(e) => setQuery(e.target.value)} />
          </div>
          <label className="flex items-center gap-2 text-sm text-muted">
            <input type="checkbox" className="accent-primary" checked={showDeprecated} onChange={(e) => setShowDeprecated(e.target.checked)} />
            {t("browsers.all.showDeprecated")}
          </label>
        </div>
        {cat === "__configured" && !q && shown.length === 0 && custom.length === 0 && (
          <div className="rounded-xl border border-dashed border-line p-10 text-center text-sm text-muted">{t("browsers.all.noneConfigured")}</div>
        )}
        <div className="space-y-2">
          {shown.slice(0, limit).map((cp) => (
            <PolicyRow key={cp.name} browser={browser} policy={cp} value={profile.policies[cp.name]} disabled={!manage} onInfo={onInfo} onChange={(v) => onChange(cp.name, v)} />
          ))}
        </div>
        {shown.length > limit && (
          <div className="flex justify-center">
            <Button variant="secondary" onClick={() => setLimit(limit + 100)}>
              {t("browsers.all.more", { count: shown.length - limit })}
            </Button>
          </div>
        )}
        {(cat === "__configured" || q) && custom.length > 0 && (
          <Card title={t("browsers.all.custom")} description={t("browsers.all.customHint")}>
            <div className="space-y-2">
              {custom.map((n) => (
                <div key={n} className="flex items-center gap-3 rounded-lg border border-line px-4 py-2.5 text-sm">
                  <code className="font-mono">{n}</code>
                  <code className="min-w-0 flex-1 truncate font-mono text-xs text-muted">{JSON.stringify(profile.policies[n].value)}</code>
                  {manage && (
                    <button type="button" className="text-muted hover:text-danger" title={t("common.delete")} onClick={() => onChange(n, undefined)}>
                      <Trash2 className="size-4" />
                    </button>
                  )}
                </div>
              ))}
            </div>
          </Card>
        )}
      </div>
    </div>
  );
}

// ---- settings and assignment ----

function SettingsTab({ p, manage, onChange }: { p: BrowserProfile; manage: boolean; onChange: (patch: Partial<BrowserProfile>) => void }) {
  const { t } = useTranslation();
  const groups = useGroups();
  const toggle = (v: number, on: boolean) => (on ? [...p.groupIds, v] : p.groupIds.filter((x) => x !== v));
  return (
    <div className="grid gap-6 xl:grid-cols-2">
      <Card title={t("browsers.settings.general")}>
        <div className="space-y-4">
          <Field label={t("browsers.settings.name")}>{(fid) => <Input id={fid} value={p.name} disabled={!manage} maxLength={100} onChange={(e) => onChange({ name: e.target.value })} />}</Field>
          <Field label={t("browsers.settings.description")}>
            {(fid) => <Input id={fid} value={p.description} disabled={!manage} maxLength={2000} onChange={(e) => onChange({ description: e.target.value })} />}
          </Field>
          <Field label={t("browsers.settings.priority")} hint={t("browsers.settings.priorityHint")}>
            {(fid) => <Input id={fid} type="number" className="max-w-32" min={0} max={10000} value={p.priority} disabled={!manage} onChange={(e) => onChange({ priority: Number(e.target.value) || 0 })} />}
          </Field>
          <Switch checked={p.enabled} onChange={(enabled) => manage && onChange({ enabled })} label={t("browsers.settings.enabled")} description={t("browsers.settings.enabledHint")} />
        </div>
      </Card>
      <Card title={t("browsers.settings.assign")} description={t("browsers.settings.assignHint")}>
        <div className="grid max-h-80 gap-0.5 overflow-y-auto">
          {(groups ?? []).map((g) => (
            <label key={g.id} className={`flex items-center gap-3 rounded-md px-2 py-2 text-sm ${manage ? "cursor-pointer hover:bg-surface-muted" : ""}`}>
              <input type="checkbox" className="size-4 accent-primary" checked={p.groupIds.includes(g.id)} disabled={!manage} onChange={(e) => onChange({ groupIds: toggle(g.id, e.target.checked) })} />
              <span className="flex-1 truncate">{g.name}</span>
              <span className="text-xs text-muted tabular-nums">{g.deviceCount}</span>
            </label>
          ))}
        </div>
        {p.groupIds.length === 0 && <p className="mt-2 text-xs text-warning">{t("browsers.settings.noGroupsHint")}</p>}
      </Card>
      <Card title={t("browsers.settings.howTitle")} className="xl:col-span-2">
        <ul className="grid gap-3 text-sm text-muted md:grid-cols-3">
          {(["how1", "how2", "how3"] as const).map((k) => (
            <li key={k} className="flex gap-2">
              <ChevronRight className="mt-0.5 size-4 shrink-0 text-primary" />
              {t(`browsers.settings.${k}`)}
            </li>
          ))}
        </ul>
      </Card>
    </div>
  );
}

// ---- devices ----

export function DevicesTab({ devices }: { devices: DeviceBrowserState[] }) {
  const { t, i18n } = useTranslation();
  const stateMessage = useStateMessage();
  if (devices.length === 0) return <Card><p className="py-6 text-center text-sm text-muted">{t("browsers.devices.none")}</p></Card>;
  return (
    <Card>
      <div className="-m-5 overflow-x-auto">
        <table className="w-full min-w-[760px] text-sm">
          <thead className="border-b border-line text-left text-xs text-muted uppercase">
            <tr>
              <th className="px-5 py-3 font-medium">{t("browsers.devices.device")}</th>
              <th className="px-3 py-3 font-medium">{t("browsers.devices.state")}</th>
              <th className="px-3 py-3 font-medium">{t("browsers.devices.message")}</th>
              <th className="px-5 py-3 font-medium">{t("browsers.devices.checked")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {devices.map((d) => {
              const st = d.state !== "pending" && d.state !== "disabled" && d.revision < d.currentRevision ? "pending" : d.state;
              return (
                <tr key={d.deviceId}>
                  <td className="px-5 py-3">
                    <span className="flex items-center gap-2">
                      <StatusDot online={d.online} />
                      <Link to={`/devices/${d.deviceId}`} className="font-medium hover:text-primary">
                        {d.hostname}
                      </Link>
                      <Badge>{d.platform}</Badge>
                      {!d.domainJoined && d.platform === "windows" && (
                        <span title={t("browsers.devices.notDomainHint")} className="text-xs text-warning">
                          {t("browsers.devices.notDomain")}
                        </span>
                      )}
                    </span>
                  </td>
                  <td className="px-3 py-3">
                    <span className="flex items-center gap-1.5">
                      <ConfigStateBadge state={st} />
                      {d.repairedTotal > 0 && (
                        <span className="inline-flex items-center gap-1 text-xs text-warning" title={t("browsers.devices.repairedHint")}>
                          <AlertTriangle className="size-3.5" /> {t("browsers.devices.repaired", { count: d.repairedTotal })}
                        </span>
                      )}
                    </span>
                  </td>
                  <td className="max-w-[340px] px-3 py-3 text-muted">
                    <div className="truncate" title={stateMessage(d)}>
                      {stateMessage(d) || "–"}
                    </div>
                  </td>
                  <td className="px-5 py-3 whitespace-nowrap text-muted">{d.reportedAt ? timeAgo(d.reportedAt, i18n.language) : "–"}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

// ---- import ----

// parseImport reads {Name: value}, a chrome://policy or edge://policy
// export, or a .reg-free JSON file made by "Export".
export function parseImport(text: string): Record<string, unknown> {
  const doc = JSON.parse(text);
  if (!doc || typeof doc !== "object" || Array.isArray(doc)) throw new Error("object");
  const pv = (doc as { policyValues?: Record<string, { policies?: Record<string, { value: unknown }> }> }).policyValues;
  if (pv) {
    const out: Record<string, unknown> = {};
    for (const scope of Object.values(pv)) for (const [n, v] of Object.entries(scope.policies ?? {})) out[n] = v.value;
    return out;
  }
  return doc as Record<string, unknown>;
}

function ImportDialog({
  open,
  browser,
  known,
  onClose,
  onImport,
}: {
  open: boolean;
  browser: ManagedBrowser;
  known: Map<string, CatalogPolicy>;
  onClose: () => void;
  onImport: (p: Record<string, BrowserPolicyValue>) => void;
}) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const parsed = useMemo(() => {
    if (!text.trim()) return null;
    try {
      setErr(null);
      return parseImport(text);
    } catch {
      setErr(t("browsers.import.invalid"));
      return null;
    }
  }, [text, t]);
  const names = Object.keys(parsed ?? {});
  const unknown = names.filter((n) => !known.has(n));
  const file = async (f: File | undefined) => f && setText(await f.text());
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("browsers.import.title", { browser: browserNames[browser] })}
      wide
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button
            disabled={!parsed || names.length === 0}
            onClick={() => {
              const out: Record<string, BrowserPolicyValue> = {};
              for (const [n, v] of Object.entries(parsed ?? {})) out[n] = { value: v, level: "mandatory" };
              onImport(out);
              setText("");
            }}
          >
            {t("browsers.import.apply", { count: names.length })}
          </Button>
        </>
      }
    >
      <div className="space-y-3 text-sm">
        <p className="text-muted">{t("browsers.import.hint")}</p>
        <label className="inline-flex cursor-pointer items-center gap-2 text-primary hover:underline">
          <FileJson className="size-4" /> {t("browsers.import.file")}
          <input type="file" accept=".json,application/json" className="hidden" onChange={(e) => file(e.target.files?.[0])} />
        </label>
        <textarea className="h-48 w-full rounded-md border border-line bg-surface p-2.5 font-mono text-xs" spellCheck={false} value={text} placeholder='{"HomepageLocation": "https://intranet"}' onChange={(e) => setText(e.target.value)} />
        {err && <p className="text-danger">{err}</p>}
        {unknown.length > 0 && <p className="text-warning">{t("browsers.import.unknown", { names: unknown.join(", ") })}</p>}
      </div>
    </Modal>
  );
}
