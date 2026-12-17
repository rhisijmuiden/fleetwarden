import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { HelpCircle, ImagePlus, LayoutGrid, Phone, RefreshCw, Search, Star, Trash2 } from "lucide-react";
import { get, post, put, type SoftwarePackage } from "../../api";
import { useBranding } from "../../branding";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Field, Input, Modal, Select, Spinner, Switch, useErrorText } from "../../components/ui";
import { PlatformBadge } from "../devices/util";
import { SourceBadge } from "../software/util";
import type { SelfServiceItem, SelfServiceLook, TrayLang } from "./types";

// The look of the tray's self-service window (internal/server/selfservice_look.go)
// with a live preview, and the dialog that adds library packages in bulk.

/** The categories of the software templates, named like the tray names them. */
const templateCategories: Record<string, [string, string]> = {
  browser: ["Browsers", "Browsers"],
  communication: ["Communication", "Communicatie"],
  development: ["Development", "Ontwikkeling"],
  media: ["Media", "Media"],
  office: ["Office", "Office"],
  runtime: ["Runtimes", "Runtimes"],
  security: ["Security", "Beveiliging"],
  utility: ["Utilities", "Hulpmiddelen"],
};

export function categoryLabel(c: string, lang: string): string {
  const n = templateCategories[c];
  return n ? n[lang.startsWith("nl") ? 1 : 0] : c;
}

const houseAccent = "#6D4AFF";

/** The tray's own texts, in both languages, for the preview. */
const trayText: Record<TrayLang, Record<string, string>> = {
  en: {
    selfService: "Self-service",
    managedBy: "Managed by your IT department",
    software: "Software",
    updates: "Updates",
    help: "Help",
    softwareSub: "Programs your IT department made available for this computer. Install them yourself, no administrator needed.",
    updatesSub: "Install the updates your IT department approved now, instead of waiting for the maintenance window.",
    helpTitle: "Ask for help",
    helpSub: "Describe what is wrong. Your IT department gets your question together with details about this computer.",
    search: "Search programs",
    all: "All",
    install: "Install",
    request: "Request",
    installed: "Installed",
    pending: "Waiting for approval",
    needsApproval: "Needs approval",
    recommended: "Recommended by your IT department",
    recommendedShort: "Recommended",
    allPrograms: "All programs",
    ready: "4 updates are ready to install",
    installNow: "Install updates now",
    subject: "Subject",
    message: "What is wrong?",
    send: "Send",
    other: "Other",
  },
  nl: {
    selfService: "Selfservice",
    managedBy: "Beheerd door je IT-afdeling",
    software: "Software",
    updates: "Updates",
    help: "Hulp",
    softwareSub: "Programma's die je IT-afdeling voor deze computer beschikbaar stelt. Installeer ze zelf, zonder beheerder.",
    updatesSub: "Installeer de updates die je IT-afdeling heeft goedgekeurd nu, in plaats van te wachten op het onderhoudsvenster.",
    helpTitle: "Hulp vragen",
    helpSub: "Beschrijf wat er mis is. Je IT-afdeling krijgt je vraag samen met gegevens over deze computer.",
    search: "Programma's zoeken",
    all: "Alles",
    install: "Installeren",
    request: "Aanvragen",
    installed: "Geïnstalleerd",
    pending: "Wacht op goedkeuring",
    needsApproval: "Goedkeuring nodig",
    recommended: "Aanbevolen door je IT-afdeling",
    recommendedShort: "Aanbevolen",
    allPrograms: "Alle programma's",
    ready: "4 updates staan klaar",
    installNow: "Updates nu installeren",
    subject: "Onderwerp",
    message: "Wat is er aan de hand?",
    send: "Versturen",
    other: "Overig",
  },
};

type Palette = Record<"surface" | "surface2" | "line" | "fg" | "muted" | "sidebar" | "sidebarLine" | "sidebarFg" | "sidebarStrong" | "sidebarActive" | "accent" | "accentFg" | "success", string>;

