// Rules of dynamic groups: which fields and operators exist, the rule builder,
// the live preview and the bridge from list filters to rules.
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { Loader2, Plus, Sparkles, Trash2 } from "lucide-react";
import { get, post, type DeviceFacets, type GroupRules, type RuleCondition, type RuleField, type RuleOp, type RulePreview } from "../../api";
import { Button, Input, Select, useErrorText } from "../../components/ui";

export type FieldKind = "ip" | "version" | "text" | "enum";

export const ruleFields: { field: RuleField; kind: FieldKind; options?: string[] }[] = [
  { field: "subnet", kind: "ip" },
  { field: "localIp", kind: "ip" },
  { field: "remoteIp", kind: "ip" },
  { field: "platform", kind: "enum", options: ["windows", "linux", "macos"] },
  { field: "kind", kind: "enum", options: ["workstation", "server", "hypervisor"] },
  { field: "osName", kind: "text" },
  { field: "osVersion", kind: "version" },
  { field: "osBuild", kind: "version" },
  { field: "hostname", kind: "text" },
  { field: "domain", kind: "text" },
  { field: "domainJoined", kind: "enum", options: ["true", "false"] },
  { field: "ou", kind: "text" },
  { field: "manufacturer", kind: "text" },
  { field: "model", kind: "text" },
  { field: "loggedInUser", kind: "text" },
  { field: "agentVersion", kind: "version" },
];

export const opsFor: Record<FieldKind, RuleOp[]> = {
  ip: ["in", "notIn"],
  version: ["versionGte", "versionGt", "versionLte", "versionLt", "versionEq", "eq", "ne", "startsWith"],
  text: ["eq", "ne", "contains", "notContains", "startsWith", "endsWith", "regex"],
  enum: ["eq", "ne"],
};

export const fieldKind = (f: RuleField): FieldKind => ruleFields.find((x) => x.field === f)?.kind ?? "text";

export function newCondition(field: RuleField = "subnet"): RuleCondition {
  const meta = ruleFields.find((x) => x.field === field);
  return { field, op: opsFor[meta?.kind ?? "text"][0], value: meta?.options?.[0] ?? "" };
}

export const maxConditions = 20;

// ---- validation ----
const v4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;
const v6 = /^[0-9a-f:]+(%\w+)?$/i;

/** One IPv4/IPv6 address or CIDR range. */
export function isIpOrCidr(raw: string): boolean {
  const s = raw.trim();
  const [ip, bits, ...rest] = s.split("/");
  if (rest.length) return false;
  const isV4 = v4.test(ip);
  const isV6 = !isV4 && ip.includes(":") && v6.test(ip);
  if (!isV4 && !isV6) return false;
  if (bits === undefined) return true;
  if (!/^\d{1,3}$/.test(bits)) return false;
  return Number(bits) <= (isV4 ? 32 : 128);
}

export const isCidrList = (v: string) => v.split(",").filter((x) => x.trim()).length > 0 && v.split(",").every((x) => !x.trim() || isIpOrCidr(x));

/** Error key for one condition, or null when it is fine. */
export function conditionError(c: RuleCondition): string | null {
  const v = c.value.trim();
  if (!v) return "rules.errors.empty";
  if (v.length > 200) return "rules.errors.tooLong";
  if (fieldKind(c.field) === "ip" && !isCidrList(v)) return "rules.errors.cidr";
  if (c.op === "regex") {
    try {
      new RegExp(v);
    } catch {
      return "rules.errors.regex";
    }
  }
  return null;
}

export const rulesValid = (r: GroupRules) => r.conditions.length > 0 && r.conditions.length <= maxConditions && r.conditions.every((c) => !conditionError(c));

// ---- list filters to rules ----
/** Turns the filters of the device list into rules. Filters without a rule equivalent are returned as skipped. */
export function filtersToRules(params: URLSearchParams): { rules: GroupRules; skipped: string[] } {
  const conditions: RuleCondition[] = [];
  const skipped: string[] = [];
  const add = (field: RuleField, op: RuleOp, key: string) => {
    const v = params.get(key);
    if (v) conditions.push({ field, op, value: v });
  };
  add("platform", "eq", "platform");
  add("kind", "eq", "kind");
  add("osName", "eq", "osName");
  add("osVersion", "startsWith", "osVersion");
  add("osBuild", "startsWith", "osBuild");
  add("subnet", "in", "subnet");
  add("domainJoined", "eq", "domainJoined");
  add("manufacturer", "eq", "manufacturer");
  add("model", "eq", "model");
  for (const k of ["search", "group", "status", "software"]) if (params.get(k)) skipped.push(k);
  return { rules: { match: "all", conditions: conditions.length ? conditions : [newCondition()] }, skipped };
}

