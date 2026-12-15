import { patchModules, useModules } from "../../modules";
import { useCallback, useEffect, useState, type FormEvent } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { Ban, FolderTree, KeyRound, Pencil, Plus, Sparkles, Trash2 } from "lucide-react";
import { del, get, post, put, type Channel, type DeviceGroup, type GroupRules, type EnrollmentToken, type PatchPolicies, type RemoteConsentSetting, type ScanSettings } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Field, Input, Modal, PageHeader, Select, Spinner, formatDate, useErrorText, Switch } from "../../components/ui";
import { IntervalInput, formatInterval } from "../../components/IntervalInput";
import { AddClient } from "./AddClient";
import { RuleBuilder, RulePreviewPanel, newCondition, rulesValid, useRuleText } from "./rules";

export function Groups() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const errorText = useErrorText();
  const [groups, setGroups] = useState<DeviceGroup[] | null>(null);
  const [policies, setPolicies] = useState<PatchPolicies["policies"]>([]);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState<DeviceGroup | "new" | null>(null);
  const [deleting, setDeleting] = useState<DeviceGroup | null>(null);
  const [adding, setAdding] = useState<number | null>(null);
  const [reload, setReload] = useState(0);
  const manageGroups = can("groups.manage");
  const manageDevices = can("devices.manage");
  const { on } = useModules();
  const patchOn = on(patchModules);
  const remoteOn = on("remote");

  const load = useCallback(() => {
    get<DeviceGroup[]>("/groups")
      .then(setGroups)
      .catch((e) => setError(errorText(e)));
    if (patchOn)
      get<PatchPolicies>("/patches/policies")
        .then((p) => setPolicies(p.policies))
        .catch(() => setPolicies([]));
  }, [patchOn]);
  useEffect(load, [load, reload]);
  const policyName = (id: number | null) => policies.find((p) => p.id === id)?.name;
  const ruleText = useRuleText();
  const na = (
    <span className="text-muted" title={t("groups.notForDynamic")}>
      –
    </span>
  );

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("groups.title")}
        description={t("groups.subtitle")}
        actions={
          manageGroups && (
            <Button icon={<Plus className="size-4" />} onClick={() => setEditing("new")}>
              {t("groups.add")}
            </Button>
          )
        }
      />
      {error && <Alert tone="danger">{error}</Alert>}
      <Card>
        {!groups ? (
          <Spinner />
        ) : (
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full min-w-[760px] text-sm">
              <thead className="border-b border-line text-left text-xs text-muted uppercase">
                <tr>
                  <th className="px-5 py-3 font-medium">{t("groups.name")}</th>
                  <th className="px-3 py-3 font-medium">{t("groups.devices")}</th>
                  <th className="px-3 py-3 font-medium">{t("groups.ring")}</th>
                  <th className="px-3 py-3 font-medium">{t("groups.channel")}</th>
                  <th className="px-3 py-3 font-medium">{t("groups.window")}</th>
                  {patchOn && <th className="px-3 py-3 font-medium">{t("groups.patchPolicy")}</th>}
                  {remoteOn && <th className="px-3 py-3 font-medium">{t("groups.remoteConsent")}</th>}
                  <th className="px-5 py-3 text-right font-medium">
                    <span className="sr-only">{t("common.actions")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {groups.map((g) => (
                  <tr key={g.id}>
                    <td className="px-5 py-3">
                      <div className="flex flex-wrap items-center gap-2">
                        <Link to={`/devices?group=${g.id}`} className="flex items-center gap-2 font-medium hover:text-primary">
                          {g.dynamic ? <Sparkles className="size-4 text-primary" aria-hidden /> : <FolderTree className="size-4 text-muted" aria-hidden />} {g.name}
                        </Link>
                        {g.dynamic && <Badge tone="primary">{t("groups.dynamic")}</Badge>}
                      </div>
                      {g.dynamic && g.rules && (
                        <div className="mt-0.5 max-w-md truncate text-xs text-muted" title={g.rules.conditions.map(ruleText.condition).join("\n")}>
                          {ruleText.summary(g.rules)}
                        </div>
                      )}
                      {g.description && <div className="mt-0.5 text-xs text-muted">{g.description}</div>}
                    </td>
                    <td className="px-3 py-3 whitespace-nowrap">
                      {g.dynamic ? t("groups.members", { count: g.deviceCount }) : g.deviceCount} <span className="text-xs text-muted">({t("groups.onlineCount", { count: g.onlineCount })})</span>
                    </td>
                    <td className="px-3 py-3">{g.dynamic ? na : <Badge tone={g.updateRing === 0 ? "warning" : "neutral"}>{t(`groups.rings.${g.updateRing}`)}</Badge>}</td>
                    <td className="px-3 py-3">{g.dynamic ? na : g.agentChannel ? t(`info.channels.${g.agentChannel}`) : t("groups.followServer")}</td>
                    <td className="px-3 py-3 text-muted">
                      {g.dynamic ? na : g.windowStart != null && g.windowEnd != null ? `${pad(g.windowStart)}:00 – ${pad(g.windowEnd)}:00` : t("groups.anyTime")}
                    </td>
                    {patchOn && (
                      <td className="px-3 py-3">
                        {g.dynamic && !policyName(g.patchPolicyId) ? (
                          na
                        ) : policyName(g.patchPolicyId) ? (
                          <Link to="/patches?tab=policies" className="hover:text-primary">
                            {policyName(g.patchPolicyId)}
                          </Link>
                        ) : (
                          <span className="text-muted">{t("groups.noPatchPolicy")}</span>
                        )}
                      </td>
                    )}
                    {remoteOn && <td className="px-3 py-3 text-muted">{g.dynamic ? na : t(`groups.consent.${g.remoteConsent ?? "auto"}`)}</td>}
                    <td className="px-5 py-3">
                      <div className="flex justify-end gap-1">
                        {manageDevices && !g.dynamic && (
                          <Button variant="ghost" size="sm" icon={<Plus className="size-4" />} onClick={() => setAdding(g.id)}>
                            {t("addClient.button")}
                          </Button>
                        )}
                        {manageGroups && (
                          <>
                            <Button variant="ghost" size="sm" aria-label={t("common.edit")} title={t("common.edit")} icon={<Pencil className="size-4" />} onClick={() => setEditing(g)} />
                            <Button
                              variant="ghost"
                              size="sm"
                              aria-label={t("common.delete")}
                              title={!g.dynamic && g.deviceCount > 0 ? t("groups.notEmpty") : t("common.delete")}
                              disabled={!g.dynamic && g.deviceCount > 0}
                              icon={<Trash2 className="size-4" />}
                              onClick={() => setDeleting(g)}
                            />
                          </>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      {manageDevices && <Tokens reload={reload} />}

      <GroupForm
        editing={editing}
        policies={policies}
        onClose={() => setEditing(null)}
        onSaved={() => {
          setEditing(null);
          setReload((r) => r + 1);
        }}
      />
      <Modal
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={t("groups.deleteTitle")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setDeleting(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="danger"
              onClick={() =>
                deleting &&
                del(`/groups/${deleting.id}`)
                  .then(() => {
                    setDeleting(null);
                    setReload((r) => r + 1);
                  })
                  .catch((e) => {
                    setDeleting(null);
                    setError(errorText(e));
                  })
              }
            >
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <p className="text-sm">{t("groups.deleteConfirm", { name: deleting?.name })}</p>
      </Modal>
      <AddClient
        open={adding !== null}
        defaultGroup={adding ?? undefined}
        onClose={() => {
          setAdding(null);
          setReload((r) => r + 1);
        }}
      />
    </div>
  );
}

const pad = (n: number) => String(n).padStart(2, "0");

/** Create or edit a group. prefill opens a new dynamic group with these rules (from the device list filters). */
export function GroupForm({
  editing,
  policies: givenPolicies,
  prefill,
  onClose,
  onSaved,
}: {
  editing: DeviceGroup | "new" | null;
  policies?: PatchPolicies["policies"];
  prefill?: { rules: GroupRules; skipped: string[] };
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const { on } = useModules();
  const patchOn = on(patchModules);
  const remoteOn = on("remote");
  const group = editing && editing !== "new" ? editing : null;
  const [loadedPolicies, setLoadedPolicies] = useState<PatchPolicies["policies"]>([]);
  const policies = givenPolicies ?? loadedPolicies;
  useEffect(() => {
    if (givenPolicies || !editing || !patchOn) return;
    get<PatchPolicies>("/patches/policies")
      .then((p) => setLoadedPolicies(p.policies))
      .catch(() => setLoadedPolicies([]));
  }, [editing, patchOn]);
  const [dynamic, setDynamic] = useState(false);
  const [rules, setRules] = useState<GroupRules>({ match: "all", conditions: [newCondition()] });
  const [priority, setPriority] = useState(100);
  const [tried, setTried] = useState(false);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [ring, setRing] = useState(1);
  const [channel, setChannel] = useState<"" | Channel>("");
  const [windowOn, setWindowOn] = useState(false);
  const [start, setStart] = useState(22);
  const [end, setEnd] = useState(6);
  const [policy, setPolicy] = useState(0);
  const [consent, setConsent] = useState<RemoteConsentSetting>("auto");
  const [unattended, setUnattended] = useState(false);
  const [inventory, setInventory] = useState<number | null>(null);
  const [patchScan, setPatchScan] = useState<number | null>(null);
  const [defaults, setDefaults] = useState<ScanSettings | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setName(group?.name ?? "");
    setDescription(group?.description ?? "");
    setRing(group?.updateRing ?? 1);
    setChannel(group?.agentChannel ?? "");
    setWindowOn(group?.windowStart != null);
    setStart(group?.windowStart ?? 22);
    setEnd(group?.windowEnd ?? 6);
    setPolicy(group?.patchPolicyId ?? 0);
    setConsent(group?.remoteConsent ?? "auto");
    setUnattended(group?.remoteUnattended ?? false);
    setInventory(group?.inventoryMinutes ?? null);
    setPatchScan(group?.patchScanMinutes ?? null);
    setDynamic(group ? !!group.dynamic : !!prefill);
    setRules(group?.rules ?? prefill?.rules ?? { match: "all", conditions: [newCondition()] });
    setPriority(group?.rulePriority ?? 100);
    setTried(false);
    setError(null);
    // Only shown as a hint, so a user without access to Settings just misses it.
    if (editing)
      get<ScanSettings>("/settings/scans")
        .then(setDefaults)
        .catch(() => setDefaults(null));
  }, [editing]);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setTried(true);
    if (dynamic && !rulesValid(rules)) {
      setError(t("rules.errors.fix"));
      return;
    }
    setBusy(true);
    setError(null);
    const body = {
      // Explicit: on update the server keeps the rules of a dynamic group when they are left out.
      dynamic,
      rules: dynamic ? rules : null,
      rulePriority: dynamic ? priority : 100,
      name,
      description,
      updateRing: ring,
      agentChannel: channel || null,
      windowStart: windowOn ? start : null,
      windowEnd: windowOn ? end : null,
      patchPolicyId: policy || null,
      remoteConsent: consent,
      remoteUnattended: unattended,
      inventoryMinutes: inventory,
      patchScanMinutes: patchScan,
    };
    try {
      if (group) await put(`/groups/${group.id}`, body);
      else await post("/groups", body);
      onSaved();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  const hours = Array.from({ length: 24 }, (_, i) => i);
  // A static group with devices cannot become dynamic (409 group_not_empty).
  const lockedStatic = !!group && !group.dynamic && group.deviceCount > 0;
  const patchField = patchOn && (
    <Field label={t("groups.patchPolicy")} hint={dynamic ? t("groups.patchPolicyDynamicHint") : t("groups.patchPolicyHint")}>
      {(id) => (
        <Select id={id} value={policy} onChange={(e) => setPolicy(Number(e.target.value))}>
          <option value={0}>{dynamic ? t("groups.noPatchPolicyDynamic") : t("groups.noPatchPolicy")}</option>
          {policies.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </Select>
      )}
    </Field>
  );
  return (
    <Modal
      open={!!editing}
      onClose={onClose}
      size={dynamic ? "xl" : "md"}
      title={group ? t("groups.editTitle") : prefill ? t("groups.addDynamic") : t("groups.add")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="group-form" loading={busy}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="group-form" onSubmit={submit} noValidate={dynamic} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <fieldset>
          <legend className="mb-1.5 text-sm font-medium">{t("groups.type")}</legend>
          <div className="grid gap-2 sm:grid-cols-2">
            {([false, true] as const).map((d) => {
              const disabled = d && lockedStatic;
              return (
                <label
                  key={String(d)}
                  className={`flex items-start gap-2.5 rounded-md border px-3 py-2.5 text-sm transition-colors has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary ${
                    dynamic === d ? "border-primary bg-primary/5" : "border-line"
                  } ${disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer hover:bg-surface-muted"}`}
                >
                  <input type="radio" name="group-type" className="mt-0.5 size-4 accent-primary" checked={dynamic === d} disabled={disabled} onChange={() => setDynamic(d)} />
                  <span>
                    <span className="flex items-center gap-1.5 font-medium">
                      {d ? <Sparkles className="size-3.5 text-primary" aria-hidden /> : <FolderTree className="size-3.5 text-muted" aria-hidden />}
                      {d ? t("groups.dynamic") : t("groups.static")}
                    </span>
                    <span className="block text-xs text-muted">{disabled ? t("groups.dynamicLocked") : d ? t("groups.dynamicHint") : t("groups.staticHint")}</span>
                  </span>
                </label>
              );
            })}
          </div>
        </fieldset>
        <div className={dynamic ? "grid gap-4 sm:grid-cols-2" : "space-y-4"}>
          <Field label={t("groups.name")}>{(id) => <Input id={id} required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
          <Field label={t("groups.description")}>{(id) => <Input id={id} maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} />}</Field>
        </div>
        {dynamic ? (
          <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_17rem]">
            <div className="space-y-4">
              <section className="space-y-2">
                <h3 className="text-sm font-semibold">{t("rules.title")}</h3>
                {prefill && prefill.skipped.length > 0 && <Alert tone="info">{t("rules.skippedFilters", { names: prefill.skipped.map((k) => t(`devices.filterNames.${k}`)).join(", ") })}</Alert>}
                <RuleBuilder rules={rules} onChange={setRules} showErrors={tried} />
              </section>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t("groups.rulePriority")} hint={t("groups.rulePriorityHint")}>
                  {(id) => <Input id={id} type="number" min={0} max={10000} value={priority} onChange={(e) => setPriority(Math.max(0, Number(e.target.value) || 0))} className="tabular-nums" />}
                </Field>
                {patchField}
              </div>
              <p className="text-xs text-muted">{t("groups.dynamicIgnores")}</p>
            </div>
            <RulePreviewPanel rules={rules} />
          </div>
        ) : (
          <>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("groups.ring")} hint={t("groups.ringHint")}>
                {(id) => (
                  <Select id={id} value={ring} onChange={(e) => setRing(Number(e.target.value))}>
                    {[0, 1, 2, 3].map((r) => (
                      <option key={r} value={r}>
                        {t(`groups.rings.${r}`)}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
              <Field label={t("groups.channel")} hint={t("groups.channelHint")}>
                {(id) => (
                  <Select id={id} value={channel} onChange={(e) => setChannel(e.target.value as "" | Channel)}>
                    <option value="">{t("groups.followServer")}</option>
                    <option value="production">{t("info.channels.production")}</option>
                    <option value="test">{t("info.channels.test")}</option>
                  </Select>
                )}
              </Field>
            </div>
            <div className="space-y-2">
              <label className="flex items-center gap-2 text-sm font-medium">
                <input type="checkbox" className="size-4 accent-primary" checked={windowOn} onChange={(e) => setWindowOn(e.target.checked)} />
                {t("groups.windowLimit")}
              </label>
              {windowOn && (
                <div className="flex items-center gap-2 text-sm">
                  <Select value={start} onChange={(e) => setStart(Number(e.target.value))} className="w-24" aria-label={t("groups.windowStart")}>
                    {hours.map((h) => (
                      <option key={h} value={h}>
                        {pad(h)}:00
                      </option>
                    ))}
                  </Select>
                  <span>–</span>
                  <Select value={end} onChange={(e) => setEnd(Number(e.target.value))} className="w-24" aria-label={t("groups.windowEnd")}>
                    {hours.map((h) => (
                      <option key={h} value={h}>
                        {pad(h)}:00
                      </option>
                    ))}
                  </Select>
                </div>
              )}
              <p className="text-xs text-muted">{t("groups.windowHint")}</p>
            </div>
            {patchField}
            <section className="space-y-3">
              <h3 className="text-sm font-semibold">{t("groups.scans")}</h3>
              <IntervalOverride
                label={t("groups.overrideInventory")}
                value={inventory}
                fallback={defaults?.inventoryMinutes ?? 360}
                hint={
                  defaults &&
                  t("groups.scanDefault", {
                    value: formatInterval(defaults.inventoryMinutes, t),
                  })
                }
                onChange={setInventory}
              />
              {patchOn && (
                <IntervalOverride
                  label={t("groups.overridePatchScan")}
                  value={patchScan}
                  fallback={defaults?.patchScanMinutes ?? 360}
                  hint={
                    defaults &&
                    t("groups.scanDefault", {
                      value: formatInterval(defaults.patchScanMinutes, t),
                    })
                  }
                  onChange={setPatchScan}
                />
              )}
            </section>
            {remoteOn && (
              <Field label={t("groups.remoteConsent")} hint={t(`groups.consentHint.${consent}`)}>
                {(id) => (
                  <Select id={id} value={consent} onChange={(e) => setConsent(e.target.value as RemoteConsentSetting)}>
                    {(["auto", "ask", "notify", "direct"] as RemoteConsentSetting[]).map((c) => (
                      <option key={c} value={c}>
                        {t(`groups.consent.${c}`)}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            )}
            {remoteOn && consent !== "direct" && consent !== "notify" && (
              <Switch checked={unattended} onChange={setUnattended} label={t("groups.unattended")} description={t("groups.unattendedHint")} />
            )}
          </>
        )}
      </form>
    </Modal>
  );
}

function IntervalOverride({ label, value, fallback, hint, onChange }: { label: string; value: number | null; fallback: number; hint?: string | null; onChange: (v: number | null) => void }) {
  return (
    <div className="space-y-2">
      <label className="flex items-center gap-2 text-sm font-medium">
        <input type="checkbox" className="size-4 accent-primary" checked={value != null} onChange={(e) => onChange(e.target.checked ? fallback : null)} />
        {label}
      </label>
      {value != null && <IntervalInput value={value} onChange={onChange} />}
      {hint && <p className="text-xs text-muted">{hint}</p>}
    </div>
  );
}

function Tokens({ reload }: { reload: number }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [tokens, setTokens] = useState<EnrollmentToken[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [showing, setShowing] = useState<EnrollmentToken | null>(null);
  const [revoking, setRevoking] = useState<EnrollmentToken | null>(null);
  const [n, setN] = useState(0);
  useEffect(() => {
    get<EnrollmentToken[]>("/enrollment-tokens")
      .then(setTokens)
      .catch((e) => setError(errorText(e)));
  }, [reload, n]);

  const state = (tk: EnrollmentToken) => {
    if (tk.revokedAt) return <Badge tone="danger">{t("tokens.revoked")}</Badge>;
    if (tk.expiresAt && new Date(tk.expiresAt) < new Date()) return <Badge>{t("tokens.expired")}</Badge>;
    if (tk.maxUses != null && tk.uses >= tk.maxUses) return <Badge>{t("tokens.usedUp")}</Badge>;
    return <Badge tone="success">{t("tokens.active")}</Badge>;
  };

  return (
    <Card title={t("tokens.title")} description={t("tokens.subtitle")}>
      {error && <Alert tone="danger">{error}</Alert>}
      {!tokens ? (
        <Spinner />
      ) : tokens.length === 0 ? (
        <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("tokens.empty")}</p>
      ) : (
        <div className="-mx-5 -my-5 overflow-x-auto">
          <table className="w-full min-w-[760px] text-sm">
            <thead className="border-b border-line text-left text-xs text-muted uppercase">
              <tr>
                <th className="px-5 py-3 font-medium">{t("tokens.token")}</th>
                <th className="px-3 py-3 font-medium">{t("devices.group")}</th>
                <th className="px-3 py-3 font-medium">{t("tokens.state")}</th>
                <th className="px-3 py-3 font-medium">{t("tokens.uses")}</th>
                <th className="px-3 py-3 font-medium">{t("tokens.expires")}</th>
                <th className="px-5 py-3 text-right font-medium">
                  <span className="sr-only">{t("common.actions")}</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {tokens.map((tk) => (
                <tr key={tk.id} className={tk.revokedAt ? "opacity-60" : ""}>
                  <td className="px-5 py-3">
                    <code className="font-mono text-xs">{tk.prefix}…</code>
                    <div className="text-xs text-muted">
                      {tk.description} · {tk.createdBy}, {formatDate(tk.createdAt, i18n.language)}
                    </div>
                  </td>
                  <td className="px-3 py-3">{tk.groupName}</td>
                  <td className="px-3 py-3">{state(tk)}</td>
                  <td className="px-3 py-3">
                    {tk.uses}
                    {tk.maxUses != null && ` / ${tk.maxUses}`}
                  </td>
                  <td className="px-3 py-3 text-muted">{tk.expiresAt ? formatDate(tk.expiresAt, i18n.language) : t("tokens.never")}</td>
                  <td className="px-5 py-3">
                    <div className="flex justify-end gap-1">
                      {!tk.revokedAt && (
                        <>
                          <Button variant="ghost" size="sm" icon={<KeyRound className="size-4" />} onClick={() => setShowing(tk)}>
                            {t("tokens.show")}
                          </Button>
                          <Button variant="ghost" size="sm" aria-label={t("tokens.revoke")} title={t("tokens.revoke")} icon={<Ban className="size-4" />} onClick={() => setRevoking(tk)} />
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <AddClient open={!!showing} token={showing} onClose={() => setShowing(null)} />
      <Modal
        open={!!revoking}
        onClose={() => setRevoking(null)}
        title={t("tokens.revokeTitle")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setRevoking(null)}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="danger"
              onClick={() =>
                revoking &&
                del(`/enrollment-tokens/${revoking.id}`)
                  .then(() => {
                    setRevoking(null);
                    setN((x) => x + 1);
                  })
                  .catch((e) => setError(errorText(e)))
              }
            >
              {t("tokens.revoke")}
            </Button>
          </>
        }
      >
        <p className="text-sm">{t("tokens.revokeConfirm")}</p>
      </Modal>
    </Card>
  );
}