function hex(c: string): [number, number, number] {
  const v = c.replace("#", "");
  return [parseInt(v.slice(0, 2), 16), parseInt(v.slice(2, 4), 16), parseInt(v.slice(4, 6), 16)];
}
const lum = (c: string) => {
  const [r, g, b] = hex(c);
  return (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
};
const mix = (a: string, b: string, t: number) => {
  const x = hex(a);
  const y = hex(b);
  return (
    "#" +
    x
      .map((v, i) =>
        Math.round(v + (y[i] - v) * t)
          .toString(16)
          .padStart(2, "0"),
      )
      .join("")
  );
};
const isColor = (c: string) => /^#[0-9a-fA-F]{6}$/.test(c);

/** palette mirrors packaging/windows/Tray/Theme.cs. */
export function trayPalette(dark: boolean, accent: string, sidebar: string): Palette {
  const a = isColor(accent) ? accent : dark ? "#8B72FF" : houseAccent;
  const sb = isColor(sidebar) ? sidebar : dark ? "#090C18" : "#F7F8FB";
  const light = lum(sb) > 0.55;
  return {
    surface: dark ? "#0E1222" : "#FFFFFF",
    surface2: dark ? "#161B2E" : "#F3F4F8",
    line: dark ? "#252B42" : "#E4E7EF",
    fg: dark ? "#ECEEF6" : "#0B1020",
    muted: dark ? "#9097B0" : "#5A6178",
    success: dark ? "#2EE6A8" : "#0E9F74",
    accent: a,
    accentFg: lum(a) > 0.6 ? "#0B1020" : "#FFFFFF",
    sidebar: sb,
    sidebarLine: light ? "#E4E7EF" : mix(sb, "#FFFFFF", 0.1),
    sidebarStrong: light ? "#0B1020" : "#FFFFFF",
    sidebarFg: light ? "#3A4157" : mix(sb, "#FFFFFF", 0.72),
    sidebarActive: light ? mix(sb, a, 0.12) : mix(sb, "#FFFFFF", 0.12),
  };
}

type PreviewItem = { id: number; name: string; publisher: string; description: string; category: string; approval: boolean; featured: boolean; state: "available" | "installed" | "pending" };

const exampleItems = (lang: TrayLang): PreviewItem[] => [
  {
    id: -1,
    name: "Google Chrome",
    publisher: "Google LLC",
    description: lang === "nl" ? "Snelle webbrowser van Google." : "Fast web browser from Google.",
    category: "browser",
    approval: false,
    featured: true,
    state: "available",
  },
  {
    id: -2,
    name: "7-Zip",
    publisher: "Igor Pavlov",
    description: lang === "nl" ? "Bestanden in- en uitpakken." : "Pack and unpack archives.",
    category: "utility",
    approval: false,
    featured: false,
    state: "installed",
  },
  {
    id: -3,
    name: "Microsoft Visio",
    publisher: "Microsoft",
    description: lang === "nl" ? "Diagrammen en stroomschema's." : "Diagrams and flowcharts.",
    category: "office",
    approval: true,
    featured: false,
    state: "available",
  },
];

/** TrayPreview draws the self-service window the way the tray app shows it. */
export function TrayPreview({
  look,
  lang,
  dark,
  page,
  items,
  product,
}: {
  look: SelfServiceLook;
  lang: TrayLang;
  dark: boolean;
  page: "software" | "updates" | "help";
  items: PreviewItem[];
  product: string;
}) {
  const p = trayPalette(dark, look.accentColor, look.sidebarColor);
  const tx = trayText[lang];
  const pick = (v: { en: string; nl: string }, d: string) => (lang === "nl" ? v.nl || v.en : v.en || v.nl) || d;
  const list = items.length ? items : exampleItems(lang);
  const featured = list.filter((i) => i.featured);
  const cats = [...new Set(list.map((i) => (i.category ? categoryLabel(i.category, lang) : tx.other)))];
  const nav: [typeof page, string, ReactNode][] = [
    ["software", tx.software, <LayoutGrid key="s" className="size-4" />],
    ["updates", tx.updates, <RefreshCw key="u" className="size-4" />],
    ["help", tx.help, <HelpCircle key="h" className="size-4" />],
  ];
  const card = (i: PreviewItem) => (
    <div key={i.id} style={{ background: p.surface, borderColor: p.line }} className="flex items-start gap-3 rounded-xl border p-3">
      <div style={{ background: p.accent, color: p.accentFg }} className="grid size-9 shrink-0 place-items-center rounded-[10px] text-base font-semibold">
        {i.name.trim().charAt(0).toUpperCase()}
      </div>
      <div className="min-w-0 flex-1">
        <p className="text-[13px] font-semibold">{i.name}</p>
        <p style={{ color: p.muted }} className="text-[11px]">
          {[i.publisher, i.approval ? tx.needsApproval : ""].filter(Boolean).join(" · ")}
        </p>
        {i.description && <p className="mt-1 line-clamp-2 text-[12px]">{i.description}</p>}
      </div>
      {i.state === "installed" ? (
        <span style={{ color: p.success, borderColor: p.success }} className="rounded-full border px-2 py-0.5 text-[11px] font-semibold whitespace-nowrap">
          {tx.installed}
        </span>
      ) : i.state === "pending" ? (
        <span className="rounded-full border border-amber-500 px-2 py-0.5 text-[11px] font-semibold whitespace-nowrap text-amber-600">{tx.pending}</span>
      ) : (
        <span style={{ background: p.accent, color: p.accentFg }} className="rounded-lg px-3 py-1.5 text-[12px] font-semibold whitespace-nowrap">
          {i.approval ? tx.request : tx.install}
        </span>
      )}
    </div>
  );
  const sectionTitle = (s: string) => (
    <p style={{ color: p.muted }} className="mt-1 text-[10px] font-semibold tracking-wide uppercase">
      {s}
    </p>
  );
  return (
    <div
      style={{ background: p.surface, color: p.fg, borderColor: p.line, fontFamily: "'Segoe UI Variable Text','Segoe UI',Inter,system-ui,sans-serif" }}
      className="flex h-[460px] overflow-hidden rounded-xl border shadow-pop"
      aria-label="Preview"
    >
      <aside style={{ background: p.sidebar, borderColor: p.sidebarLine }} className="flex w-[176px] shrink-0 flex-col border-r p-3">
        {look.logo && <img src={look.logo} alt="" className="mb-3 max-h-9 max-w-[150px] self-start object-contain" />}
        <div className="mb-5 flex items-center gap-2">
          {!look.logo && (
            <svg width="28" height="28" viewBox="0 0 32 32" aria-hidden="true">
              <rect width="32" height="32" rx="9" fill={p.accent} />
              {[
                [10, 11],
                [16, 11],
                [10, 17],
                [16, 17],
                [22, 17],
                [13, 23],
              ].map(([x, y]) => (
                <circle key={`${x}${y}`} cx={x} cy={y} r="2.6" fill={p.accentFg} />
              ))}
              <circle cx="22" cy="11" r="2.6" fill={p.accentFg} opacity="0.55" />
              <circle cx="19" cy="23" r="2.6" fill="#2EE6A8" />
            </svg>
          )}
          <div className="min-w-0">
            <p style={{ color: p.sidebarStrong }} className="truncate text-[13px] font-semibold">
              {look.title || product}
            </p>
            <p style={{ color: p.sidebarFg }} className="truncate text-[11px]">
              {pick(look.subtitle, tx.selfService)}
            </p>
          </div>
        </div>
        {nav.map(([k, label, icon]) => (
          <div
            key={k}
            style={k === page ? { background: p.sidebarActive, color: p.sidebarStrong } : { color: p.sidebarFg }}
            className={`mb-1 flex items-center gap-2 rounded-lg px-2.5 py-2 text-[12px] ${k === page ? "font-semibold" : ""}`}
          >
            {icon}
            <span className="flex-1">{label}</span>
            {k === "updates" && (
              <span style={{ background: p.accent, color: p.accentFg }} className="rounded-full px-1.5 text-[10px] font-semibold">
                4
              </span>
            )}
          </div>
        ))}
        <div className="flex-1" />
        <p style={{ color: p.sidebarFg }} className="text-[10px] leading-snug">
          {pick(look.managedBy, tx.managedBy)}
        </p>
        {look.contact && (
          <p style={{ color: p.sidebarStrong }} className="mt-1 flex items-center gap-1 text-[10px] font-semibold">
            {look.contactUrl && <Phone className="size-3" aria-hidden="true" />}
            {look.contact}
          </p>
        )}
      </aside>
      <div className="min-w-0 flex-1 overflow-hidden p-5">
        {page === "software" && (
          <>
            <p className="text-lg font-semibold">{tx.software}</p>
            <p style={{ color: p.muted }} className="mt-1 text-[12px] leading-snug">
              {pick(look.welcome, tx.softwareSub)}
            </p>
            <div style={{ borderColor: p.line, color: p.muted }} className="mt-3 flex items-center gap-2 rounded-lg border px-2.5 py-1.5 text-[12px]">
              <Search className="size-3.5" aria-hidden="true" />
              {tx.search}
            </div>
            {cats.length > 1 && (
              <div className="mt-2 flex flex-wrap gap-1.5">
                {[tx.all, ...cats].map((c, i) => (
                  <span
                    key={c}
                    style={i === 0 ? { background: p.accent, color: p.accentFg } : { background: p.surface2, borderColor: p.line }}
                    className={`rounded-lg px-2.5 py-1 text-[11px] ${i === 0 ? "" : "border"}`}
                  >
                    {c}
                  </span>
                ))}
              </div>
            )}
            <div className="mt-3 space-y-2">
              {featured.length > 0 && featured.length < list.length ? (
                <>
                  {sectionTitle(tx.recommended)}
                  {featured.slice(0, 2).map(card)}
                  {sectionTitle(tx.allPrograms)}
                  {list
                    .filter((i) => !i.featured)
                    .slice(0, 3)
                    .map(card)}
                </>
              ) : (
                list.slice(0, 4).map(card)
              )}
            </div>
          </>
        )}
        {page === "updates" && (
          <>
            <p className="text-lg font-semibold">{tx.updates}</p>
            <p style={{ color: p.muted }} className="mt-1 text-[12px] leading-snug">
              {tx.updatesSub}
            </p>
            <div style={{ borderColor: p.line }} className="mt-4 rounded-xl border p-4">
              <p className="text-[15px] font-semibold">{tx.ready}</p>
              <span style={{ background: p.accent, color: p.accentFg }} className="mt-3 inline-block rounded-lg px-3 py-1.5 text-[12px] font-semibold">
                {tx.installNow}
              </span>
            </div>
          </>
        )}
        {page === "help" && (
          <>
            <p className="text-lg font-semibold">{tx.helpTitle}</p>
            <p style={{ color: p.muted }} className="mt-1 text-[12px] leading-snug">
              {tx.helpSub}
            </p>
            <div style={{ borderColor: p.line }} className="mt-4 space-y-2 rounded-xl border p-4">
              <p className="text-[11px] font-semibold">{tx.subject}</p>
              <div style={{ borderColor: p.line }} className="h-7 rounded-lg border" />
              <p className="text-[11px] font-semibold">{tx.message}</p>
              <div style={{ borderColor: p.line }} className="h-16 rounded-lg border" />
              <span style={{ background: p.accent, color: p.accentFg }} className="inline-block rounded-lg px-3 py-1.5 text-[12px] font-semibold">
                {tx.send}
              </span>
            </div>
          </>
        )}
      </div>
    </div>
  );
}

const emptyPair = { en: "", nl: "" };

function PairFields({
  label,
  hint,
  value,
  onChange,
  max,
  placeholder,
}: {
  label: string;
  hint?: string;
  value: { en: string; nl: string };
  onChange: (v: { en: string; nl: string }) => void;
  max: number;
  placeholder: { en: string; nl: string };
}) {
  return (
    <div className="space-y-1.5">
      <p className="text-sm font-medium">{label}</p>
      <div className="grid gap-2 sm:grid-cols-2">
        {(["en", "nl"] as const).map((l) => (
          <label key={l} className="flex items-center gap-2">
            <span className="w-7 shrink-0 text-xs font-semibold text-muted uppercase">{l}</span>
            <Input value={value[l]} maxLength={max} placeholder={placeholder[l]} onChange={(e) => onChange({ ...value, [l]: e.target.value })} aria-label={`${label} (${l})`} />
          </label>
        ))}
      </div>
      {hint && <p className="text-xs text-muted">{hint}</p>}
    </div>
  );
}

function ColorField({ label, hint, value, fallback, onChange }: { label: string; hint: string; value: string; fallback: string; onChange: (v: string) => void }) {
  const { t } = useTranslation();
  return (
    <Field label={label} hint={hint}>
      {(id) => (
        <div className="flex items-center gap-2">
          <input
            type="color"
            aria-label={label}
            value={isColor(value) ? value : fallback}
            onChange={(e) => onChange(e.target.value.toUpperCase())}
            className="h-9 w-11 cursor-pointer rounded-md border border-line bg-surface p-1"
          />
          <Input id={id} value={value} maxLength={7} placeholder={t("selfservice.look.houseStyle")} onChange={(e) => onChange(e.target.value.trim())} className="font-mono" />
          {value && (
            <Button size="sm" variant="ghost" onClick={() => onChange("")}>
              {t("selfservice.look.reset")}
            </Button>
          )}
        </div>
      )}
    </Field>
  );
}

/** readLogo turns a chosen file into a PNG or JPEG data URL (at most 64 KB). */
function readLogo(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    if (!["image/png", "image/jpeg"].includes(file.type)) return reject(new Error("type"));
    if (file.size > 64 * 1024) return reject(new Error("size"));
    const r = new FileReader();
    r.onload = () => resolve(String(r.result));
    r.onerror = () => reject(new Error("read"));
    r.readAsDataURL(file);
  });
}

