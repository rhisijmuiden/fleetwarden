import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Check, Cloud, Code2, Languages, Plus, ShieldCheck, X } from "lucide-react";
import { get, post, type OfficeConfig, type OfficeReleasesView } from "../../api";
import { Alert, Badge, Field, Input, Select, Switch, formatDate, useErrorText } from "../../components/ui";

// The Microsoft 365 Apps step of the package builder: products, apps,
// channel, languages and who keeps Office up to date. The server builds
// configuration.xml for the Office Deployment Tool; devices install from
// Microsoft's Office CDN.

export const defaultOffice: OfficeConfig = {
  products: ["O365ProPlusRetail"],
  channel: "MonthlyEnterprise",
  arch: "64",
  languages: ["MatchOS"],
  excludeApps: ["Groove", "Lync", "Publisher"],
  removeMsi: true,
  sharedComputer: false,
  forceAppShutdown: false,
  updates: "microsoft",
  version: "",
  delayDays: 7,
};

const suites = ["O365ProPlusRetail", "O365ProPlusEEANoTeamsRetail", "O365BusinessRetail", "O365BusinessEEANoTeamsRetail"];
const addOns = ["VisioProRetail", "VisioStdRetail", "ProjectProRetail", "ProjectStdRetail"];
const channels = ["Current", "MonthlyEnterprise", "SemiAnnual", "CurrentPreview", "SemiAnnualPreview", "BetaChannel"];
// The apps a suite brings, in the order Office shows them. OneDrive is
// "Groove" (old sync client) plus "OneDrive"; Skype for Business is "Lync".
const apps = ["Word", "Excel", "PowerPoint", "Outlook", "OutlookForWindows", "OneNote", "Access", "Teams", "OneDrive", "Groove", "Lync", "Publisher"];
const languageSuggestions = ["nl-nl", "en-us", "en-gb", "de-de", "fr-fr", "fr-be", "es-es", "it-it", "pl-pl", "pt-br"];

