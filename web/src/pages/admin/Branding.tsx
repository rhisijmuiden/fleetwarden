import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Check, ImageUp, RotateCcw, Trash2 } from "lucide-react";
import { api, del, put, type Branding as BrandingT } from "../../api";
import { useBranding } from "../../branding";
import { Alert, Button, Card, Field, Input, PageHeader, useErrorText } from "../../components/ui";
import { defaultStyle, houseStyle, houseStyles, type HouseStyle } from "../../houseStyles";

const defaultsOf = (hs: HouseStyle) => ({
  primaryColor: hs.light.primary,
  primaryColorDark: hs.dark.primary,
  sidebarColor: hs.light.sidebar,
});

// StylePreview draws a small sketch of a house style: top bar with the area dock, left menu and a card.
function StylePreview({ hs }: { hs: HouseStyle }) {
  const c = hs.light as HouseStyle["light"] & Record<string, string | undefined>;
  const dockActive = c["dock-active"] ?? c.ink ?? c.sidebar;
  const sidebarDark = c.sidebar.toLowerCase() !== c.background.toLowerCase();
  const line = sidebarDark ? "rgb(255 255 255 / 0.25)" : (c.border ?? "#e4e7ef");
  return (
    <div className="flex h-20 flex-col overflow-hidden rounded-md border border-line" style={{ background: c.background }} aria-hidden>
      <div className="flex h-5 shrink-0 items-center gap-1.5 px-2" style={{ borderBottom: `1px solid ${c.border ?? "transparent"}` }}>
        <img src={hs.logo} alt="" className="size-3 rounded-[3px]" />
        <span className="flex h-3 items-center gap-0.5 rounded-full px-0.5" style={{ background: c.surface, boxShadow: `0 0 0 1px ${c.border ?? "transparent"}` }}>
          <span className="h-2 w-4 rounded-full" style={{ background: dockActive }} />
          <span className="h-1 w-3 rounded-full" style={{ background: c.border ?? "#e4e7ef" }} />
          <span className="h-1 w-3 rounded-full" style={{ background: c.border ?? "#e4e7ef" }} />
        </span>
      </div>
      <div className="flex flex-1">
        <div className="flex w-1/4 flex-col gap-1.5 p-2" style={{ background: c.sidebar }}>
          <span className="h-1.5 w-full rounded-sm" style={{ background: sidebarDark ? (c.accent ?? c.primary) : c.surface, boxShadow: sidebarDark ? undefined : `0 0 0 1px ${line}` }} />
          <span className="h-1 w-2/3 rounded-full" style={{ background: line }} />
          <span className="h-1 w-1/2 rounded-full" style={{ background: line }} />
        </div>
        <div className="flex flex-1 flex-col p-2">
          <div className="flex flex-1 items-end gap-1.5 rounded-sm p-1.5" style={{ background: c.surface }}>
            <span className="h-3 w-8 rounded-sm" style={{ background: c.primary }} />
            {c.accent && <span className="size-3 rounded-full" style={{ background: c.accent }} />}
          </div>
        </div>
      </div>
    </div>
  );
}

function ColorField({ label, value, fallback, onChange }: { label: string; value: string; fallback: string; onChange: (v: string) => void }) {
  const { t } = useTranslation();
  return (
    <Field label={label}>
      {(id) => (
        <div className="flex gap-2">
          <input
            type="color"
            aria-label={label}
            value={(value || fallback).toLowerCase()}
            onChange={(e) => onChange(e.target.value)}
            className="h-9 w-12 shrink-0 cursor-pointer rounded-md border border-line bg-surface p-1"
          />
          <Input id={id} value={value} placeholder={fallback} onChange={(e) => onChange(e.target.value)} className="font-mono" maxLength={7} />
          {value && <Button variant="ghost" aria-label={t("branding.reset")} title={t("branding.reset")} icon={<RotateCcw className="size-4" />} onClick={() => onChange("")} />}
        </div>
      )}
    </Field>
  );
}

function AssetPicker({ name, has, revision, onChange }: { name: "logo" | "favicon"; has: boolean; revision: number; onChange: (b: BrandingT) => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const input = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string | null>(null);
  const upload = async (file: File) => {
    setError(null);
    try {
      onChange(await api<BrandingT>("PUT", `/settings/branding/${name}`, file));
    } catch (e) {
      setError(errorText(e));
    }
  };
  return (
    <div className="space-y-3">
      <div className="flex items-center gap-4">
        <div className="grid size-16 shrink-0 place-items-center rounded-lg border border-line bg-surface-muted">
          {has ? <img src={`/api/v1/branding/${name}?v=${revision}`} alt="" className="max-h-12 max-w-12" /> : <span className="text-xs text-muted">{t("branding.default")}</span>}
        </div>
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" size="sm" icon={<ImageUp className="size-4" />} onClick={() => input.current?.click()}>
            {t("branding.upload")}
          </Button>
          {has && (
            <Button variant="ghost" size="sm" icon={<Trash2 className="size-4" />} onClick={() => void del<BrandingT>(`/settings/branding/${name}`).then(onChange)}>
              {t("branding.remove")}
            </Button>
          )}
        </div>
        <input
          ref={input}
          type="file"
          hidden
          accept="image/png,image/svg+xml,image/jpeg,image/webp,image/x-icon"
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) void upload(f);
            e.target.value = "";
          }}
        />
      </div>
      {error && <Alert tone="danger">{error}</Alert>}
    </div>
  );
}