/** AppearanceTab sets up how the tray's self-service window looks, next to a live preview. */
export function AppearanceTab() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const { branding } = useBranding();
  const [look, setLook] = useState<SelfServiceLook | null>(null);
  const [items, setItems] = useState<SelfServiceItem[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const [lang, setLang] = useState<TrayLang>(i18n.language.startsWith("nl") ? "nl" : "en");
  const [dark, setDark] = useState(false);
  const [page, setPage] = useState<"software" | "updates" | "help">("software");
  const file = useRef<HTMLInputElement>(null);
  useEffect(() => {
    get<SelfServiceLook>("/selfservice/look")
      .then(setLook)
      .catch((e) => setError(errorText(e)));
    get<{ items: SelfServiceItem[] }>("/selfservice/items")
      .then((r) => setItems(r.items.filter((i) => i.enabled)))
      .catch(() => {});
  }, []);
  // The preview follows the choices: a fixed language or theme shows as such.
  useEffect(() => {
    if (look?.language === "en" || look?.language === "nl") setLang(look.language);
    if (look?.theme === "dark") setDark(true);
    if (look?.theme === "light") setDark(false);
  }, [look?.language, look?.theme]);
  const preview = useMemo<PreviewItem[]>(
    () =>
      [...items]
        .sort((a, b) => Number(b.featured) - Number(a.featured))
        .slice(0, 6)
        .map((i, n) => ({
          id: i.id,
          name: i.displayName || i.packageName,
          publisher: i.publisher,
          description: i.description || i.packageDescription,
          category: i.category,
          approval: i.approval,
          featured: i.featured,
          state: n === 1 ? "installed" : "available",
        })),
    [items],
  );
  if (!look) return error ? <Alert tone="danger">{error}</Alert> : <Spinner />;
  const set = (v: Partial<SelfServiceLook>) => {
    setSaved(false);
    setLook({ ...look, ...v });
  };
  const pickLogo = async (f: File | undefined) => {
    if (!f) return;
    try {
      set({ logo: await readLogo(f) });
      setError(null);
    } catch (e) {
      setError(t(`selfservice.look.logoError.${(e as Error).message}`));
    }
  };
  const save = async () => {
    setBusy(true);
    try {
      setLook(await put<SelfServiceLook>("/selfservice/look", look));
      setSaved(true);
      setError(null);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const seg = (on: boolean) => `rounded-md px-2.5 py-1 text-xs font-medium ${on ? "bg-surface text-fg shadow-card" : "text-muted hover:text-fg"}`;
  return (
    <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.1fr)]">
      <div className="space-y-6">
        {error && <Alert tone="danger">{error}</Alert>}
        {saved && <Alert tone="success">{t("selfservice.look.saved")}</Alert>}
        <Card title={t("selfservice.look.languageTitle")} description={t("selfservice.look.languageHint")}>
          <div className="grid gap-4 sm:grid-cols-2 2xl:grid-cols-3">
            <Field label={t("selfservice.look.language")}>
              {(id) => (
                <Select id={id} value={look.language} onChange={(e) => set({ language: e.target.value as SelfServiceLook["language"] })}>
                  <option value="auto">{t("selfservice.look.languageAuto")}</option>
                  <option value="en">English</option>
                  <option value="nl">Nederlands</option>
                </Select>
              )}
            </Field>
            <Field label={t("selfservice.look.theme")}>
              {(id) => (
                <Select id={id} value={look.theme} onChange={(e) => set({ theme: e.target.value as SelfServiceLook["theme"] })}>
                  <option value="system">{t("selfservice.look.themeSystem")}</option>
                  <option value="light">{t("selfservice.look.themeLight")}</option>
                  <option value="dark">{t("selfservice.look.themeDark")}</option>
                </Select>
              )}
            </Field>
            <Field label={t("selfservice.look.startTab")}>
              {(id) => (
                <Select id={id} value={look.startTab} onChange={(e) => set({ startTab: e.target.value as SelfServiceLook["startTab"] })}>
                  <option value="software">{t("selfservice.look.tabSoftware")}</option>
                  <option value="updates">{t("selfservice.look.tabUpdates")}</option>
                  <option value="help">{t("selfservice.look.tabHelp")}</option>
                </Select>
              )}
            </Field>
          </div>
        </Card>
        <Card title={t("selfservice.look.colorsTitle")} description={t("selfservice.look.colorsHint")}>
          <div className="grid gap-4 sm:grid-cols-2">
            <ColorField label={t("selfservice.look.accent")} hint={t("selfservice.look.accentHint")} value={look.accentColor} fallback={houseAccent} onChange={(v) => set({ accentColor: v })} />
            <ColorField label={t("selfservice.look.sidebar")} hint={t("selfservice.look.sidebarHint")} value={look.sidebarColor} fallback="#F7F8FB" onChange={(v) => set({ sidebarColor: v })} />
          </div>
          <div className="mt-4 space-y-1.5">
            <p className="text-sm font-medium">{t("selfservice.look.logo")}</p>
            <div className="flex flex-wrap items-center gap-3">
              <div className="grid h-14 w-48 place-items-center rounded-md border border-dashed border-line bg-surface-muted">
                {look.logo ? (
                  <img src={look.logo} alt={t("selfservice.look.logo")} className="max-h-10 max-w-44 object-contain" />
                ) : (
                  <span className="text-xs text-muted">{t("selfservice.look.noLogo")}</span>
                )}
              </div>
              <input ref={file} type="file" accept="image/png,image/jpeg" className="hidden" onChange={(e) => pickLogo(e.target.files?.[0])} />
              <Button variant="secondary" size="sm" icon={<ImagePlus className="size-4" />} onClick={() => file.current?.click()}>
                {t("selfservice.look.chooseLogo")}
              </Button>
              {look.logo && (
                <Button variant="ghost" size="sm" icon={<Trash2 className="size-4" />} onClick={() => set({ logo: "" })}>
                  {t("selfservice.look.removeLogo")}
                </Button>
              )}
            </div>
            <p className="text-xs text-muted">{t("selfservice.look.logoHint")}</p>
          </div>
        </Card>
        <Card title={t("selfservice.look.textsTitle")} description={t("selfservice.look.textsHint")}>
          <div className="space-y-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("selfservice.look.title")} hint={t("selfservice.look.titleHint")}>
                {(id) => <Input id={id} value={look.title} maxLength={40} placeholder={branding.productName} onChange={(e) => set({ title: e.target.value })} />}
              </Field>
            </div>
            <PairFields
              label={t("selfservice.look.subtitle")}
              value={look.subtitle}
              max={40}
              onChange={(v) => set({ subtitle: v })}
              placeholder={{ en: trayText.en.selfService, nl: trayText.nl.selfService }}
            />
            <PairFields
              label={t("selfservice.look.managedBy")}
              hint={t("selfservice.look.managedByHint")}
              value={look.managedBy}
              max={120}
              onChange={(v) => set({ managedBy: v })}
              placeholder={{ en: trayText.en.managedBy, nl: trayText.nl.managedBy }}
            />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("selfservice.look.contact")} hint={t("selfservice.look.contactHint")}>
                {(id) => <Input id={id} value={look.contact} maxLength={120} placeholder="Servicedesk 020 123 4567" onChange={(e) => set({ contact: e.target.value })} />}
              </Field>
              <Field label={t("selfservice.look.contactUrl")} hint={t("selfservice.look.contactUrlHint")}>
                {(id) => <Input id={id} value={look.contactUrl} maxLength={300} placeholder="tel:+31201234567" onChange={(e) => set({ contactUrl: e.target.value })} />}
              </Field>
            </div>
            <PairFields
              label={t("selfservice.look.welcome")}
              hint={t("selfservice.look.welcomeHint")}
              value={look.welcome}
              max={300}
              onChange={(v) => set({ welcome: v })}
              placeholder={{ en: trayText.en.softwareSub, nl: trayText.nl.softwareSub }}
            />
          </div>
        </Card>
        <div className="flex justify-end gap-2">
          <Button
            variant="secondary"
            onClick={() =>
              set({
                accentColor: "",
                sidebarColor: "",
                title: "",
                subtitle: emptyPair,
                managedBy: emptyPair,
                welcome: emptyPair,
                contact: "",
                contactUrl: "",
                logo: "",
                theme: "system",
                language: "auto",
                startTab: "software",
              })
            }
          >
            {t("selfservice.look.resetAll")}
          </Button>
          <Button loading={busy} onClick={save}>
            {t("common.save")}
          </Button>
        </div>
      </div>
      <div className="xl:sticky xl:top-4 xl:self-start">
        <Card title={t("selfservice.look.previewTitle")} description={t("selfservice.look.previewHint")}>
          <div className="mb-3 flex flex-wrap items-center gap-2">
            <div className="flex rounded-lg bg-surface-muted p-0.5" role="group" aria-label={t("selfservice.look.previewPage")}>
              {(["software", "updates", "help"] as const).map((k) => (
                <button key={k} type="button" className={seg(page === k)} aria-pressed={page === k} onClick={() => setPage(k)}>
                  {t(`selfservice.look.tab${k.charAt(0).toUpperCase()}${k.slice(1)}`)}
                </button>
              ))}
            </div>
            <div className="flex rounded-lg bg-surface-muted p-0.5" role="group" aria-label={t("selfservice.look.language")}>
              {(["en", "nl"] as const).map((l) => (
                <button key={l} type="button" className={seg(lang === l)} aria-pressed={lang === l} disabled={look.language !== "auto" && look.language !== l} onClick={() => setLang(l)}>
                  {l.toUpperCase()}
                </button>
              ))}
            </div>
            <div className="flex rounded-lg bg-surface-muted p-0.5" role="group" aria-label={t("selfservice.look.theme")}>
              {[false, true].map((d) => (
                <button
                  key={String(d)}
                  type="button"
                  className={seg(dark === d)}
                  aria-pressed={dark === d}
                  disabled={look.theme !== "system" && (look.theme === "dark") !== d}
                  onClick={() => setDark(d)}
                >
                  {d ? t("selfservice.look.themeDark") : t("selfservice.look.themeLight")}
                </button>
              ))}
            </div>
          </div>
          <TrayPreview look={look} lang={lang} dark={dark} page={page} items={preview} product={branding.productName} />
          <p className="mt-3 text-xs text-muted">{items.length ? t("selfservice.look.previewReal") : t("selfservice.look.previewExample")}</p>
        </Card>
      </div>
    </div>
  );
}