// ---- facets (suggestions) ----
let facetCache: Promise<DeviceFacets | null> | null = null;
export function useFacets(reload = 0): DeviceFacets | null {
  const [facets, setFacets] = useState<DeviceFacets | null>(null);
  useEffect(() => {
    if (reload > 0 || !facetCache) facetCache = get<DeviceFacets>("/devices/facets").catch(() => null);
    let live = true;
    facetCache.then((f) => live && setFacets(f));
    return () => {
      live = false;
    };
  }, [reload]);
  return facets;
}

function suggestions(field: RuleField, f: DeviceFacets | null): string[] {
  if (!f) return [];
  const pick: Partial<Record<RuleField, { value: string }[]>> = {
    subnet: f.subnets,
    localIp: f.subnets,
    osName: f.osNames,
    osBuild: f.osBuilds,
    osVersion: f.osVersions,
    manufacturer: f.manufacturers,
    model: f.models,
  };
  return [...new Set((pick[field] ?? []).map((x) => x.value))];
}

// ---- human readable ----
export function useRuleText() {
  const { t } = useTranslation();
  const valueText = (c: RuleCondition) => {
    if (c.field === "kind") return t(`devices.kinds.${c.value}`, { defaultValue: c.value });
    if (c.field === "domainJoined") return c.value === "true" ? t("common.yes") : t("common.no");
    if (c.field === "platform") return platformName(c.value);
    return c.value;
  };
  const condition = (c: RuleCondition) => `${t(`rules.fields.${c.field}`)} ${t(`rules.ops.${c.op}`)} ${valueText(c)}`;
  const summary = (r: GroupRules | null) => {
    if (!r || r.conditions.length === 0) return "";
    const parts = r.conditions.slice(0, 2).map(condition);
    const more = r.conditions.length - parts.length;
    return parts.join(r.match === "all" ? t("rules.and") : t("rules.or")) + (more > 0 ? t("rules.more", { count: more }) : "");
  };
  return { condition, summary, valueText };
}

export const platformName = (p: string) => ({ windows: "Windows", linux: "Linux", macos: "macOS" })[p] ?? p;

// ---- the builder ----
/** Ready-made starting points for the most asked groups. */
const rulePresets: { key: string; conditions: RuleCondition[] }[] = [
  { key: "win11", conditions: [{ field: "osName", op: "contains", value: "Windows 11" }] },
  { key: "win10", conditions: [{ field: "osName", op: "contains", value: "Windows 10" }] },
  {
    key: "win11Version",
    conditions: [
      { field: "osName", op: "contains", value: "Windows 11" },
      { field: "osVersion", op: "eq", value: "24H2" },
    ],
  },
  { key: "server2025", conditions: [{ field: "osName", op: "contains", value: "Windows Server 2025" }] },
  { key: "server", conditions: [{ field: "kind", op: "eq", value: "server" }] },
  { key: "subnet", conditions: [{ field: "subnet", op: "in", value: "10.10.1.0/24" }] },
  { key: "hostname", conditions: [{ field: "hostname", op: "startsWith", value: "ADM-" }] },
];