export function Branding() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const { branding, reload } = useBranding();
  const [form, setForm] = useState({ productName: "", primaryColor: "", primaryColorDark: "", sidebarColor: "", style: defaultStyle as string });
  const defaults = defaultsOf(houseStyle(form.style));
  const [msg, setMsg] = useState<{ tone: "success" | "danger"; text: string } | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setForm({
      productName: branding.productName === "FleetWarden" ? "" : branding.productName,
      primaryColor: branding.primaryColor,
      primaryColorDark: branding.primaryColorDark,
      sidebarColor: branding.sidebarColor,
      style: houseStyle(branding.style).key,
    });
  }, [branding.productName, branding.primaryColor, branding.primaryColorDark, branding.sidebarColor, branding.style]);

  const save = async (e?: { preventDefault(): void }) => {
    e?.preventDefault();
    setBusy(true);
    setMsg(null);
    try {
      await put("/settings/branding", form);
      reload();
      setMsg({ tone: "success", text: t("common.saved") });
    } catch (err) {
      setMsg({ tone: "danger", text: errorText(err) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-6">
      <PageHeader title={t("branding.title")} description={t("branding.subtitle")} />
      {msg && <Alert tone={msg.tone}>{msg.text}</Alert>}
      <Card title={t("branding.style")} description={t("branding.styleHint")}>
        <div role="radiogroup" aria-label={t("branding.style")} className="grid gap-3 sm:grid-cols-3">
          {houseStyles.map((hs) => {
            const on = form.style === hs.key;
            return (
              <button
                key={hs.key}
                type="button"
                role="radio"
                aria-checked={on}
                onClick={() => setForm({ ...form, style: hs.key })}
                className={`space-y-3 rounded-lg border p-3 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${
                  on ? "border-primary bg-primary/5 ring-1 ring-primary" : "border-line hover:border-primary/40"
                }`}
              >
                <StylePreview hs={hs} />
                <div className="flex items-start gap-2">
                  <div className="min-w-0 flex-1">
                    <p className="text-sm font-semibold">
                      {hs.name}
                      {hs.key === defaultStyle && <span className="ml-2 text-xs font-normal text-muted">{t("branding.styleDefault")}</span>}
                    </p>
                    <p className="text-xs text-muted">{t(`branding.styles.${hs.key}`)}</p>
                  </div>
                  {on && <Check className="size-4 shrink-0 text-primary" />}
                </div>
              </button>
            );
          })}
        </div>
        <div className="mt-4">
          <Button onClick={() => void save()} loading={busy} disabled={form.style === houseStyle(branding.style).key}>
            {t("branding.styleApply")}
          </Button>
        </div>
      </Card>
      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={t("branding.identity")}>
          <form onSubmit={save} className="space-y-5">
            <Field label={t("branding.productName")} hint={t("branding.productNameHint")}>
              {(id) => <Input id={id} maxLength={40} value={form.productName} placeholder="FleetWarden" onChange={(e) => setForm({ ...form, productName: e.target.value })} />}
            </Field>
            <ColorField label={t("branding.primary")} value={form.primaryColor} fallback={defaults.primaryColor} onChange={(v) => setForm({ ...form, primaryColor: v })} />
            <ColorField label={t("branding.primaryDark")} value={form.primaryColorDark} fallback={defaults.primaryColorDark} onChange={(v) => setForm({ ...form, primaryColorDark: v })} />
            <ColorField label={t("branding.sidebar")} value={form.sidebarColor} fallback={defaults.sidebarColor} onChange={(v) => setForm({ ...form, sidebarColor: v })} />
            <Button type="submit" loading={busy}>
              {t("common.save")}
            </Button>
          </form>
        </Card>
        <div className="space-y-6">
          <Card title={t("branding.logo")} description={t("branding.logoHint")}>
            <AssetPicker name="logo" has={branding.hasLogo} revision={branding.revision} onChange={reload} />
          </Card>
          <Card title={t("branding.favicon")} description={t("branding.faviconHint")}>
            <AssetPicker name="favicon" has={branding.hasFavicon} revision={branding.revision} onChange={reload} />
          </Card>
          <Card title={t("branding.preview")}>
            <div className="flex flex-wrap items-center gap-3">
              <Button>{t("branding.previewButton")}</Button>
              <Button variant="secondary">{t("branding.previewSecondary")}</Button>
              <span className="text-sm font-medium text-primary">{t("branding.previewLink")}</span>
            </div>
          </Card>
        </div>
      </div>
    </div>
  );
}
