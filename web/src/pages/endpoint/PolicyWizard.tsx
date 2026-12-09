import { useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowLeft, ArrowRight, Check, Flag, Layers, Laptop, ListChecks, Lock, Monitor, MonitorSmartphone, Rocket, Server, Sparkles, Users } from "lucide-react";
import {
  ApiError,
  get,
  post,
  put,
  type EndpointPolicy,
  type EndpointPolicyList,
  type EndpointPolicyView,
  type Platform,
  type PolicyDeviceKind,
  type PolicyPreviewItem,
  type PolicyStep,
} from "../../api";
import { useGroups } from "../../components/GroupScope";
import { Alert, Button, Card, Field, Input, Spinner, Switch, useErrorText } from "../../components/ui";
import { TypeBadge } from "../configurations/util";
import { Segmented } from "./forms";
import { deviceKinds, stepDef, stepDefs, stepFits, templates } from "./steps";

// PolicyWizard builds a policy page by page: platform and template, the
// building blocks, one page per block, the groups, and a review of the
// configurations the server will make.

const kindIcons = { all: MonitorSmartphone, workstation: Laptop, server: Server };

type Page = { key: string; kind: "start" | "blocks" | "step" | "assign" | "review" };

export function PolicyWizard() {
  const { id } = useParams();
  const [search] = useSearchParams();
  const { t } = useTranslation();
  const navigate = useNavigate();
  const errorText = useErrorText();
  const groups = useGroups();
  const [meta, setMeta] = useState<{ steps: PolicyStep[]; levels: EndpointPolicyList["levels"] } | null>(null);
  const [platform, setPlatform] = useState<Platform>("windows");
  const [deviceKind, setDeviceKind] = useState<PolicyDeviceKind>("");
  const [template, setTemplate] = useState(search.get("template") ?? "");
  const [answers, setAnswers] = useState<Record<string, unknown>>({});
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [groupIds, setGroupIds] = useState<number[]>([]);
  const [enabled, setEnabled] = useState(true);
  const [page, setPage] = useState(0);
  const [preview, setPreview] = useState<PolicyPreviewItem[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (id) {
      get<EndpointPolicyView>(`/endpoint/policies/${id}`)
        .then((v) => {
          const p = v.policy;
          setMeta({ steps: v.steps, levels: v.levels });
          setPlatform(p.platform);
          setDeviceKind(p.deviceKind ?? "");
          setTemplate(p.template);
          setAnswers(p.answers);
          setName(p.name);
          setDescription(p.description);
          setGroupIds(p.groupIds);
          setEnabled(p.enabled);
          setPage(1);
        })
        .catch((e) => setError(errorText(e)));
    } else {
      get<EndpointPolicyList>("/endpoint/policies")
        .then((l) => setMeta({ steps: l.steps, levels: l.levels }))
        .catch((e) => setError(errorText(e)));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  const offered = useMemo(() => (meta?.steps ?? []).filter((s) => s.platforms.includes(platform) && stepFits(s, deviceKind) && stepDef(s.key)), [meta, platform, deviceKind]);
  const chosen = offered.filter((s) => s.key in answers);
  const pages: Page[] = [
    { key: "start", kind: "start" },
    { key: "blocks", kind: "blocks" },
    ...chosen.map((s) => ({ key: s.key, kind: "step" as const })),
    { key: "assign", kind: "assign" },
    { key: "review", kind: "review" },
  ];
  const cur = pages[Math.min(page, pages.length - 1)];

  const applyTemplate = (key: string, pf: Platform) => {
    const tp = templates.find((x) => x.key === key);
    // A template for one kind of device sets it; leaving such a template
    // goes back to every device.
    const kind = tp?.kind ?? (templates.find((x) => x.key === template)?.kind ? "" : deviceKind);
    setTemplate(key);
    setDeviceKind(kind);
    const next: Record<string, unknown> = {};
    for (const k of tp?.steps ?? []) {
      const s = meta?.steps.find((x) => x.key === k);
      const def = stepDef(k);
      if (s && def && s.available && s.platforms.includes(pf) && stepFits(s, kind)) next[k] = def.defaults(pf);
    }
    setAnswers(next);
    if (!name || templates.some((x) => t(`endpoint.templates.${x.key}.title`) === name)) setName(key === "blank" ? "" : t(`endpoint.templates.${key}.title`));
  };
  useEffect(() => {
    // A template from the link (empty-state cards) applies once the steps are known.
    if (!id && meta && template && Object.keys(answers).length === 0) applyTemplate(template, platform);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [meta]);

  const chooseKind = (kind: PolicyDeviceKind) => {
    setDeviceKind(kind);
    // Drop blocks that are not for this kind of device.
    const next = { ...answers };
    for (const s of meta?.steps ?? []) if (!stepFits(s, kind)) delete next[s.key];
    setAnswers(next);
  };

  const toggleStep = (k: string, on: boolean) => {
    const next = { ...answers };
    if (on) next[k] = stepDef(k)!.defaults(platform);
    else delete next[k];
    setAnswers(next);
  };

  const body = () => ({ name, description, platform, deviceKind, template, answers, enabled, groupIds });
  useEffect(() => {
    if (cur.kind !== "review") return;
    setPreview(null);
    post<{ items: PolicyPreviewItem[] }>("/endpoint/preview", body())
      .then((r) => {
        setPreview(r.items);
        setError(null);
      })
      .catch(showError);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cur.kind]);

  function showError(e: unknown) {
    let msg = errorText(e);
    if (e instanceof ApiError && e.detail && stepDef(e.detail)) {
      msg = `${t(`errors.${e.code}`, { defaultValue: "" }) || t("errors.generic")} (${t(`endpoint.steps.${e.detail}.title`)})`;
      const i = pages.findIndex((p) => p.key === e.detail);
      if (i >= 0) setPage(i);
    }
    setError(msg);
    window.scrollTo({ top: 0, behavior: "smooth" });
  }

  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      const p = id ? await put<EndpointPolicy>(`/endpoint/policies/${id}`, body()) : await post<EndpointPolicy>("/endpoint/policies", body());
      navigate(`/endpoint-management/${p.id}`);
    } catch (e) {
      showError(e);
    } finally {
      setBusy(false);
    }
  };

  // next checks the answers of a step page with the server before moving on.
  const next = async () => {
    if (cur.kind === "step") {
      setBusy(true);
      try {
        await post("/endpoint/preview", { name: name || "check", platform, answers: { [cur.key]: answers[cur.key] } });
      } catch (e) {
        setBusy(false);
        showError(e);
        return;
      }
      setBusy(false);
    }
    setError(null);
    setPage(page + 1);
  };

  if (error && !meta) return <Alert tone="danger">{error}</Alert>;
  if (!meta) return <Spinner />;

  const canNext = cur.kind === "start" ? !!template : cur.kind === "blocks" ? chosen.length > 0 : cur.kind === "assign" ? name.trim() !== "" : true;
  const pageTitle = (p: Page) => (p.kind === "step" ? t(`endpoint.steps.${p.key}.title`) : t(`endpoint.wizard.${p.kind}`));
  const pageIcon = (p: Page) => (p.kind === "step" ? stepDef(p.key)!.icon : { start: Flag, blocks: Layers, assign: Users, review: ListChecks, step: Flag }[p.kind]);

  return (
    <div className="space-y-6">
      <Link to={id ? `/endpoint-management/${id}` : "/endpoint-management"} className="inline-flex items-center gap-1.5 text-sm text-muted hover:text-fg">
        <ArrowLeft className="size-4" /> {t("endpoint.title")}
      </Link>
      <div className="flex flex-wrap items-center gap-3">
        <span className="grid size-10 place-items-center rounded-xl bg-gradient-to-br from-primary to-primary-hover text-primary-contrast shadow-card">
          <Sparkles className="size-5" />
        </span>
        <div>
          <h1 className="text-2xl font-semibold tracking-tight">{id ? t("endpoint.wizard.editTitle", { name }) : t("endpoint.wizard.title")}</h1>
          <p className="text-sm text-muted">{t("endpoint.wizard.subtitle")}</p>
        </div>
      </div>
      {error && <Alert tone="danger">{error}</Alert>}

      <div className="grid gap-6 lg:grid-cols-[240px_1fr]">
        <nav aria-label={t("endpoint.wizard.progress")} className="lg:sticky lg:top-6 lg:self-start">
          <ol className="relative space-y-1 before:absolute before:top-4 before:bottom-4 before:left-[19px] before:w-px before:bg-line">
            {pages.map((p, i) => {
              const Icon = pageIcon(p);
              const done = i < page;
              const active = i === page;
              const locked = (id && p.kind === "start") || i > page + 1 || (i > page && !canNext);
              return (
                <li key={p.key} className="relative">
                  <button
                    type="button"
                    disabled={!!locked}
                    onClick={() => setPage(i)}
                    aria-current={active ? "step" : undefined}
                    className={`flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left text-sm transition-colors ${active ? "bg-primary/10 font-medium text-fg" : "text-muted enabled:hover:bg-surface-muted enabled:hover:text-fg"} disabled:opacity-50`}
                  >
                    <span
                      className={`relative z-10 grid size-6 shrink-0 place-items-center rounded-full border text-xs ${
                        active ? "border-primary bg-primary text-primary-contrast" : done ? "border-success bg-success text-white" : "border-line bg-surface"
                      }`}
                    >
                      {done ? <Check className="size-3.5" /> : <Icon className="size-3.5" />}
                    </span>
                    <span className="truncate">{pageTitle(p)}</span>
                  </button>
                </li>
              );
            })}
          </ol>
        </nav>

        <div className="min-w-0 space-y-4">
          <Card title={pageTitle(cur)} description={cur.kind === "step" ? t(`endpoint.steps.${cur.key}.text`) : t(`endpoint.wizard.${cur.kind}Hint`)}>
            {cur.kind === "start" && (
              <div className="space-y-6">
                <div className="grid gap-3 sm:grid-cols-2">
                  {(["windows", "linux"] as Platform[]).map((pf) => {
                    const Icon = pf === "windows" ? Monitor : Server;
                    const on = platform === pf;
                    return (
                      <button
                        key={pf}
                        type="button"
                        aria-pressed={on}
                        onClick={() => {
                          setPlatform(pf);
                          if (template) applyTemplate(templates.find((x) => x.key === template)?.platforms.includes(pf) ? template : "blank", pf);
                        }}
                        className={`flex items-center gap-3 rounded-xl border p-4 text-left transition-all ${on ? "border-primary bg-primary/5 ring-2 ring-primary/30" : "border-line hover:border-primary/60"}`}
                      >
                        <Icon className={`size-6 ${on ? "text-primary" : "text-muted"}`} />
                        <span>
                          <span className="block font-medium">{t(`configs.platforms.${pf}`)}</span>
                          <span className="block text-xs text-muted">{t(`endpoint.wizard.platformHint.${pf}`)}</span>
                        </span>
                      </button>
                    );
                  })}
                </div>
                <div>
                  <p className="mb-1 text-sm font-medium">{t("endpoint.wizard.kindLabel")}</p>
                  <p className="mb-3 text-xs text-muted">{t("endpoint.wizard.kindHint")}</p>
                  <Segmented
                    label={t("endpoint.wizard.kindLabel")}
                    value={deviceKind}
                    onChange={chooseKind}
                    options={deviceKinds.map((k) => ({ value: k, label: t(`endpoint.kinds.${k || "all"}`), icon: kindIcons[k || "all"] }))}
                  />
                </div>
                <div>
                  <p className="mb-3 text-sm font-medium">{t("endpoint.wizard.template")}</p>
                  <div className="grid gap-3 sm:grid-cols-2">
                    {templates
                      .filter((tp) => tp.platforms.includes(platform))
                      .map((tp) => {
                        const on = template === tp.key;
                        return (
                          <button
                            key={tp.key}
                            type="button"
                            aria-pressed={on}
                            onClick={() => applyTemplate(tp.key, platform)}
                            className={`group flex gap-3 rounded-xl border p-4 text-left transition-all ${on ? "border-primary bg-primary/5 ring-2 ring-primary/30" : "border-line hover:-translate-y-0.5 hover:border-primary/60 hover:shadow-card"}`}
                          >
                            <span className={`grid size-10 shrink-0 place-items-center rounded-lg ${on ? "bg-primary text-primary-contrast" : "bg-primary/10 text-primary"}`}>
                              <tp.icon className="size-5" />
                            </span>
                            <span>
                              <span className="block font-medium">{t(`endpoint.templates.${tp.key}.title`)}</span>
                              <span className="block text-xs text-muted">{t(`endpoint.templates.${tp.key}.text`)}</span>
                            </span>
                          </button>
                        );
                      })}
                  </div>
                </div>
              </div>
            )}

            {cur.kind === "blocks" && (
              <div className="grid gap-3 md:grid-cols-2">
                {meta.steps
                  .filter((s) => s.platforms.includes(platform) && stepFits(s, deviceKind) && stepDef(s.key))
                  .map((s) => {
                    const def = stepDef(s.key)!;
                    const on = s.key in answers;
                    const off = !s.available;
                    return (
                      <button
                        key={s.key}
                        type="button"
                        aria-pressed={on}
                        disabled={off && !on}
                        onClick={() => toggleStep(s.key, !on)}
                        className={`relative flex gap-3 rounded-xl border p-4 text-left transition-all disabled:cursor-not-allowed disabled:opacity-60 ${
                          on ? "border-primary bg-primary/5 ring-2 ring-primary/30" : "border-line enabled:hover:border-primary/60"
                        }`}
                      >
                        <span className={`grid size-10 shrink-0 place-items-center rounded-lg ${on ? "bg-primary text-primary-contrast" : "bg-surface-muted text-muted"}`}>
                          <def.icon className="size-5" />
                        </span>
                        <span className="min-w-0 pr-6">
                          <span className="block font-medium">{t(`endpoint.steps.${s.key}.title`)}</span>
                          <span className="block text-xs text-muted">{t(`endpoint.steps.${s.key}.text`)}</span>
                          {off && (
                            <span className="mt-1.5 inline-flex items-center gap-1 text-xs text-warning">
                              <Lock className="size-3" /> {t("endpoint.wizard.moduleOff", { module: t(`endpoint.modules.${s.module}`, { defaultValue: s.module }) })}
                            </span>
                          )}
                        </span>
                        <span className={`absolute top-3 right-3 grid size-5 place-items-center rounded-full border ${on ? "border-primary bg-primary text-primary-contrast" : "border-line"}`}>
                          {on && <Check className="size-3" />}
                        </span>
                      </button>
                    );
                  })}
                {stepDefs.length === 0 && <p className="text-sm text-muted">{t("endpoint.wizard.noSteps")}</p>}
              </div>
            )}

            {cur.kind === "step" &&
              (() => {
                const def = stepDef(cur.key)!;
                return <def.Form value={answers[cur.key]} onChange={(v) => setAnswers({ ...answers, [cur.key]: v })} platform={platform} levels={meta.levels} />;
              })()}

            {cur.kind === "assign" && (
              <div className="grid gap-6 lg:grid-cols-2">
                <div className="space-y-4">
                  <Field label={t("endpoint.wizard.name")}>{(fid) => <Input id={fid} value={name} onChange={(e) => setName(e.target.value)} maxLength={150} />}</Field>
                  <Field label={t("endpoint.wizard.description")}>
                    {(fid) => <Input id={fid} value={description} onChange={(e) => setDescription(e.target.value)} maxLength={1000} />}
                  </Field>
                  <Switch checked={enabled} onChange={setEnabled} label={t("endpoint.wizard.enabled")} description={t("endpoint.wizard.enabledHint")} />
                </div>
                <div>
                  <p className="mb-2 text-sm font-medium">{t("endpoint.wizard.groups")}</p>
                  <div className="grid max-h-72 gap-0.5 overflow-y-auto rounded-lg border border-line p-1">
                    {(groups ?? []).map((g) => (
                      <label key={g.id} className="flex cursor-pointer items-center gap-3 rounded-md px-2 py-2 text-sm hover:bg-surface-muted">
                        <input
                          type="checkbox"
                          className="size-4 accent-primary"
                          checked={groupIds.includes(g.id)}
                          onChange={(e) => setGroupIds(e.target.checked ? [...groupIds, g.id] : groupIds.filter((x) => x !== g.id))}
                        />
                        <span className="flex-1 truncate">{g.name}</span>
                        <span className="text-xs text-muted tabular-nums">{g.deviceCount}</span>
                      </label>
                    ))}
                  </div>
                  {groupIds.length === 0 && <p className="mt-2 text-xs text-warning">{t("endpoint.noGroupsHint")}</p>}
                </div>
              </div>
            )}

            {cur.kind === "review" && (
              <div className="space-y-5">
                <div className="grid gap-3 sm:grid-cols-3">
                  {[
                    { label: t("endpoint.wizard.name"), value: name },
                    { label: t("endpoint.wizard.platformLabel"), value: `${t(`configs.platforms.${platform}`)} · ${t(`endpoint.kinds.${deviceKind || "all"}`)}` },
                    { label: t("endpoint.wizard.groups"), value: groupIds.length ? groupIds.map((g) => groups?.find((x) => x.id === g)?.name ?? g).join(", ") : t("endpoint.noGroups") },
                  ].map((s) => (
                    <div key={s.label} className="rounded-lg bg-surface-muted/60 px-4 py-3">
                      <p className="text-xs text-muted">{s.label}</p>
                      <p className="truncate text-sm font-medium">{s.value}</p>
                    </div>
                  ))}
                </div>
                <div className="space-y-3">
                  {chosen.map((s) => {
                    const def = stepDef(s.key)!;
                    const lines = def.summary(answers[s.key], t);
                    return (
                      <div key={s.key} className="flex gap-3 rounded-lg border border-line p-3">
                        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                          <def.icon className="size-4" />
                        </span>
                        <div className="min-w-0 flex-1">
                          <p className="text-sm font-medium">{t(`endpoint.steps.${s.key}.title`)}</p>
                          <p className="text-xs text-muted">{lines.length ? lines.join(" · ") : t("endpoint.wizard.nothingYet")}</p>
                        </div>
                        <button type="button" className="text-xs text-primary hover:underline" onClick={() => setPage(pages.findIndex((p) => p.key === s.key))}>
                          {t("common.edit")}
                        </button>
                      </div>
                    );
                  })}
                </div>
                <div>
                  <p className="mb-2 text-sm font-medium">{t("endpoint.wizard.willCreate")}</p>
                  {!preview ? (
                    error ? null : (
                      <Spinner />
                    )
                  ) : (
                    <ul className="flex flex-wrap gap-2">
                      {preview.map((it) => (
                        <li key={it.key}>
                          <TypeBadge type={it.type} label={it.name} />
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              </div>
            )}
          </Card>

          <div className="flex items-center justify-between gap-2">
            <Button variant="secondary" icon={<ArrowLeft className="size-4" />} disabled={page === 0 || (!!id && page === 1)} onClick={() => setPage(page - 1)}>
              {t("endpoint.wizard.back")}
            </Button>
            {cur.kind === "review" ? (
              <Button icon={<Rocket className="size-4" />} loading={busy} disabled={!preview} onClick={save}>
                {id ? t("endpoint.wizard.saveChanges") : t("endpoint.wizard.create")}
              </Button>
            ) : (
              <Button disabled={!canNext} loading={busy} onClick={next}>
                {t("endpoint.wizard.next")} <ArrowRight className="size-4" />
              </Button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
