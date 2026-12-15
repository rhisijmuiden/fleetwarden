import { useId, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { Ban, Bell, CalendarClock, ChevronDown, FolderX, Globe, House, Laptop, Lock, MonitorSmartphone, Network, PowerOff, ShieldHalf, UsersRound, Wifi, type LucideIcon } from "lucide-react";
import type { DefenderScanDay, DefenderSettings, RdpProfile, RemoteDesktopSettings } from "../../api";
import { Alert, Badge, Field, Input, Select, Switch } from "../../components/ui";
import { ListInput } from "../configurations/forms";
import { Segmented } from "./forms";

// Forms for PCs that are not joined to a domain: what group policy would
// otherwise set. Remote Desktop and Microsoft Defender Antivirus.

// Section is a block of a step with an icon, a title and a one-line
// summary of what it sets. Collapsible ones use <details>, so they work
// with the keyboard and screen readers without extra code.
function Section({
  icon: Icon,
  title,
  summary,
  children,
  collapsible,
  defaultOpen = true,
}: {
  icon: LucideIcon;
  title: string;
  summary?: ReactNode;
  children: ReactNode;
  collapsible?: boolean;
  defaultOpen?: boolean;
}) {
  const head = (
    <>
      <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">
        <Icon className="size-5" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block text-sm font-semibold">{title}</span>
        {summary && <span className="block truncate text-xs text-muted">{summary}</span>}
      </span>
    </>
  );
  if (!collapsible)
    return (
      <section className="rounded-lg border border-line bg-surface">
        <header className="flex items-center gap-3 border-b border-line px-4 py-3">{head}</header>
        <div className="space-y-5 p-4">{children}</div>
      </section>
    );
  return (
    <details open={defaultOpen} className="group rounded-lg border border-line bg-surface">
      <summary className="flex cursor-pointer list-none items-center gap-3 rounded-lg px-4 py-3 outline-none select-none focus-visible:ring-2 focus-visible:ring-primary [&::-webkit-details-marker]:hidden">
        {head}
        <ChevronDown className="size-4 shrink-0 text-muted transition-transform group-open:rotate-180" aria-hidden />
      </summary>
      <div className="space-y-5 border-t border-line p-4">{children}</div>
    </details>
  );
}

// Row lays out a label and a control side by side on wide screens.
function Row({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid gap-2 sm:grid-cols-[180px_1fr] sm:items-start">
      <span className="pt-1.5 text-sm text-muted">{label}</span>
      <div className="min-w-0 space-y-1.5">
        {children}
        {hint && <p className="text-xs text-muted">{hint}</p>}
      </div>
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Remote Desktop                                                     */
/* ------------------------------------------------------------------ */

export const rdpDefaults = (): RemoteDesktopSettings => ({ enabled: true, requireNla: true, users: [], allowFrom: "LocalSubnet", noDrives: false, noClipboard: false });

export const rdpIdleMinutes = [0, 1, 5, 10, 15, 30, 60, 120, 180, 360, 480, 720, 960, 1080, 1440];
const rdpProfiles: RdpProfile[] = ["domain", "private", "public"];
const profileIcons: Record<RdpProfile, LucideIcon> = { domain: Network, private: House, public: Wifi };

const idleLabel = (m: number, t: TFunction) => (m === 0 ? t("endpoint.rdp.idleNever") : m < 60 ? t("endpoint.rdp.minutes", { count: m }) : t("endpoint.rdp.hours", { count: m / 60 }));

export function rdpSummary(r: RemoteDesktopSettings, t: TFunction): string[] {
  if (!r.enabled) return [t("endpoint.rdp.sumOff")];
  const out = [t("endpoint.rdp.sumOn")];
  const from = (r.allowFrom ?? "").trim();
  out.push(!from ? t("endpoint.rdp.sumFromAll") : from.toLowerCase() === "localsubnet" ? t("endpoint.rdp.sumFromSubnet") : t("endpoint.rdp.sumFrom", { from }));
  if (r.users?.length) out.push(t("endpoint.rdp.sumUsers", { count: r.users.length }));
  if (r.requireNla) out.push("NLA");
  if (r.idleMinutes) out.push(t("endpoint.rdp.sumIdle", { time: idleLabel(r.idleMinutes, t).toLowerCase() }));
  return out;
}

export function RemoteDesktopForm({ value, onChange }: { value: RemoteDesktopSettings; onChange: (v: RemoteDesktopSettings) => void }) {
  const { t } = useTranslation();
  const set = (patch: Partial<RemoteDesktopSettings>) => onChange({ ...value, ...patch });
  const profiles = value.profiles ?? [];
  const profileOn = (p: RdpProfile) => profiles.length === 0 || profiles.includes(p);
  const toggleProfile = (p: RdpProfile) => {
    const cur = profiles.length ? profiles : rdpProfiles;
    const next = cur.includes(p) ? cur.filter((x) => x !== p) : [...cur, p];
    if (next.length === 0) return; // at least one; none would mean all
    set({ profiles: next.length === rdpProfiles.length ? [] : rdpProfiles.filter((x) => next.includes(x)) });
  };
  const from = value.allowFrom ?? "";
  const quick: { label: string; value: string }[] = [
    { label: t("endpoint.rdp.fromSubnet"), value: "LocalSubnet" },
    { label: t("endpoint.rdp.fromAll"), value: "" },
  ];
  const fromId = useId();
  const choices: { on: boolean; icon: LucideIcon; title: string; text: string }[] = [
    { on: true, icon: MonitorSmartphone, title: t("endpoint.rdp.on"), text: t("endpoint.rdp.onText") },
    { on: false, icon: PowerOff, title: t("endpoint.rdp.off"), text: t("endpoint.rdp.offText") },
  ];
  return (
    <div className="space-y-5">
      <div role="radiogroup" aria-label={t("endpoint.steps.remoteDesktop.title")} className="grid gap-3 sm:grid-cols-2">
        {choices.map((c) => {
          const on = value.enabled === c.on;
          return (
            <button
              key={String(c.on)}
              type="button"
              role="radio"
              aria-checked={on}
              onClick={() => (c.on ? onChange({ ...rdpDefaults(), ...value, enabled: true }) : set({ enabled: false }))}
              className={`flex items-start gap-3 rounded-xl border p-4 text-left transition-all outline-none focus-visible:ring-2 focus-visible:ring-primary ${on ? "border-primary bg-primary/5 ring-2 ring-primary/30" : "border-line hover:border-primary/60"}`}
            >
              <c.icon className={`mt-0.5 size-6 shrink-0 ${on ? "text-primary" : "text-muted"}`} />
              <span>
                <span className="block font-medium">{c.title}</span>
                <span className="block text-xs text-muted">{c.text}</span>
              </span>
            </button>
          );
        })}
      </div>

      {!value.enabled ? (
        <Alert tone="info">{t("endpoint.rdp.offHint")}</Alert>
      ) : (
        <>
          <Alert tone="info" title={t("endpoint.rdp.editionTitle")}>
            {t("endpoint.rdp.editionText")}
          </Alert>

          <Section icon={UsersRound} title={t("endpoint.rdp.whoTitle")} summary={value.users?.length ? t("endpoint.rdp.sumUsers", { count: value.users.length }) : t("endpoint.rdp.onlyAdmins")}>
            <Field label={t("endpoint.rdp.users")} hint={t("endpoint.rdp.usersHint")}>
              {(id) => <ListInput id={id} value={value.users} onChange={(users) => set({ users })} placeholder={"AzureAD\\anna@contoso.com\nbeheer\nCONTOSO\\Support"} rows={4} />}
            </Field>
          </Section>

          <Section icon={Globe} title={t("endpoint.rdp.accessTitle")} summary={rdpSummary(value, t)[1]}>
            <div className="space-y-1.5">
              <label htmlFor={fromId} className="block text-sm font-medium">
                {t("endpoint.rdp.allowFrom")}
              </label>
              <div className="flex flex-col gap-2 sm:flex-row">
                <Input
                  id={fromId}
                  value={from}
                  onChange={(e) => set({ allowFrom: e.target.value })}
                  placeholder={t("endpoint.rdp.fromAllPlaceholder")}
                  className="font-mono text-xs"
                  aria-describedby={`${fromId}-hint`}
                />
                <div className="flex gap-2">
                  {quick.map((q) => {
                    const on = from.trim().toLowerCase() === q.value.toLowerCase();
                    return (
                      <button
                        key={q.label}
                        type="button"
                        aria-pressed={on}
                        onClick={() => set({ allowFrom: q.value })}
                        className={`h-9 shrink-0 rounded-md border px-3 text-xs font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${on ? "border-primary bg-primary/10 text-primary" : "border-line text-muted hover:bg-surface-muted hover:text-fg"}`}
                      >
                        {q.label}
                      </button>
                    );
                  })}
                </div>
              </div>
              <p id={`${fromId}-hint`} className="text-xs text-muted">
                {t("endpoint.rdp.allowFromHint")}
              </p>
            </div>
            {!from.trim() && <Alert tone="warning">{t("endpoint.rdp.openWarning")}</Alert>}

            <div className="space-y-1.5">
              <p className="text-sm font-medium" id={`${fromId}-profiles`}>
                {t("endpoint.rdp.profiles")}
              </p>
              <div role="group" aria-labelledby={`${fromId}-profiles`} className="flex flex-wrap gap-2">
                {rdpProfiles.map((p) => {
                  const on = profileOn(p);
                  const Icon = profileIcons[p];
                  return (
                    <button
                      key={p}
                      type="button"
                      aria-pressed={on}
                      onClick={() => toggleProfile(p)}
                      className={`inline-flex h-9 items-center gap-1.5 rounded-full border px-3.5 text-sm transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${on ? "border-primary bg-primary/10 font-medium text-primary" : "border-line text-muted hover:bg-surface-muted hover:text-fg"}`}
                    >
                      <Icon className="size-4" />
                      {t(`configs.firewall.profileNames.${p}`)}
                    </button>
                  );
                })}
              </div>
              <p className="text-xs text-muted">{t("endpoint.rdp.profilesHint")}</p>
            </div>
            {profileOn("public") && from.trim().toLowerCase() !== "localsubnet" && <Alert tone="warning">{t("endpoint.rdp.publicWarning")}</Alert>}
          </Section>

          <Section
            icon={Laptop}
            title={t("endpoint.rdp.sessionTitle")}
            summary={[value.requireNla ? "NLA" : "", value.idleMinutes ? t("endpoint.rdp.sumIdle", { time: idleLabel(value.idleMinutes, t).toLowerCase() }) : t("endpoint.rdp.sumIdleNever")]
              .filter(Boolean)
              .join(" · ")}
          >
            <div className="grid gap-5 sm:grid-cols-2">
              <Switch checked={!!value.requireNla} onChange={(requireNla) => set({ requireNla })} label={t("endpoint.rdp.nla")} description={t("endpoint.rdp.nlaHint")} />
              <Switch checked={!!value.noDrives} onChange={(noDrives) => set({ noDrives })} label={t("endpoint.rdp.noDrives")} description={t("endpoint.rdp.noDrivesHint")} />
              <Switch checked={!!value.noClipboard} onChange={(noClipboard) => set({ noClipboard })} label={t("endpoint.rdp.noClipboard")} description={t("endpoint.rdp.noClipboardHint")} />
            </div>
            {!value.requireNla && <Alert tone="warning">{t("endpoint.rdp.nlaWarning")}</Alert>}
            <Row label={t("endpoint.rdp.idle")} hint={t("endpoint.rdp.idleHint")}>
              <Select aria-label={t("endpoint.rdp.idle")} value={String(value.idleMinutes ?? 0)} onChange={(e) => set({ idleMinutes: Number(e.target.value) || undefined })} className="sm:max-w-xs">
                {rdpIdleMinutes.map((m) => (
                  <option key={m} value={m}>
                    {idleLabel(m, t)}
                  </option>
                ))}
              </Select>
            </Row>
          </Section>
        </>
      )}
    </div>
  );
}

/* ------------------------------------------------------------------ */
/* Microsoft Defender Antivirus                                       */
/* ------------------------------------------------------------------ */

export const defenderDefaults = (): DefenderSettings => ({
  realtime: true,
  behavior: true,
  scanDownloads: true,
  scriptScanning: true,
  pua: "block",
  cloudLevel: "high",
  networkProtection: "block",
  scanDay: "daily",
  scanType: "quick",
  scanTime: "12:30",
  updateFirst: true,
  catchUp: true,
  scanArchives: true,
  scanRemovable: true,
  updateHours: 4,
  lockLocal: true,
});

const shieldKeys = ["realtime", "behavior", "scanDownloads", "scriptScanning"] as const;
const scanSwitches = ["updateFirst", "catchUp", "scanArchives", "scanRemovable", "scanEmail", "scanWhenInUse", "exactTime"] as const;
const lockKeys = ["lockLocal", "hideVirusArea", "quietNotices"] as const;
const scanDays: DefenderScanDay[] = ["", "daily", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday", "never"];
const updateHourOptions = [0, 1, 2, 4, 6, 8, 12, 24];
export const maxExclusions = 50;
const exclusionKinds = [
  { key: "excludePaths", placeholder: "C:\\Data\\Builds\n%ProgramData%\\App\\Cache" },
  { key: "excludeExtensions", placeholder: "log\n.bak" },
  { key: "excludeProcesses", placeholder: "app.exe\nC:\\Program Files\\App\\app.exe" },
] as const;

const clockOk = (s?: string) => !!s && /^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(s);
const scheduled = (d: DefenderSettings) => !!d.scanDay && d.scanDay !== "never";

export function defenderScanSummary(d: DefenderSettings, t: TFunction): string {
  if (!d.scanDay) return t("endpoint.def.scanUnmanaged");
  if (d.scanDay === "never") return t("endpoint.def.scanNever");
  const type = t(`endpoint.def.scanTypes.${d.scanType ?? "quick"}`).toLowerCase();
  const time = d.scanTime || "--:--";
  return d.scanDay === "daily" ? t("endpoint.def.scanDaily", { time, type }) : t("endpoint.def.scanWeekly", { day: t(`endpoint.def.days.${d.scanDay}`).toLowerCase(), time, type });
}

const exclusionCount = (d: DefenderSettings) => (d.excludePaths?.length ?? 0) + (d.excludeExtensions?.length ?? 0) + (d.excludeProcesses?.length ?? 0);

export function defenderSummary(d: DefenderSettings, t: TFunction): string[] {
  const out: string[] = [];
  const shields = shieldKeys.filter((k) => d[k]).length;
  if (shields) out.push(t("endpoint.def.sumShields", { count: shields, total: shieldKeys.length }));
  if (d.cloudLevel) out.push(t("endpoint.def.sumCloud", { level: t(`endpoint.def.cloud.${d.cloudLevel}`).toLowerCase() }));
  if (d.pua) out.push(t(`endpoint.def.sumPua.${d.pua}`));
  if (d.scanDay) out.push(defenderScanSummary(d, t));
  const n = exclusionCount(d);
  if (n) out.push(t("endpoint.def.sumExclusions", { count: n }));
  if (d.lockLocal) out.push(t("endpoint.def.sumLocked"));
  return out;
}

export function DefenderForm({ value, onChange }: { value: DefenderSettings; onChange: (v: DefenderSettings) => void }) {
  const { t } = useTranslation();
  const set = (patch: Partial<DefenderSettings>) => {
    const next: DefenderSettings = { ...value, ...patch };
    for (const k of Object.keys(patch) as (keyof DefenderSettings)[]) {
      const v = next[k];
      if (v === undefined || v === "" || v === false || v === 0 || (Array.isArray(v) && v.length === 0)) delete next[k];
    }
    onChange(next);
  };
  const setDay = (scanDay: DefenderScanDay) => {
    if (scanDay && scanDay !== "never") return set({ scanDay, scanType: value.scanType ?? "quick", scanTime: value.scanTime || "12:30" });
    // No scheduled scan: the type and time are not used.
    const next: DefenderSettings = { ...value, scanDay };
    delete next.scanType;
    delete next.scanTime;
    if (!scanDay) delete next.scanDay;
    onChange(next);
  };
  const opts = <T extends string>(prefix: string, values: readonly T[]) => values.map((v) => ({ value: v, label: t(`${prefix}.${v || "none"}` as string) }));
  const shields = shieldKeys.filter((k) => value[k]).length;
  const cpuBad = value.cpuLimit !== undefined && (value.cpuLimit < 5 || value.cpuLimit > 100);
  const nExcl = exclusionCount(value);
  const lockOn = lockKeys.filter((k) => value[k]).length;
  const ids = useId();

  return (
    <div className="space-y-4">
      <Alert tone="info" title={t("endpoint.def.managedTitle")}>
        {t("endpoint.def.managedText")}
      </Alert>

      <Section icon={ShieldHalf} title={t("endpoint.def.protectionTitle")} summary={t("endpoint.def.sumShields", { count: shields, total: shieldKeys.length })} collapsible>
        <div className="grid gap-5 sm:grid-cols-2">
          {shieldKeys.map((k) => (
            <Switch key={k} checked={!!value[k]} onChange={(v) => set({ [k]: v } as Partial<DefenderSettings>)} label={t(`endpoint.def.${k}`)} description={t(`endpoint.def.${k}Hint`)} />
          ))}
        </div>
        <div className="space-y-4 border-t border-line pt-4">
          <Row label={t("endpoint.def.pua")} hint={t("endpoint.def.puaHint")}>
            <Segmented label={t("endpoint.def.pua")} value={value.pua ?? ""} onChange={(pua) => set({ pua })} options={opts("endpoint.def.mode", ["", "block", "audit"] as const)} />
          </Row>
          <Row label={t("endpoint.def.cloudLevel")} hint={t(`endpoint.def.cloudHints.${value.cloudLevel || "none"}`)}>
            <Segmented
              label={t("endpoint.def.cloudLevel")}
              value={value.cloudLevel ?? ""}
              onChange={(cloudLevel) => set({ cloudLevel })}
              options={opts("endpoint.def.cloud", ["", "default", "high", "highPlus", "zeroTolerance"] as const)}
            />
          </Row>
          <Row label={t("endpoint.def.networkProtection")} hint={t("endpoint.def.networkProtectionHint")}>
            <Segmented
              label={t("endpoint.def.networkProtection")}
              value={value.networkProtection ?? ""}
              onChange={(networkProtection) => set({ networkProtection })}
              options={opts("endpoint.def.mode", ["", "block", "audit"] as const)}
            />
          </Row>
        </div>
        {value.cloudLevel === "zeroTolerance" && <Alert tone="warning">{t("endpoint.def.zeroToleranceWarning")}</Alert>}
      </Section>

      <Section icon={CalendarClock} title={t("endpoint.def.scanTitle")} summary={defenderScanSummary(value, t)} collapsible>
        <div className="space-y-4">
          <Row label={t("endpoint.def.scanDay")}>
            <Select aria-label={t("endpoint.def.scanDay")} value={value.scanDay ?? ""} onChange={(e) => setDay(e.target.value as DefenderScanDay)} className="sm:max-w-xs">
              {scanDays.map((d) => (
                <option key={d || "none"} value={d}>
                  {t(`endpoint.def.dayOptions.${d || "none"}`)}
                </option>
              ))}
            </Select>
          </Row>
          {scheduled(value) && (
            <>
              <Row label={t("endpoint.def.scanType")} hint={t(`endpoint.def.scanTypeHints.${value.scanType ?? "quick"}`)}>
                <Segmented
                  label={t("endpoint.def.scanType")}
                  value={value.scanType ?? "quick"}
                  onChange={(scanType) => set({ scanType })}
                  options={opts("endpoint.def.scanTypes", ["quick", "full"] as const)}
                />
              </Row>
              <Row label={t("endpoint.def.scanTime")} hint={!clockOk(value.scanTime) ? <span className="text-danger">{t("endpoint.def.timeRequired")}</span> : undefined}>
                <Input
                  type="time"
                  aria-label={t("endpoint.def.scanTime")}
                  value={value.scanTime ?? ""}
                  required
                  aria-invalid={!clockOk(value.scanTime)}
                  onChange={(e) => set({ scanTime: e.target.value })}
                  className="w-36 font-mono tabular-nums"
                />
              </Row>
            </>
          )}
          <Row label={t("endpoint.def.quickScan")} hint={t("endpoint.def.quickScanHint")}>
            <div className="flex flex-wrap items-center gap-3">
              <Switch checked={value.quickScanTime !== undefined} onChange={(on) => set({ quickScanTime: on ? value.quickScanTime || "08:00" : undefined })} label={t("endpoint.def.quickScanOn")} />
              {value.quickScanTime !== undefined && (
                <Input
                  type="time"
                  aria-label={t("endpoint.def.quickScanTime")}
                  value={value.quickScanTime}
                  aria-invalid={!clockOk(value.quickScanTime)}
                  onChange={(e) => onChange({ ...value, quickScanTime: e.target.value })}
                  className="w-36 font-mono tabular-nums"
                />
              )}
            </div>
          </Row>
        </div>

        <div className="grid gap-4 border-t border-line pt-4 sm:grid-cols-2">
          <Field label={t("endpoint.def.cpuLimit")} hint={cpuBad ? <span className="text-danger">{t("endpoint.def.cpuRange")}</span> : t("endpoint.def.cpuLimitHint")}>
            {(id) => (
              <div className="relative w-36">
                <Input
                  id={id}
                  type="number"
                  inputMode="numeric"
                  min={5}
                  max={100}
                  step={5}
                  placeholder={t("endpoint.def.notManaged")}
                  value={value.cpuLimit ?? ""}
                  aria-invalid={cpuBad}
                  onChange={(e) => set({ cpuLimit: e.target.value === "" ? undefined : Math.round(Number(e.target.value)) })}
                  className="pr-8 tabular-nums"
                />
                <span className="pointer-events-none absolute inset-y-0 right-3 grid place-items-center text-sm text-muted" aria-hidden>
                  %
                </span>
              </div>
            )}
          </Field>
          <Field label={t("endpoint.def.updateHours")} hint={t("endpoint.def.updateHoursHint")}>
            {(id) => (
              <Select id={id} value={String(value.updateHours ?? 0)} onChange={(e) => set({ updateHours: Number(e.target.value) || undefined })} className="sm:max-w-xs">
                {updateHourOptions.map((h) => (
                  <option key={h} value={h}>
                    {h === 0 ? t("endpoint.def.notManaged") : t("endpoint.def.everyHours", { count: h })}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>

        <div className="grid gap-5 border-t border-line pt-4 sm:grid-cols-2">
          {scanSwitches.map((k) => (
            <Switch key={k} checked={!!value[k]} onChange={(v) => set({ [k]: v } as Partial<DefenderSettings>)} label={t(`endpoint.def.${k}`)} description={t(`endpoint.def.${k}Hint`)} />
          ))}
        </div>
      </Section>

      <Section
        icon={FolderX}
        title={t("endpoint.def.exclusionsTitle")}
        summary={nExcl ? t("endpoint.def.sumExclusions", { count: nExcl }) : t("endpoint.def.noExclusions")}
        collapsible
        defaultOpen={nExcl > 0}
      >
        <Alert tone="warning">{t("endpoint.def.exclusionsWarning")}</Alert>
        <div className="grid gap-4 lg:grid-cols-3">
          {exclusionKinds.map(({ key, placeholder }) => {
            const list = value[key] ?? [];
            const over = list.length > maxExclusions;
            const unc = key === "excludePaths" && list.some((p) => p.startsWith("\\\\"));
            return (
              <div key={key} className="space-y-1.5">
                <div className="flex items-baseline justify-between gap-2">
                  <label htmlFor={`${ids}-${key}`} className="text-sm font-medium">
                    {t(`endpoint.def.${key}`)}
                  </label>
                  <span className={`text-xs tabular-nums ${over ? "font-medium text-danger" : "text-muted"}`}>
                    {list.length}/{maxExclusions}
                  </span>
                </div>
                <ListInput id={`${ids}-${key}`} value={list} onChange={(v) => set({ [key]: v } as Partial<DefenderSettings>)} placeholder={placeholder} rows={4} />
                <p className={`text-xs ${unc ? "text-danger" : "text-muted"}`}>{unc ? t("endpoint.def.noUnc") : t(`endpoint.def.${key}Hint`)}</p>
              </div>
            );
          })}
        </div>
      </Section>

      <Section
        icon={Lock}
        title={t("endpoint.def.lockTitle")}
        summary={
          <span className="inline-flex items-center gap-1.5">
            {value.lockLocal ? <Badge tone="success">{t("endpoint.def.sumLocked")}</Badge> : <Badge>{t("endpoint.def.sumNotLocked")}</Badge>}
            {lockOn > (value.lockLocal ? 1 : 0) && <span>{t("endpoint.def.sumMore", { count: lockOn - (value.lockLocal ? 1 : 0) })}</span>}
          </span>
        }
        collapsible
      >
        <div className="grid gap-5 sm:grid-cols-2">
          {lockKeys.map((k) => (
            <Switch key={k} checked={!!value[k]} onChange={(v) => set({ [k]: v } as Partial<DefenderSettings>)} label={t(`endpoint.def.${k}`)} description={t(`endpoint.def.${k}Hint`)} />
          ))}
        </div>
        {value.quietNotices && (
          <p className="flex items-start gap-2 text-xs text-muted">
            <Bell className="mt-0.5 size-3.5 shrink-0" aria-hidden />
            {t("endpoint.def.quietNoticesNote")}
          </p>
        )}
        <Alert tone="info" title={t("endpoint.def.tamperTitle")}>
          {t("endpoint.def.tamperText")}
        </Alert>
      </Section>

      <p className="flex items-start gap-2 text-xs text-muted">
        <Ban className="mt-0.5 size-3.5 shrink-0" aria-hidden />
        {t("endpoint.def.neverOff")}
      </p>
    </div>
  );
}
