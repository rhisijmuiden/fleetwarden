import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { Plus, Save, SlidersHorizontal, Trash2 } from "lucide-react";
import { get, put, type BIOSDeviceSettings, type BIOSSettingRule, type BIOSSettingState, type BIOSSettingsView, type BIOSVendor } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Input, Select, Spinner, Switch, useErrorText } from "../../components/ui";
import { vendorName } from "./util";

const vendors: BIOSVendor[] = ["dell", "hp", "lenovo"];
// What the server and the agent accept: no separators the vendor
// interfaces use.
const nameRE = /^[A-Za-z0-9][A-Za-z0-9 _\-./()&+']{0,99}$/;
const valueRE = /^[^,;:\x00-\x1f\x7f"<>]{1,200}$/;

export const settingTone = { ok: "success", differs: "warning", missing: "neutral", readonly: "danger", invalid: "danger" } as const;

/** BIOS settings per device group: the editor and which devices differ. */
export function GroupSettings() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const groups = useGroups();
  const [groupId, setGroupId] = useState<number | null>(null);
  const [view, setView] = useState<BIOSSettingsView | null>(null);
  const [rules, setRules] = useState<BIOSSettingRule[]>([]);
  const [repair, setRepair] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const manage = can("bios.manage");

  useEffect(() => {
    if (groupId === null && groups && groups.length > 0) setGroupId(groups[0].id);
  }, [groups, groupId]);

  const load = useCallback(() => {
    if (groupId === null) return;
    get<BIOSSettingsView>(`/bios/settings/${groupId}`)
      .then((v) => {
        setView(v);
        setRules(v.rules);
        setRepair(v.settingsRepair);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [groupId]);
  useEffect(load, [load]);

  const dirty = view !== null && (repair !== view.settingsRepair || JSON.stringify(rules) !== JSON.stringify(view.rules));
  const invalid = rules.some((r) => !nameRE.test(r.name.trim()) || !valueRE.test(r.value.trim()));

  const save = () => {
    if (groupId === null) return;
    setSaving(true);
    setNotice(null);
    put<BIOSSettingsView>(`/bios/settings/${groupId}`, {
      settingsRepair: repair,
      rules: rules.map((r) => ({ ...r, name: r.name.trim(), value: r.value.trim() })),
    })
      .then((v) => {
        setView(v);
        setRules(v.rules);
        setRepair(v.settingsRepair);
        setError(null);
        setNotice(t("bios.groupSettings.saved", { group: v.groupName }));
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setSaving(false));
  };

  if (!groups) return <Spinner />;
  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      {notice && <Alert tone="success">{notice}</Alert>}
      <Card
        title={t("bios.groupSettings.title")}
        description={t("bios.groupSettings.hint")}
        actions={
          <Select aria-label={t("bios.groupSettings.group")} value={groupId ?? ""} onChange={(e) => setGroupId(Number(e.target.value))} className="w-56">
            {groups.map((g) => (
              <option key={g.id} value={g.id}>
                {g.name}
              </option>
            ))}
          </Select>
        }
      >
        {!view ? (
          <Spinner />
        ) : (
          <div className="space-y-5">
            <RuleEditor rules={rules} onChange={setRules} known={view.known} readOnly={!manage} />
            <Switch
              checked={repair}
              onChange={(v) => manage && setRepair(v)}
              label={t("bios.groupSettings.repair")}
              description={t("bios.groupSettings.repairHint")}
            />
            {manage && (
              <div className="flex items-center justify-end gap-3">
                {invalid && <span className="text-xs text-danger">{t("bios.groupSettings.invalidRule")}</span>}
                <Button icon={<Save className="size-4" />} loading={saving} disabled={!dirty || invalid} onClick={save}>
                  {t("common.save")}
                </Button>
              </div>
            )}
          </div>
        )}
      </Card>
      {view && <Compliance devices={view.devices} hasRules={view.rules.length > 0} />}
    </div>
  );
}

function RuleEditor({
  rules,
  onChange,
  known,
  readOnly,
}: {
  rules: BIOSSettingRule[];
  onChange: (r: BIOSSettingRule[]) => void;
  known: BIOSSettingsView["known"];
  readOnly: boolean;
}) {
  const { t } = useTranslation();
  const set = (i: number, patch: Partial<BIOSSettingRule>) => onChange(rules.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const optionsOf = (r: BIOSSettingRule) => known[r.vendor]?.find((k) => k.name.toLowerCase() === r.name.trim().toLowerCase())?.options;
  return (
    <div className="space-y-3">
      {vendors.map((v) =>
        known[v]?.length ? (
          <datalist key={v} id={`bios-known-${v}`}>
            {known[v]!.map((k) => (
              <option key={k.name} value={k.name} />
            ))}
          </datalist>
        ) : null,
      )}
      {rules.length === 0 ? (
        <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("bios.groupSettings.empty")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-muted uppercase">
              <tr>
                <th className="py-2 pr-3 font-medium">{t("bios.groupSettings.vendor")}</th>
                <th className="py-2 pr-3 font-medium">{t("bios.groupSettings.name")}</th>
                <th className="py-2 pr-3 font-medium">{t("bios.groupSettings.value")}</th>
                <th className="w-10" />
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {rules.map((r, i) => {
                const opts = optionsOf(r);
                return (
                  <tr key={i}>
                    <td className="py-2 pr-3">
                      <Select value={r.vendor} disabled={readOnly} onChange={(e) => set(i, { vendor: e.target.value as BIOSVendor })} aria-label={t("bios.groupSettings.vendor")}>
                        {vendors.map((v) => (
                          <option key={v} value={v}>
                            {vendorName(v)}
                          </option>
                        ))}
                      </Select>
                    </td>
                    <td className="py-2 pr-3">
                      <Input
                        value={r.name}
                        disabled={readOnly}
                        list={`bios-known-${r.vendor}`}
                        placeholder={t("bios.groupSettings.namePlaceholder")}
                        aria-label={t("bios.groupSettings.name")}
                        aria-invalid={r.name.trim() !== "" && !nameRE.test(r.name.trim())}
                        onChange={(e) => set(i, { name: e.target.value })}
                      />
                    </td>
                    <td className="py-2 pr-3">
                      {opts && opts.length > 0 ? (
                        <Select value={r.value} disabled={readOnly} onChange={(e) => set(i, { value: e.target.value })} aria-label={t("bios.groupSettings.value")}>
                          {!opts.includes(r.value) && <option value={r.value}>{r.value || "–"}</option>}
                          {opts.map((o) => (
                            <option key={o} value={o}>
                              {o}
                            </option>
                          ))}
                        </Select>
                      ) : (
                        <Input
                          value={r.value}
                          disabled={readOnly}
                          aria-label={t("bios.groupSettings.value")}
                          aria-invalid={r.value !== "" && !valueRE.test(r.value.trim())}
                          onChange={(e) => set(i, { value: e.target.value })}
                        />
                      )}
                    </td>
                    <td className="py-2 text-right">
                      {!readOnly && (
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={t("bios.groupSettings.remove")}
                          icon={<Trash2 className="size-4" />}
                          onClick={() => onChange(rules.filter((_, j) => j !== i))}
                        />
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {!readOnly && (
        <Button
          size="sm"
          variant="secondary"
          icon={<Plus className="size-4" />}
          onClick={() => onChange([...rules, { vendor: rules.at(-1)?.vendor ?? "dell", name: "", value: "" }])}
        >
          {t("bios.groupSettings.add")}
        </Button>
      )}
      <p className="text-xs text-muted">{t("bios.groupSettings.editorHint")}</p>
    </div>
  );
}

function Compliance({ devices, hasRules }: { devices: BIOSDeviceSettings[]; hasRules: boolean }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState<string | null>(null);
  const sorted = useMemo(() => {
    const rank = { differs: 0, ok: 1, none: 2 } as const;
    return [...devices].sort((a, b) => rank[a.state] - rank[b.state] || a.hostname.localeCompare(b.hostname));
  }, [devices]);
  const differs = devices.filter((d) => d.state === "differs").length;
  return (
    <Card
      title={t("bios.groupSettings.devicesTitle")}
      description={hasRules ? t("bios.groupSettings.devicesSummary", { count: devices.length, differs }) : t("bios.groupSettings.devicesNoRules")}
    >
      {devices.length === 0 ? (
        <p className="text-sm text-muted">{t("bios.groupSettings.noDevices")}</p>
      ) : (
        <ul className="-mx-5 -my-5 divide-y divide-line">
          {sorted.map((d) => (
            <li key={d.deviceId} className="px-5 py-3 text-sm">
              <div className="flex flex-wrap items-center gap-3">
                <Link to={`/devices/${d.deviceId}?tab=bios`} className="min-w-0 flex-1 font-medium text-primary hover:underline">
                  {d.hostname}
                </Link>
                <span className="text-xs text-muted">{vendorName(d.vendor)}</span>
                {d.locked && !d.passwordKnown && d.state === "differs" && <Badge tone="danger">{t("bios.groupSettings.passwordUnknown")}</Badge>}
                {d.problems > 0 && <Badge tone="neutral">{t("bios.groupSettings.problems", { count: d.problems })}</Badge>}
                <Badge tone={d.state === "differs" ? "warning" : d.state === "ok" ? "success" : "neutral"}>
                  {d.state === "differs" ? t("bios.groupSettings.differsCount", { count: d.differs }) : t(`bios.groupSettings.deviceState.${d.state}`)}
                </Badge>
                {d.settings.length > 0 && (
                  <Button size="sm" variant="ghost" icon={<SlidersHorizontal className="size-3.5" />} onClick={() => setOpen(open === d.deviceId ? null : d.deviceId)}>
                    {open === d.deviceId ? t("bios.groupSettings.hide") : t("bios.groupSettings.show")}
                  </Button>
                )}
              </div>
              {open === d.deviceId && <SettingStates states={d.settings} />}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

export function SettingStates({ states }: { states: BIOSSettingState[] }) {
  const { t } = useTranslation();
  return (
    <div className="mt-3 overflow-x-auto rounded-md border border-line">
      <table className="w-full text-xs">
        <thead className="bg-surface-muted text-left text-muted uppercase">
          <tr>
            <th className="px-3 py-2 font-medium">{t("bios.groupSettings.name")}</th>
            <th className="px-3 py-2 font-medium">{t("bios.groupSettings.want")}</th>
            <th className="px-3 py-2 font-medium">{t("bios.groupSettings.have")}</th>
            <th className="px-3 py-2 font-medium">{t("bios.groupSettings.status")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line">
          {states.map((s) => (
            <tr key={s.name}>
              <td className="px-3 py-1.5 font-mono">{s.name}</td>
              <td className="px-3 py-1.5">{s.want}</td>
              <td className="px-3 py-1.5">{s.have || "–"}</td>
              <td className="px-3 py-1.5">
                <Badge tone={settingTone[s.status]}>{t(`bios.groupSettings.state.${s.status}`)}</Badge>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
