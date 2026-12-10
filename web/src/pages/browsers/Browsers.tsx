import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router";
import { useTranslation } from "react-i18next";
import { CheckCircle2, Globe, MonitorSmartphone, Plus, Search, ShieldCheck, Sparkles, XCircle } from "lucide-react";
import { get, type BrowserCatalog, type ManagedBrowser, type BrowserProfile, type BrowserProfileList } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Input, Modal, PageHeader, Spinner, formatDate, useErrorText } from "../../components/ui";

// Browser module: profiles of Edge and Chrome policies, assigned to device
// groups.

export const browserNames: Record<ManagedBrowser, string> = { edge: "Microsoft Edge", chrome: "Google Chrome" };

// BrowserMark is a neutral mark per browser (no vendor logos).
export function BrowserMark({ browser, size = "md" }: { browser: ManagedBrowser; size?: "sm" | "md" | "lg" }) {
  const dims = { sm: "size-6 text-[10px]", md: "size-9 text-xs", lg: "size-12 text-sm" }[size];
  const tone = browser === "edge" ? "from-sky-500 to-teal-500" : "from-amber-400 via-red-500 to-emerald-500";
  return (
    <span className={`grid shrink-0 place-items-center rounded-xl bg-gradient-to-br ${tone} ${dims} font-bold text-white shadow-sm`} aria-hidden>
      <Globe className={size === "sm" ? "size-3.5" : size === "md" ? "size-5" : "size-6"} />
    </span>
  );
}

const catalogCache = new Map<string, Promise<BrowserCatalog>>();

// useCatalog loads the policy catalog of a browser in the UI language.
export function useCatalog(browser: ManagedBrowser | undefined): BrowserCatalog | null {
  const { i18n } = useTranslation();
  const lang = i18n.language.startsWith("nl") ? "nl" : "en";
  const [cat, setCat] = useState<BrowserCatalog | null>(null);
  useEffect(() => {
    if (!browser) return;
    const key = `${browser}/${lang}`;
    let p = catalogCache.get(key);
    if (!p) {
      p = get<BrowserCatalog>(`/browsers/catalog/${browser}?lang=${lang}`);
      p.catch(() => catalogCache.delete(key));
      catalogCache.set(key, p);
    }
    let live = true;
    p.then((c) => live && setCat(c)).catch(() => {});
    return () => {
      live = false;
    };
  }, [browser, lang]);
  return cat && cat.browser === browser ? cat : null;
}

export function ProfileProgress({ p }: { p: BrowserProfile }) {
  const { t } = useTranslation();
  if (!p.enabled) return <Badge>{t("browsers.disabled")}</Badge>;
  if (p.devices === 0) return <span className="text-xs text-muted">{t("browsers.noDevices")}</span>;
  const pct = Math.round((p.applied / p.devices) * 100);
  return (
    <div className="w-40 space-y-1">
      <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
        <div className={`h-full ${p.failed ? "bg-danger" : "bg-success"}`} style={{ width: `${pct}%` }} />
      </div>
      <p className="text-xs text-muted">
        {t("browsers.appliedOf", { applied: p.applied, total: p.devices })}
        {p.failed > 0 && <span className="text-danger"> · {t("browsers.failedCount", { count: p.failed })}</span>}
      </p>
    </div>
  );
}