export function RuleBuilder({ rules, onChange, showErrors }: { rules: GroupRules; onChange: (r: GroupRules) => void; showErrors: boolean }) {
  const { t } = useTranslation();
  const facets = useFacets();
  const listId = useId();
  const set = (i: number, c: RuleCondition) => onChange({ ...rules, conditions: rules.conditions.map((x, j) => (j === i ? c : x)) });
  const remove = (i: number) => onChange({ ...rules, conditions: rules.conditions.filter((_, j) => j !== i) });

  return (
    <fieldset className="space-y-3">
      <legend className="sr-only">{t("rules.title")}</legend>
      <div className="flex flex-wrap items-center gap-1.5 text-xs">
        <span className="text-muted">{t("rules.presets.label")}</span>
        {rulePresets.map((p) => (
          <button
            key={p.key}
            type="button"
            onClick={() => {
              // An untouched single empty row is replaced; otherwise the preset is added.
              const blank = rules.conditions.length === 1 && !rules.conditions[0].value;
              onChange({ ...rules, conditions: [...(blank ? [] : rules.conditions), ...p.conditions].slice(0, 20) });
            }}
            className="rounded-full border border-line bg-surface px-2.5 py-1 font-medium text-muted transition-colors outline-none hover:border-primary/40 hover:text-fg focus-visible:ring-2 focus-visible:ring-primary"
          >
            {t(`rules.presets.${p.key}`)}
          </button>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span>{t("rules.matchPrefix")}</span>
        <div role="radiogroup" aria-label={t("rules.matchLabel")} className="inline-flex rounded-md border border-line bg-surface-muted p-0.5">
          {(["all", "any"] as const).map((m) => (
            <button
              key={m}
              type="button"
              role="radio"
              aria-checked={rules.match === m}
              onClick={() => onChange({ ...rules, match: m })}
              className={`rounded-[5px] px-2.5 py-1 text-xs font-semibold transition-colors outline-none focus-visible:ring-2 focus-visible:ring-primary ${
                rules.match === m ? "bg-surface text-fg shadow-card" : "text-muted hover:text-fg"
              }`}
            >
              {t(`rules.match.${m}`)}
            </button>
          ))}
        </div>
        <span>{t("rules.matchSuffix")}</span>
      </div>

      <ol className="space-y-2">
        {rules.conditions.map((c, i) => {
          const meta = ruleFields.find((x) => x.field === c.field)!;
          const err = showErrors || c.value ? conditionError(c) : null;
          const errId = `${listId}-err-${i}`;
          const sugg = suggestions(c.field, facets);
          return (
            <li key={i} className="rounded-md border border-line bg-surface p-2">
              <div className="grid gap-2 sm:grid-cols-[minmax(0,12rem)_minmax(0,9rem)_minmax(0,1fr)_auto]">
                <Select
                  aria-label={t("rules.field", { n: i + 1 })}
                  value={c.field}
                  onChange={(e) => {
                    const f = e.target.value as RuleField;
                    const nc = newCondition(f);
                    // Keep the value when the type of field stays the same.
                    set(i, fieldKind(f) === fieldKind(c.field) && !ruleFields.find((x) => x.field === f)?.options ? { ...nc, op: c.op, value: c.value } : nc);
                  }}
                >
                  {(["ip", "text", "version", "enum"] as FieldKind[]).map((k) => (
                    <optgroup key={k} label={t(`rules.kinds.${k}`)}>
                      {ruleFields
                        .filter((x) => x.kind === k)
                        .map((x) => (
                          <option key={x.field} value={x.field}>
                            {t(`rules.fields.${x.field}`)}
                          </option>
                        ))}
                    </optgroup>
                  ))}
                </Select>
                <Select aria-label={t("rules.op", { n: i + 1 })} value={c.op} onChange={(e) => set(i, { ...c, op: e.target.value as RuleOp })}>
                  {opsFor[meta.kind].map((o) => (
                    <option key={o} value={o}>
                      {t(`rules.ops.${o}`)}
                    </option>
                  ))}
                </Select>
                {meta.options ? (
                  <Select aria-label={t("rules.value", { n: i + 1 })} value={c.value} onChange={(e) => set(i, { ...c, value: e.target.value })}>
                    {meta.options.map((o) => (
                      <option key={o} value={o}>
                        {enumLabel(c.field, o, t)}
                      </option>
                    ))}
                  </Select>
                ) : (
                  <>
                    <Input
                      aria-label={t("rules.value", { n: i + 1 })}
                      aria-invalid={!!err}
                      aria-describedby={err ? errId : undefined}
                      value={c.value}
                      maxLength={200}
                      list={sugg.length ? `${listId}-dl-${i}` : undefined}
                      spellCheck={false}
                      placeholder={t(`rules.placeholders.${meta.kind}`)}
                      className={`${meta.kind !== "text" ? "font-mono text-[13px]" : ""} ${err ? "border-danger focus-visible:ring-danger" : ""}`}
                      onChange={(e) => set(i, { ...c, value: e.target.value })}
                    />
                    {sugg.length > 0 && (
                      <datalist id={`${listId}-dl-${i}`}>
                        {sugg.map((s) => (
                          <option key={s} value={s} />
                        ))}
                      </datalist>
                    )}
                  </>
                )}
                <Button
                  variant="ghost"
                  aria-label={t("rules.remove", { n: i + 1 })}
                  title={t("rules.removeShort")}
                  disabled={rules.conditions.length <= 1}
                  icon={<Trash2 className="size-4" />}
                  onClick={() => remove(i)}
                  className="justify-self-end px-2.5"
                />
              </div>
              {err && (
                <p id={errId} className="mt-1.5 text-xs text-danger">
                  {t(err)}
                </p>
              )}
            </li>
          );
        })}
      </ol>
      <Button
        variant="secondary"
        size="sm"
        icon={<Plus className="size-4" />}
        disabled={rules.conditions.length >= maxConditions}
        onClick={() => onChange({ ...rules, conditions: [...rules.conditions, newCondition("osBuild")] })}
      >
        {t("rules.add")}
      </Button>
    </fieldset>
  );
}

function enumLabel(field: RuleField, v: string, t: (k: string) => string) {
  if (field === "kind") return t(`devices.kinds.${v}`);
  if (field === "domainJoined") return v === "true" ? t("rules.joined") : t("rules.notJoined");
  return platformName(v);
}

/** Debounced preview of which devices the rules match. */
export function RulePreviewPanel({ rules }: { rules: GroupRules }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [data, setData] = useState<RulePreview | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const valid = rulesValid(rules);
  const key = JSON.stringify(rules);

  useEffect(() => {
    if (!valid) return;
    setBusy(true);
    let live = true;
    const id = setTimeout(() => {
      post<RulePreview>("/groups/rules/preview", { rules })
        .then((d) => {
          if (!live) return;
          setData(d);
          setError(null);
        })
        .catch((e) => live && setError(errorText(e)))
        .finally(() => live && setBusy(false));
    }, 400);
    return () => {
      live = false;
      clearTimeout(id);
    };
  }, [key, valid]);

  return (
    <section aria-labelledby="rule-preview-title" className="flex h-full flex-col rounded-lg border border-line bg-surface-muted/60">
      <header className="flex items-center gap-2 border-b border-line px-4 py-3">
        <Sparkles className="size-4 text-primary" aria-hidden />
        <h3 id="rule-preview-title" className="flex-1 text-sm font-semibold">
          {t("rules.preview.title")}
        </h3>
        {busy && <Loader2 className="size-4 animate-spin text-muted" aria-label={t("common.loading")} />}
      </header>
      <div className="flex-1 space-y-3 px-4 py-3" aria-live="polite">
        {!valid ? (
          <p className="text-sm text-muted">{t("rules.preview.incomplete")}</p>
        ) : error ? (
          <p className="text-sm text-danger">{error}</p>
        ) : !data ? (
          <p className="text-sm text-muted">{t("common.loading")}</p>
        ) : (
          <>
            <p className={`transition-opacity ${busy ? "opacity-50" : ""}`}>
              <span className="text-3xl font-bold tracking-tight tabular-nums">{data.count}</span> <span className="text-sm text-muted">{t("rules.preview.devices", { count: data.count })}</span>
            </p>
            {data.sample.length > 0 ? (
              <ul className={`divide-y divide-line rounded-md border border-line bg-surface text-sm transition-opacity ${busy ? "opacity-50" : ""}`}>
                {data.sample.map((d) => (
                  <li key={d.id} className="flex items-baseline justify-between gap-3 px-3 py-1.5">
                    <span className="min-w-0 truncate font-mono text-[13px] font-medium">{d.hostname}</span>
                    <span className="shrink-0 font-mono text-xs text-muted tabular-nums" title={d.osBuild ? `${d.osName} ${d.osBuild}` : d.osName}>
                      {d.ip}
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className="text-sm text-muted">{t("rules.preview.none")}</p>
            )}
            {data.count > data.sample.length && data.sample.length > 0 && <p className="text-xs text-muted">{t("rules.preview.sampleOf", { shown: data.sample.length, count: data.count })}</p>}
          </>
        )}
      </div>
    </section>
  );
}
