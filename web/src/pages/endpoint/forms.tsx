import { useTranslation } from "react-i18next";
import { Ban, Check, Disc3, Eye, Keyboard, Lock, Mouse, Smartphone, Usb, type LucideIcon } from "lucide-react";
import type {
  AccessLevels,
  DesktopIconKey,
  DeviceAccess,
  DeviceControlSettings,
  StorageClass,
  Platform,
  SecurityBaselineSettings,
  WorkstationSettings,
  WorkstationStep,
} from "../../api";
import { Alert, Switch } from "../../components/ui";
import { DesktopForm } from "../configurations/forms";

// Segmented picks one of a few options.
export function Segmented<T extends string>({ value, options, onChange, label }: { value: T; options: { value: T; label: string; icon?: LucideIcon }[]; onChange: (v: T) => void; label: string }) {
  return (
    <div role="radiogroup" aria-label={label} className="inline-flex w-fit max-w-full flex-wrap gap-1 rounded-lg border border-line bg-surface-muted/60 p-1">
      {options.map((o) => {
        const on = o.value === value;
        const Icon = o.icon;
        return (
          <button
            key={o.value || "none"}
            type="button"
            role="radio"
            aria-checked={on}
            onClick={() => onChange(o.value)}
            className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-all outline-none focus-visible:ring-2 focus-visible:ring-primary ${
              on ? "bg-surface text-fg shadow-sm ring-1 ring-line" : "text-muted hover:text-fg"
            }`}
          >
            {Icon && <Icon className={`size-4 ${on ? "text-primary" : ""}`} />}
            {o.label}
          </button>
        );
      })}
    </div>
  );
}

const accessIcons: Record<string, LucideIcon> = { none: Check, readonly: Eye, block: Ban, encrypted: Lock };
const kindIcons: Record<StorageClass, LucideIcon> = { removableStorage: Usb, phones: Smartphone, optical: Disc3 };

export function DeviceControlForm({ value, onChange, platform, levels }: { value: DeviceControlSettings; onChange: (v: DeviceControlSettings) => void; platform: Platform; levels: AccessLevels }) {
  const { t } = useTranslation();
  const set = (patch: Partial<DeviceControlSettings>) => onChange({ ...value, ...patch });
  const kinds = (["removableStorage", "phones", "optical"] as StorageClass[]).filter((k) => levels[platform]?.[k]);
  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-3 rounded-lg border border-success/30 bg-success/5 px-4 py-3 text-sm">
        <span className="flex items-center gap-1.5 text-success">
          <Mouse className="size-4" />
          <Keyboard className="size-4" />
        </span>
        <span>{t("endpoint.dc.inputSafe")}</span>
      </div>
      <div className="divide-y divide-line rounded-lg border border-line">
        {kinds.map((k) => {
          const Icon = kindIcons[k];
          const current = (value[k] ?? "") as DeviceAccess;
          return (
            <div key={k} className="flex flex-col gap-3 p-4 2xl:flex-row 2xl:items-center 2xl:justify-between">
              <div className="flex items-start gap-3">
                <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
                  <Icon className="size-5" />
                </span>
                <div>
                  <p className="font-medium">{t(`endpoint.dc.kinds.${k}`)}</p>
                  <p className="text-xs text-muted">{t(`endpoint.dc.kindHints.${k}`)}</p>
                </div>
              </div>
              <Segmented<DeviceAccess>
                label={t(`endpoint.dc.kinds.${k}`)}
                value={current}
                onChange={(v) => set({ [k]: v } as Partial<DeviceControlSettings>)}
                options={(levels[platform]?.[k] ?? []).map((l) => ({ value: l, label: t(`endpoint.dc.levels.${l || "none"}`), icon: accessIcons[l || "none"] }))}
              />
            </div>
          );
        })}
      </div>
      {value.removableStorage === "encrypted" && <Alert tone="info">{t("endpoint.dc.encryptedHint")}</Alert>}
      {value.removableStorage === "block" && <Alert tone="warning">{t(platform === "windows" ? "endpoint.dc.blockHintWin" : "endpoint.dc.blockHintLinux")}</Alert>}
      {platform === "windows" && (
        <div className="grid gap-4 sm:grid-cols-2">
          <Switch checked={!!value.blockExecute} onChange={(v) => set({ blockExecute: v })} label={t("endpoint.dc.blockExecute")} description={t("endpoint.dc.blockExecuteHint")} />
          <Switch checked={!!value.disableAutorun} onChange={(v) => set({ disableAutorun: v })} label={t("endpoint.dc.autorun")} description={t("endpoint.dc.autorunHint")} />
        </div>
      )}
    </div>
  );
}

export const baselineKeys: (keyof SecurityBaselineSettings)[] = ["defenderRealtime", "puaProtection", "cloudProtection", "smartScreen", "firewallOn", "disableLlmnr", "disableSmb1"];

export function SecurityBaselineForm({ value, onChange }: { value: SecurityBaselineSettings; onChange: (v: SecurityBaselineSettings) => void }) {
  const { t } = useTranslation();
  return (
    <div className="space-y-5">
      <div className="grid gap-5 sm:grid-cols-2">
        {baselineKeys.map((k) => (
          <Switch key={k} checked={!!value[k]} onChange={(v) => onChange({ ...value, [k]: v })} label={t(`endpoint.sb.${k}`)} description={t(`endpoint.sb.${k}Hint`)} />
        ))}
      </div>
      <Alert tone="info">{t("endpoint.sb.hint")}</Alert>
    </div>
  );
}

export const iconKeys: DesktopIconKey[] = ["thisPc", "recycleBin", "userFiles", "network", "controlPanel"];

// DesktopPreview draws a small Windows desktop with the chosen look.
export function DesktopPreview({ look, wallpaper }: { look: WorkstationSettings; wallpaper: boolean }) {
  const { t } = useTranslation();
  const dark = look.theme === "dark";
  const left = look.taskbarAlign === "left";
  const icons = iconKeys.filter((k) => look.icons?.[k] === true || (look.icons?.[k] === undefined && k === "recycleBin"));
  return (
    <figure className="space-y-2">
      <div
        className="relative aspect-[16/10] overflow-hidden rounded-xl border border-line shadow-card"
        style={{
          background: wallpaper
            ? "linear-gradient(135deg, var(--color-primary) 0%, color-mix(in oklab, var(--color-primary) 40%, #0b1020) 100%)"
            : dark
              ? "radial-gradient(circle at 30% 30%, #1e3a8a, #020617)"
              : "radial-gradient(circle at 30% 30%, #bfdbfe, #3b82f6)",
        }}
        aria-hidden
      >
        <div className="absolute top-3 left-3 grid gap-2">
          {icons.map((k) => (
            <div key={k} className="flex w-14 flex-col items-center gap-1">
              <span className="size-6 rounded-md bg-white/80 shadow" />
              <span className="truncate text-[9px] leading-none text-white drop-shadow">{t(`endpoint.ws.icons.${k}`)}</span>
            </div>
          ))}
        </div>
        <div className={`absolute inset-x-0 bottom-0 flex h-8 items-center gap-1.5 px-3 backdrop-blur ${dark ? "bg-black/70" : "bg-white/75"} ${left ? "justify-start" : "justify-center"}`}>
          <span className={`size-4 rounded-sm ${dark ? "bg-sky-400" : "bg-sky-600"}`} />
          {look.search !== "hidden" &&
            (look.search === "box" ? (
              <span className={`h-4 w-20 rounded-full ${dark ? "bg-white/20" : "bg-black/10"}`} />
            ) : (
              <span className={`size-4 rounded-full ${dark ? "bg-white/30" : "bg-black/15"}`} />
            ))}
          {!look.hideTaskView && <span className={`size-4 rounded-sm ${dark ? "bg-white/30" : "bg-black/15"}`} />}
          {[0, 1, 2].map((i) => (
            <span key={i} className={`size-4 rounded-sm ${dark ? "bg-white/40" : "bg-black/25"}`} />
          ))}
          {!look.hideWidgets && <span className={`absolute left-3 size-4 rounded-sm ${left ? "hidden" : ""} ${dark ? "bg-amber-300/70" : "bg-amber-400/80"}`} />}
        </div>
      </div>
      <figcaption className="text-center text-xs text-muted">{t("endpoint.ws.previewCaption")}</figcaption>
    </figure>
  );
}

type Tri = "" | "show" | "hide";

export function WorkstationForm({ value, onChange }: { value: WorkstationStep; onChange: (v: WorkstationStep) => void }) {
  const { t } = useTranslation();
  const look = value.look ?? {};
  const setLook = (patch: Partial<WorkstationSettings>) => onChange({ ...value, look: { ...look, ...patch } });
  const setIcon = (k: DesktopIconKey, v: Tri) => {
    const icons = { ...(look.icons ?? {}) };
    if (v === "") delete icons[k];
    else icons[k] = v === "show";
    setLook({ icons });
  };
  const opt = <T extends string>(prefix: string, values: readonly T[]) => values.map((v) => ({ value: v, label: t(`${prefix}.${v || "none"}` as string) }));
  return (
    <div className="space-y-6">
      <section className="space-y-4">
        <h3 className="text-sm font-semibold">{t("endpoint.ws.wallpaperTitle")}</h3>
        <DesktopForm value={value} onChange={(d) => onChange({ ...d, look })} />
      </section>
      <div className="grid gap-8 border-t border-line pt-6 2xl:grid-cols-[1fr_300px]">
        <div className="min-w-0 space-y-6">
          <section className="space-y-4">
            <h3 className="text-sm font-semibold">{t("endpoint.ws.lookTitle")}</h3>
            <div className="grid gap-3 sm:grid-cols-[150px_1fr] sm:items-center">
              <span className="text-sm text-muted">{t("endpoint.ws.theme")}</span>
              <Segmented label={t("endpoint.ws.theme")} value={look.theme ?? ""} onChange={(theme) => setLook({ theme })} options={opt("endpoint.ws.themes", ["", "light", "dark"] as const)} />
              <span className="text-sm text-muted">{t("endpoint.ws.taskbar")}</span>
              <Segmented label={t("endpoint.ws.taskbar")} value={look.taskbarAlign ?? ""} onChange={(taskbarAlign) => setLook({ taskbarAlign })} options={opt("endpoint.ws.align", ["", "left", "center"] as const)} />
              <span className="text-sm text-muted">{t("endpoint.ws.search")}</span>
              <Segmented label={t("endpoint.ws.search")} value={look.search ?? ""} onChange={(search) => setLook({ search })} options={opt("endpoint.ws.searchModes", ["", "hidden", "icon", "box"] as const)} />
            </div>
            <div className="grid gap-4 pt-2 sm:grid-cols-2">
              <Switch checked={!!look.hideWidgets} onChange={(hideWidgets) => setLook({ hideWidgets })} label={t("endpoint.ws.hideWidgets")} />
              <Switch checked={!!look.disableCopilot} onChange={(disableCopilot) => setLook({ disableCopilot })} label={t("endpoint.ws.disableCopilot")} description={t("endpoint.ws.disableCopilotHint")} />
              <Switch checked={!!look.hideTaskView} onChange={(hideTaskView) => setLook({ hideTaskView })} label={t("endpoint.ws.hideTaskView")} />
              <Switch checked={!!look.showExtensions} onChange={(showExtensions) => setLook({ showExtensions })} label={t("endpoint.ws.showExtensions")} />
            </div>
          </section>
          <section className="space-y-3 border-t border-line pt-6">
            <h3 className="text-sm font-semibold">{t("endpoint.ws.iconsTitle")}</h3>
            <div className="grid gap-3 sm:grid-cols-[150px_1fr] sm:items-center">
              {iconKeys.map((k) => {
                const cur: Tri = look.icons?.[k] === undefined ? "" : look.icons[k] ? "show" : "hide";
                return (
                  <div key={k} className="contents">
                    <span className="text-sm text-muted">{t(`endpoint.ws.icons.${k}`)}</span>
                    <Segmented<Tri> label={t(`endpoint.ws.icons.${k}`)} value={cur} onChange={(v) => setIcon(k, v)} options={opt("endpoint.ws.tri", ["", "show", "hide"] as Tri[])} />
                  </div>
                );
              })}
            </div>
          </section>
          <Alert tone="info">{t("endpoint.ws.hint")}</Alert>
        </div>
        <div className="order-first w-full max-w-sm 2xl:sticky 2xl:top-6 2xl:order-none 2xl:max-w-none 2xl:self-start">
          <DesktopPreview look={look} wallpaper={!!value.wallpaper} />
        </div>
      </div>
    </div>
  );
}