export function Browsers() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const { can } = useAuth();
  const manage = can("config.manage");
  const groups = useGroups();
  const [list, setList] = useState<BrowserProfileList | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [filter, setFilter] = useState("");
  const [browserFilter, setBrowserFilter] = useState<ManagedBrowser | "">("");
  const [creating, setCreating] = useState(false);
  const load = useCallback(() => {
    get<BrowserProfileList>("/browsers/profiles")
      .then(setList)
      .catch((e) => setError(errorText(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    load();
    const id = setInterval(load, 15000);
    return () => clearInterval(id);
  }, [load]);
  const groupName = (id: number) => groups?.find((g) => g.id === id)?.name ?? `#${id}`;
  const items = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return (list?.items ?? []).filter(
      (p) => (!browserFilter || p.browser === browserFilter) && (!f || p.name.toLowerCase().includes(f) || p.description.toLowerCase().includes(f)),
    );
  }, [list, filter, browserFilter]);

  const summary = (b: ManagedBrowser) => {
    const ps = (list?.items ?? []).filter((p) => p.browser === b && p.enabled);
    return {
      profiles: ps.length,
      policies: ps.reduce((n, p) => n + Object.keys(p.policies).length, 0),
      applied: ps.reduce((n, p) => n + p.applied, 0),
      failed: ps.reduce((n, p) => n + p.failed, 0),
    };
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("browsers.title")}
        description={t("browsers.subtitle")}
        actions={
          manage && (
            <Button icon={<Plus className="size-4" />} onClick={() => setCreating(true)}>
              {t("browsers.new")}
            </Button>
          )
        }
      />
      {error && <Alert tone="danger">{error}</Alert>}

      <div className="grid gap-4 md:grid-cols-2">
        {(["edge", "chrome"] as const).map((b) => {
          const s = summary(b);
          const active = browserFilter === b;
          return (
            <button
              key={b}
              type="button"
              onClick={() => setBrowserFilter(active ? "" : b)}
              className={`group flex items-center gap-4 rounded-xl border bg-surface p-5 text-left shadow-sm transition-all hover:-translate-y-0.5 hover:shadow-md ${active ? "border-primary ring-2 ring-primary/20" : "border-line"}`}
            >
              <BrowserMark browser={b} size="lg" />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="font-semibold">{browserNames[b]}</span>
                  {list?.versions?.[b] && <span className="text-xs text-muted">{t("browsers.templates", { version: list.versions[b].split(".")[0] })}</span>}
                </div>
                <div className="mt-1.5 flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted">
                  <span>{t("browsers.profileCount", { count: s.profiles })}</span>
                  <span>{t("browsers.policyCount", { count: s.policies })}</span>
                  <span className="inline-flex items-center gap-1 text-success">
                    <CheckCircle2 className="size-3.5" /> {s.applied}
                  </span>
                  {s.failed > 0 && (
                    <span className="inline-flex items-center gap-1 text-danger">
                      <XCircle className="size-3.5" /> {s.failed}
                    </span>
                  )}
                </div>
              </div>
            </button>
          );
        })}
      </div>

      <Card>
        {!list ? (
          <Spinner />
        ) : list.items.length === 0 ? (
          <div className="flex flex-col items-center gap-3 py-12 text-center">
            <span className="grid size-14 place-items-center rounded-2xl bg-primary/10 text-primary">
              <MonitorSmartphone className="size-7" />
            </span>
            <p className="font-medium">{t("browsers.emptyTitle")}</p>
            <p className="max-w-md text-sm text-muted">{t("browsers.emptyText")}</p>
            {manage && (
              <Button icon={<Plus className="size-4" />} onClick={() => setCreating(true)}>
                {t("browsers.new")}
              </Button>
            )}
          </div>
        ) : (
          <div className="space-y-4">
            <div className="relative max-w-sm">
              <Search className="pointer-events-none absolute top-2.5 left-3 size-4 text-muted" />
              <Input className="pl-9" placeholder={t("browsers.search")} value={filter} onChange={(e) => setFilter(e.target.value)} aria-label={t("browsers.search")} />
            </div>
            <div className="-mx-5 -mb-5 overflow-x-auto">
              <table className="w-full min-w-[860px] text-sm">
                <thead className="border-y border-line text-left text-xs text-muted uppercase">
                  <tr>
                    <th className="px-5 py-3 font-medium">{t("browsers.cols.profile")}</th>
                    <th className="px-3 py-3 font-medium">{t("browsers.cols.policies")}</th>
                    <th className="px-3 py-3 font-medium">{t("browsers.cols.groups")}</th>
                    <th className="px-3 py-3 font-medium">{t("browsers.cols.state")}</th>
                    <th className="px-5 py-3 font-medium">{t("browsers.cols.changed")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {items.map((p) => {
                    const n = Object.keys(p.policies).length;
                    const rec = Object.values(p.policies).filter((v) => v.level === "recommended").length;
                    return (
                      <tr key={p.id} className="hover:bg-surface-muted/50">
                        <td className="px-5 py-3">
                          <Link to={`/browsers/profiles/${p.id}`} className="flex items-center gap-3">
                            <BrowserMark browser={p.browser} size="sm" />
                            <span className="min-w-0">
                              <span className="block font-medium hover:text-primary">{p.name}</span>
                              {p.description && <span className="block max-w-sm truncate text-xs text-muted">{p.description}</span>}
                            </span>
                          </Link>
                        </td>
                        <td className="px-3 py-3 text-muted tabular-nums">
                          {n}
                          {rec > 0 && <span className="text-xs"> · {t("browsers.recommendedCount", { count: rec })}</span>}
                        </td>
                        <td className="max-w-[220px] px-3 py-3 text-muted">
                          <div className="truncate">{p.groupIds.length ? p.groupIds.map(groupName).join(", ") : t("browsers.noGroups")}</div>
                        </td>
                        <td className="px-3 py-3">
                          <ProfileProgress p={p} />
                        </td>
                        <td className="px-5 py-3 whitespace-nowrap text-muted">
                          <div>{formatDate(p.updatedAt, i18n.language)}</div>
                          <div className="text-xs">{p.updatedBy || p.createdBy}</div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </div>
        )}
      </Card>
      <NewProfileDialog open={creating} onClose={() => setCreating(false)} />
    </div>
  );
}

function NewProfileDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [browser, setBrowser] = useState<ManagedBrowser>("edge");
  const [template, setTemplate] = useState<"empty" | "business">("business");
  const choice = (on: boolean) => `flex items-center gap-3 rounded-lg border p-3 text-left transition-colors ${on ? "border-primary bg-primary/5 ring-2 ring-primary/20" : "border-line hover:bg-surface-muted"}`;
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("browsers.new")}
      wide
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button onClick={() => navigate(`/browsers/profiles/new?browser=${browser}&template=${template}`)}>{t("browsers.continue")}</Button>
        </>
      }
    >
      <div className="space-y-5">
        <div>
          <p className="mb-2 text-sm font-medium">{t("browsers.pickBrowser")}</p>
          <div className="grid gap-2 sm:grid-cols-2">
            {(["edge", "chrome"] as const).map((b) => (
              <button key={b} type="button" className={choice(browser === b)} onClick={() => setBrowser(b)}>
                <BrowserMark browser={b} />
                <span className="font-medium">{browserNames[b]}</span>
              </button>
            ))}
          </div>
        </div>
        <div>
          <p className="mb-2 text-sm font-medium">{t("browsers.pickTemplate")}</p>
          <div className="grid gap-2 sm:grid-cols-2">
            <button type="button" className={choice(template === "business")} onClick={() => setTemplate("business")}>
              <ShieldCheck className="size-5 shrink-0 text-primary" />
              <span>
                <span className="block font-medium">{t("browsers.template.business")}</span>
                <span className="block text-xs text-muted">{t("browsers.template.businessHint")}</span>
              </span>
            </button>
            <button type="button" className={choice(template === "empty")} onClick={() => setTemplate("empty")}>
              <Sparkles className="size-5 shrink-0 text-primary" />
              <span>
                <span className="block font-medium">{t("browsers.template.empty")}</span>
                <span className="block text-xs text-muted">{t("browsers.template.emptyHint")}</span>
              </span>
            </button>
          </div>
        </div>
      </div>
    </Modal>
  );
}