export function OfficeStep({ office, onChange }: { office: OfficeConfig; onChange: (o: OfficeConfig) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [rel, setRel] = useState<OfficeReleasesView | null>(null);
  const [preview, setPreview] = useState<{ xml: string; target: string } | null>(null);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [lang, setLang] = useState("");
  const set = (p: Partial<OfficeConfig>) => onChange({ ...office, ...p });

  useEffect(() => {
    get<OfficeReleasesView>("/software/m365/releases")
      .then(setRel)
      .catch(() => setRel(null));
  }, []);
  useEffect(() => {
    const h = setTimeout(() => {
      post<{ xml: string; target: string }>("/software/m365/preview", office)
        .then((p) => {
          setPreview(p);
          setPreviewError(null);
        })
        .catch((e) => setPreviewError(errorText(e)));
    }, 300);
    return () => clearTimeout(h);
  }, [JSON.stringify(office)]);

  const suite = office.products.find((p) => suites.includes(p)) ?? "";
  const extras = office.products.filter((p) => addOns.includes(p));
  const setProducts = (s: string, x: string[]) => set({ products: [...(s ? [s] : []), ...x] });
  const releases = rel?.channels.find((c) => c.channel === office.channel)?.releases ?? [];
  const matchOS = office.languages[0] === "MatchOS";
  const extraLangs = office.languages.filter((l) => l !== "MatchOS");
  const addLang = (l: string) => {
    const v = l.trim().toLowerCase();
    if (!/^[a-z]{2,3}(-[a-z]{2,4}){1,2}$/.test(v) || office.languages.includes(v)) return;
    set({ languages: [...office.languages, v] });
    setLang("");
  };

  return (
    <div className="space-y-6">
      <div className="flex items-start gap-3 rounded-xl border border-primary/30 bg-gradient-to-br from-primary/10 via-surface to-surface p-4">
        <span className="rounded-lg bg-primary/10 p-2 text-primary">
          <Cloud className="size-5" />
        </span>
        <div className="text-sm">
          <div className="font-medium">{t("software.m365.cdnTitle")}</div>
          <div className="text-muted">{t("software.m365.cdnHint")}</div>
        </div>
      </div>

      <section className="space-y-3">
        <h3 className="text-sm font-semibold">{t("software.m365.products")}</h3>
        <div className="grid gap-2 md:grid-cols-2">
          {["", ...suites].map((s) => (
            <label
              key={s || "none"}
              className={`flex cursor-pointer items-start gap-3 rounded-lg border p-3 text-sm transition-colors ${suite === s ? "border-primary bg-primary/5" : "border-line hover:bg-surface-muted"}`}
            >
              <input type="radio" name="suite" className="mt-0.5 accent-[var(--color-primary)]" checked={suite === s} onChange={() => setProducts(s, extras)} />
              <span>
                <span className="font-medium">{t(`software.m365.product.${s || "none"}`)}</span>
                {s && <span className="block font-mono text-xs text-muted">{s}</span>}
              </span>
            </label>
          ))}
        </div>
        <div className="flex flex-wrap gap-2">
          {addOns.map((p) => {
            const on = extras.includes(p);
            return (
              <button
                key={p}
                type="button"
                aria-pressed={on}
                onClick={() => setProducts(suite, on ? extras.filter((x) => x !== p) : [...extras, p])}
                className={`inline-flex items-center gap-1.5 rounded-full border px-3 py-1.5 text-sm transition-colors ${on ? "border-primary bg-primary text-white" : "border-line bg-surface hover:border-primary"}`}
              >
                {on ? <Check className="size-3.5" /> : <Plus className="size-3.5" />}
                {t(`software.m365.product.${p}`)}
              </button>
            );
          })}
        </div>
      </section>

      {suite && (
        <section className="space-y-3">
          <div className="flex items-baseline justify-between gap-2">
            <h3 className="text-sm font-semibold">{t("software.m365.apps")}</h3>
            <span className="text-xs text-muted">{t("software.m365.appsHint")}</span>
          </div>
          <div className="grid grid-cols-2 gap-2 md:grid-cols-3 xl:grid-cols-4">
            {apps.map((a) => {
              const on = !office.excludeApps.includes(a);
              return (
                <button
                  key={a}
                  type="button"
                  aria-pressed={on}
                  onClick={() => set({ excludeApps: on ? [...office.excludeApps, a] : office.excludeApps.filter((x) => x !== a) })}
                  className={`flex items-center gap-2 rounded-lg border px-3 py-2 text-left text-sm transition-colors ${on ? "border-success/40 bg-success/5" : "border-line bg-surface text-muted line-through decoration-muted/60"}`}
                >
                  <span className={`grid size-5 shrink-0 place-items-center rounded ${on ? "bg-success text-white" : "border border-line"}`}>{on && <Check className="size-3.5" />}</span>
                  {t(`software.m365.app.${a}`)}
                </button>
              );
            })}
          </div>
        </section>
      )}

      <section className="grid gap-4 md:grid-cols-3">
        <Field label={t("software.m365.channel")} hint={releases[0] ? t("software.m365.latest", { version: releases[0].version, name: releases[0].name }) : t("software.m365.channelHint")}>
          {(id) => (
            <Select id={id} value={office.channel} onChange={(e) => set({ channel: e.target.value, version: "" })}>
              {channels.map((c) => (
                <option key={c} value={c}>
                  {t(`software.m365.channels.${c}`)}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label={t("software.m365.arch")} hint={t("software.m365.archHint")}>
          {(id) => (
            <Select id={id} value={office.arch} onChange={(e) => set({ arch: e.target.value as "64" | "32" })}>
              <option value="64">64-bit</option>
              <option value="32">32-bit</option>
            </Select>
          )}
        </Field>
        <div className="space-y-1.5">
          <div className="flex items-center gap-1.5 text-sm font-medium">
            <Languages className="size-4 text-muted" />
            {t("software.m365.languages")}
          </div>
          <Switch
            checked={matchOS}
            onChange={(v) => set({ languages: v ? ["MatchOS", ...extraLangs] : extraLangs.length ? extraLangs : ["en-us"] })}
            label={t("software.m365.matchOS")}
            description={t("software.m365.matchOSHint")}
          />
        </div>
      </section>
      <div className="flex flex-wrap items-center gap-2">
        {extraLangs.map((l) => (
          <Badge key={l} tone="primary">
            <span className="font-mono">{l}</span>
            <button
              type="button"
              aria-label={t("software.m365.removeLanguage", { lang: l })}
              className="ml-1 hover:text-danger"
              onClick={() => set({ languages: office.languages.filter((x) => x !== l).length ? office.languages.filter((x) => x !== l) : ["MatchOS"] })}
            >
              <X className="size-3" />
            </button>
          </Badge>
        ))}
        <Input
          aria-label={t("software.m365.addLanguage")}
          value={lang}
          list="m365-langs"
          placeholder={t("software.m365.addLanguage")}
          onChange={(e) => setLang(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              addLang(lang);
            }
          }}
          onBlur={() => lang && addLang(lang)}
          className="!w-64"
        />
        <datalist id="m365-langs">
          {languageSuggestions
            .filter((l) => !office.languages.includes(l))
            .map((l) => (
              <option key={l} value={l} />
            ))}
        </datalist>
      </div>

      <section className="space-y-3">
        <h3 className="text-sm font-semibold">{t("software.m365.updates")}</h3>
        <div className="grid gap-3 md:grid-cols-2">
          {(["microsoft", "fleetwarden"] as const).map((u) => (
            <label
              key={u}
              className={`flex cursor-pointer items-start gap-3 rounded-xl border p-4 text-sm transition-colors ${office.updates === u ? "border-primary bg-primary/5" : "border-line hover:bg-surface-muted"}`}
            >
              <input type="radio" name="updates" className="mt-0.5 accent-[var(--color-primary)]" checked={office.updates === u} onChange={() => set({ updates: u })} />
              <span>
                <span className="font-medium">{t(`software.m365.updatesMode.${u}`)}</span>
                <span className="block text-muted">{t(`software.m365.updatesMode.${u}Hint`)}</span>
              </span>
            </label>
          ))}
        </div>
        {office.updates === "fleetwarden" && (
          <div className="grid gap-4 md:grid-cols-2">
            <Field label={t("software.m365.version")} hint={t("software.m365.versionHint")}>
              {(id) => (
                <Select id={id} value={office.version} onChange={(e) => set({ version: e.target.value })}>
                  <option value="">{t("software.m365.follow")}</option>
                  {releases.map((r) => (
                    <option key={r.version} value={r.version}>
                      {r.version} ({r.name}, {formatDate(r.available, i18n.language)})
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            {office.version === "" && (
              <Field label={t("software.m365.delay")} hint={t("software.m365.delayHint")}>
                {(id) => <Input id={id} type="number" min={0} max={90} value={office.delayDays} onChange={(e) => set({ delayDays: Math.max(0, Math.min(90, Number(e.target.value) || 0)) })} />}
              </Field>
            )}
            <div className="md:col-span-2">
              {preview?.target ? (
                <Alert tone="info">{t("software.m365.targetNow", { version: preview.target })}</Alert>
              ) : (
                <Alert tone="warning">{rel?.error ? t("software.m365.feedError", { error: rel.error }) : t("software.m365.noTarget")}</Alert>
              )}
            </div>
          </div>
        )}
        {rel?.fetchedAt && <div className="text-xs text-muted">{t("software.m365.fetched", { at: formatDate(rel.fetchedAt, i18n.language) })}</div>}
      </section>

      <section className="grid gap-4 md:grid-cols-3">
        <Switch checked={office.removeMsi} onChange={(v) => set({ removeMsi: v })} label={t("software.m365.removeMsi")} description={t("software.m365.removeMsiHint")} />
        <Switch checked={office.sharedComputer} onChange={(v) => set({ sharedComputer: v })} label={t("software.m365.shared")} description={t("software.m365.sharedHint")} />
        <Switch checked={office.forceAppShutdown} onChange={(v) => set({ forceAppShutdown: v })} label={t("software.m365.forceShutdown")} description={t("software.m365.forceShutdownHint")} />
      </section>

      <details className="group rounded-xl border border-line bg-surface-muted/40">
        <summary className="flex cursor-pointer items-center gap-2 px-4 py-3 text-sm font-medium">
          <Code2 className="size-4 text-muted" />
          {t("software.m365.xml")}
          <span className="ml-auto inline-flex items-center gap-1 text-xs font-normal text-muted">
            <ShieldCheck className="size-3.5" />
            {t("software.m365.signed")}
          </span>
        </summary>
        <div className="border-t border-line p-4">
          {previewError ? <Alert tone="danger">{previewError}</Alert> : <pre className="max-h-80 overflow-auto font-mono text-xs leading-relaxed text-fg">{preview?.xml ?? "…"}</pre>}
        </div>
      </details>
    </div>
  );
}
