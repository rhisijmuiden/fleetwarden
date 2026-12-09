import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Download, ExternalLink, Info, Search, Sparkles, Trash2, Upload } from "lucide-react";
import { del, get, post, type I18nText, type SoftwarePackage, type SoftwareTemplate, type TemplateExport } from "../../api";
import { Alert, Badge, Button, Field, Input, Select, Spinner, Switch, useErrorText } from "../../components/ui";

export const packageCategories = ["browser", "communication", "office", "utility", "development", "media", "runtime", "security", "other"];

export function useText() {
  const { i18n } = useTranslation();
  return (v?: I18nText) => (v ? (i18n.language.startsWith("nl") ? v.nl || v.en : v.en || v.nl) || "" : "");
}

// TemplateGallery lets the user pick a template, set its options and turn
// it into a package draft.
export function TemplateGallery({ onUse }: { onUse: (p: SoftwarePackage, tpl: SoftwareTemplate) => void }) {
  const { t } = useTranslation();
  const text = useText();
  const errorText = useErrorText();
  const [list, setList] = useState<SoftwareTemplate[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [q, setQ] = useState("");
  const [cat, setCat] = useState("");
  const [picked, setPicked] = useState<SoftwareTemplate | null>(null);
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const file = useRef<HTMLInputElement>(null);

  const load = useCallback(() => {
    get<{ templates: SoftwareTemplate[] }>("/software/templates")
      .then((r) => setList(r.templates))
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(load, [load]);

  const shown = useMemo(() => {
    const f = q.trim().toLowerCase();
    return (list ?? []).filter((x) => (!cat || x.category === cat) && (!f || `${x.name} ${x.publisher} ${text(x.description)}`.toLowerCase().includes(f)));
  }, [list, q, cat]);
  const cats = useMemo(() => packageCategories.filter((c) => (list ?? []).some((x) => x.category === c)), [list]);

  const pick = (x: SoftwareTemplate) => {
    setPicked(x);
    setValues(Object.fromEntries((x.options ?? []).map((o) => [o.key, o.default])));
  };
  const use = async () => {
    if (!picked) return;
    setBusy(true);
    setError(null);
    try {
      onUse(await post<SoftwarePackage>(`/software/templates/${picked.key}/package`, { values }), picked);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const remove = async (x: SoftwareTemplate) => {
    try {
      await del(`/software/templates/${x.key}`);
      if (picked?.key === x.key) setPicked(null);
      load();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const importFile = async (f: File | undefined) => {
    if (!f) return;
    setError(null);
    setNotice(null);
    try {
      const body = JSON.parse(await f.text()) as TemplateExport;
      const r = await post<{ imported: string[]; failed: string[] }>("/software/templates/import", body);
      setNotice(t("software.templates.imported", { count: r.imported.length }) + (r.failed.length ? " " + t("software.templates.importFailed", { names: r.failed.join(", ") }) : ""));
      load();
    } catch (e) {
      setError(e instanceof SyntaxError ? t("errors.invalid_template_file") : errorText(e));
    } finally {
      if (file.current) file.current.value = "";
    }
  };

  if (!list) return error ? <Alert tone="danger">{error}</Alert> : <Spinner />;
  const own = list.some((x) => !x.builtin);
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-64 max-w-full">
          <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
          <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("software.templates.search")} className="pl-9" aria-label={t("software.templates.search")} />
        </div>
        <div className="flex flex-wrap gap-1.5">
          {["", ...cats].map((c) => (
            <button
              key={c || "all"}
              type="button"
              onClick={() => setCat(c)}
              className={`rounded-full border px-3 py-1 text-xs font-medium transition-colors ${cat === c ? "border-primary bg-primary/10 text-primary" : "border-line text-muted hover:text-fg"}`}
            >
              {c ? t(`software.categories.${c}`) : t("software.templates.all")}
            </button>
          ))}
        </div>
        <div className="ml-auto flex gap-2">
          <Button variant="secondary" size="sm" icon={<Upload className="size-4" />} onClick={() => file.current?.click()}>
            {t("software.templates.import")}
          </Button>
          {own && (
            <a href="/api/v1/software/templates/export" download className="inline-flex h-8 items-center gap-2 rounded-md border border-line px-3 text-sm font-medium hover:bg-surface-muted">
              <Download className="size-4" />
              {t("software.templates.export")}
            </a>
          )}
          <input ref={file} type="file" accept=".json,application/json" className="hidden" onChange={(e) => importFile(e.target.files?.[0])} />
        </div>
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}
      <div className="grid gap-4 xl:grid-cols-[1fr_320px]">
        <div className="grid content-start gap-3 sm:grid-cols-2 2xl:grid-cols-3">
          {shown.map((x) => (
            <button
              key={x.key}
              type="button"
              onClick={() => pick(x)}
              className={`group relative flex flex-col items-start gap-1.5 rounded-lg border p-3.5 text-left transition-all ${picked?.key === x.key ? "border-primary bg-primary/5 ring-1 ring-primary" : "border-line bg-surface hover:-translate-y-0.5 hover:border-primary/50 hover:shadow-sm"}`}
            >
              <div className="flex w-full items-start gap-2.5">
                <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-gradient-to-br from-primary/15 to-primary/5 text-sm font-semibold text-primary">{x.name.slice(0, 2)}</span>
                <span className="min-w-0 flex-1">
                  <span className="line-clamp-2 block leading-snug font-medium">{x.name}</span>
                  <span className="block truncate text-xs text-muted">{x.publisher}</span>
                </span>
                {!x.builtin && <Badge tone="primary">{t("software.templates.own")}</Badge>}
              </div>
              <span className="line-clamp-2 text-xs text-muted">{text(x.description)}</span>
              <span className="mt-auto flex flex-wrap gap-1 pt-1">
                <Badge>{t(`software.categories.${x.category || "other"}`, { defaultValue: x.category })}</Badge>
                <Badge tone="neutral">{t(`software.sources.${x.source}`)}</Badge>
                {(x.options?.length ?? 0) > 0 && <Badge tone="neutral">{t("software.templates.options", { count: x.options?.length })}</Badge>}
              </span>
            </button>
          ))}
          {shown.length === 0 && <p className="col-span-full rounded-md border border-dashed border-line px-4 py-8 text-center text-sm text-muted">{t("software.templates.none")}</p>}
        </div>
        <aside className="h-fit rounded-lg border border-line bg-surface p-4 xl:sticky xl:top-4">
          {!picked ? (
            <div className="flex flex-col items-center gap-2 py-8 text-center text-sm text-muted">
              <Sparkles className="size-6 text-primary" />
              {t("software.templates.pickHint")}
            </div>
          ) : (
            <div className="space-y-4">
              <div>
                <div className="flex items-start justify-between gap-2">
                  <h3 className="text-base font-semibold">{picked.name}</h3>
                  {!picked.builtin && (
                    <Button size="sm" variant="ghost" onClick={() => remove(picked)} aria-label={t("common.delete")} title={t("common.delete")}>
                      <Trash2 className="size-4" />
                    </Button>
                  )}
                </div>
                <p className="mt-1 text-sm text-muted">{text(picked.description)}</p>
                <div className="mt-2 font-mono text-xs break-all text-muted">{(picked.wingetId || picked.downloadUrl || t(`software.sources.${picked.source}`)).replace(/\{\w+\}/g, "…")}</div>
              </div>
              {picked.notes && (
                <div className="flex gap-2 rounded-md bg-primary/5 p-3 text-xs">
                  <Info className="mt-0.5 size-4 shrink-0 text-primary" />
                  <span>{text(picked.notes)}</span>
                </div>
              )}
              {(picked.options ?? []).map((o) =>
                o.type === "bool" ? (
                  <Switch key={o.key} checked={values[o.key] === "true"} onChange={(v) => setValues({ ...values, [o.key]: v ? "true" : "false" })} label={text(o.label)} description={text(o.hint)} />
                ) : o.type === "select" ? (
                  <Field key={o.key} label={text(o.label)} hint={text(o.hint)}>
                    {(id) => (
                      <Select id={id} value={values[o.key] ?? ""} onChange={(e) => setValues({ ...values, [o.key]: e.target.value })}>
                        {(o.choices ?? []).map((c) => (
                          <option key={c.value} value={c.value}>
                            {text(c.label)}
                          </option>
                        ))}
                      </Select>
                    )}
                  </Field>
                ) : (
                  <Field key={o.key} label={text(o.label)} hint={text(o.hint)}>
                    {(id) => <Input id={id} value={values[o.key] ?? ""} onChange={(e) => setValues({ ...values, [o.key]: e.target.value })} />}
                  </Field>
                ),
              )}
              {picked.website && (
                <a href={picked.website} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-xs text-primary hover:underline">
                  {t("software.templates.website")} <ExternalLink className="size-3" />
                </a>
              )}
              <Button className="w-full justify-center" loading={busy} icon={<Sparkles className="size-4" />} onClick={use}>
                {t("software.templates.use")}
              </Button>
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}