/** BulkAddDialog adds several library packages to the catalog at once. */
export function BulkAddDialog({
  packages,
  categories,
  onClose,
  onSaved,
}: {
  packages: SoftwarePackage[];
  categories: string[];
  onClose: () => void;
  onSaved: (added: number, skipped: string[]) => void;
}) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const groups = useGroups();
  const [q, setQ] = useState("");
  const [picked, setPicked] = useState<number[]>([]);
  const [category, setCategory] = useState("");
  const [groupIds, setGroupIds] = useState<number[]>([]);
  const [approval, setApproval] = useState(false);
  const [featured, setFeatured] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const shown = packages.filter((p) => !q || `${p.name} ${p.publisher} ${p.category}`.toLowerCase().includes(q.toLowerCase()));
  const allShown = shown.length > 0 && shown.every((p) => picked.includes(p.id));
  const toggle = (id: number) => setPicked(picked.includes(id) ? picked.filter((x) => x !== id) : [...picked, id]);
  const save = async () => {
    setBusy(true);
    try {
      const r = await post<{ added: SelfServiceItem[]; skipped: string[] }>("/selfservice/items/bulk", { packageIds: picked, category, groupIds, approval, featured });
      onSaved(r.added.length, r.skipped);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("selfservice.bulk.title")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button loading={busy} disabled={picked.length === 0} onClick={save}>
            {t("selfservice.bulk.add", { count: picked.length })}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      <p className="text-sm text-muted">{t("selfservice.bulk.hint")}</p>
      <div className="flex items-center gap-2">
        <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("selfservice.bulk.search")} aria-label={t("selfservice.bulk.search")} />
        <Button
          variant="secondary"
          size="sm"
          disabled={shown.length === 0}
          onClick={() => setPicked(allShown ? picked.filter((id) => !shown.some((p) => p.id === id)) : [...new Set([...picked, ...shown.map((p) => p.id)])])}
        >
          {allShown ? t("selfservice.bulk.none") : t("selfservice.bulk.all")}
        </Button>
      </div>
      <div className="max-h-72 divide-y divide-line overflow-y-auto rounded-md border border-line">
        {shown.length === 0 && <p className="p-4 text-sm text-muted">{t("selfservice.bulk.empty")}</p>}
        {shown.map((p) => (
          <label key={p.id} className="flex cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-surface-muted">
            <input type="checkbox" checked={picked.includes(p.id)} onChange={() => toggle(p.id)} className="size-4 accent-primary" />
            <span className="min-w-0 flex-1">
              <span className="block truncate font-medium">{p.name}</span>
              <span className="flex flex-wrap items-center gap-2 text-xs text-muted">
                <SourceBadge source={p.source} />
                <PlatformBadge platform={p.platform} />
                {[p.publisher, p.version].filter(Boolean).join(" · ")}
              </span>
            </span>
            {p.category && <Badge>{categoryLabel(p.category, i18n.language)}</Badge>}
          </label>
        ))}
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t("selfservice.category")} hint={t("selfservice.bulk.categoryHint")}>
          {(id) => (
            <>
              <Input id={id} value={category} maxLength={60} list="ss-bulk-categories" placeholder={t("selfservice.bulk.categoryAuto")} onChange={(e) => setCategory(e.target.value)} />
              <datalist id="ss-bulk-categories">
                {categories.map((c) => (
                  <option key={c} value={c} />
                ))}
              </datalist>
            </>
          )}
        </Field>
        <div className="space-y-3 pt-1">
          <Switch checked={approval} onChange={setApproval} label={t("selfservice.approvalSwitch")} description={t("selfservice.approvalHint")} />
          <Switch checked={featured} onChange={setFeatured} label={t("selfservice.featuredSwitch")} description={t("selfservice.featuredHint")} />
        </div>
      </div>
      <div className="space-y-2">
        <p className="text-sm font-medium">{t("selfservice.visibleTo")}</p>
        <p className="text-xs text-muted">{t("selfservice.visibleToHint")}</p>
        <div className="grid max-h-40 gap-1 overflow-y-auto rounded-md border border-line p-2 sm:grid-cols-2">
          {(groups ?? []).map((g) => (
            <label key={g.id} className="flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-surface-muted">
              <input
                type="checkbox"
                checked={groupIds.includes(g.id)}
                onChange={() => setGroupIds(groupIds.includes(g.id) ? groupIds.filter((x) => x !== g.id) : [...groupIds, g.id])}
                className="accent-primary"
              />
              {g.name}
            </label>
          ))}
        </div>
      </div>
    </Modal>
  );
}

export function FeaturedStar() {
  const { t } = useTranslation();
  return <Star className="size-3.5 fill-current text-primary" aria-label={t("selfservice.featured")} />;
}
