import { useEffect, useMemo, useState, type FormEvent } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import {
  post,
  put,
  type Approval,
  type ApprovalMode,
  type PatchCategory,
  type PatchPolicy,
  type PatchRules,
  type PatchSchedule,
  type RebootPolicy,
  type RebootUpdates,
  type UserScreen,
} from "../../api";
import { UserScreenSection } from "./UserScreenSection";
import { Alert, Button, Field, Input, Modal, Select, Switch, useErrorText } from "../../components/ui";
import { minutesToTime, timeToMinutes, weekOrder, weekdayNames } from "./util";

// Drivers are not in the list: they come through the driver repository.
const categories: PatchCategory[] = ["security", "critical", "cumulative", "definition", "feature", "other"];
const durations = [60, 120, 180, 240, 360, 480, 720, 1440];
// Categories that may install outside the window (no drivers or feature updates).
const continuousCategories: PatchCategory[] = ["definition", "security", "critical", "cumulative", "other"];

const emptyRules: PatchRules = {
  schedule: "weekly",
  patchTuesdayOffset: 0,
  continuous: false,
  continuousCategories: [],
  rebootUpdates: "window",
  scheduledReboot: false,
  rebootDay: 3,
  rebootTime: 22 * 60,
  exclusions: [],
  useTestDevices: false,
};

type Draft = Omit<PatchPolicy, "id" | "createdAt" | "updatedAt" | "groups" | "nextWindow" | "windowOpen" | "nextReboot">;

function toDraft(p: PatchPolicy): Draft {
  const { id: _id, createdAt: _c, updatedAt: _u, groups: _g, nextWindow: _n, windowOpen: _w, nextReboot: _r, ...rest } = p;
  return {
    ...rest,
    approvals: { ...p.approvals },
    rules: { ...emptyRules, ...p.rules },
  };
}

export function PolicyForm({
  editing,
  defaults,
  serverTimeZone,
  onClose,
  onSaved,
}: {
  editing: PatchPolicy | "new" | null;
  defaults: PatchPolicy;
  serverTimeZone: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const policy = editing && editing !== "new" ? editing : null;
  const [d, setD] = useState<Draft>(() => toDraft(defaults));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [exclusions, setExclusions] = useState("");
  const zones = useMemo(() => {
    try {
      return (Intl as unknown as { supportedValuesOf(k: string): string[] }).supportedValuesOf("timeZone");
    } catch {
      return [] as string[];
    }
  }, []);
  const days = weekdayNames(i18n.language);

  useEffect(() => {
    if (!editing) return;
    const draft = toDraft(policy ?? { ...defaults, name: "" });
    setD(draft);
    setExclusions(draft.rules.exclusions.join("\n"));
    setError(null);
  }, [editing]);

  const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setD((x) => ({ ...x, [k]: v }));
  const setScreen = (u: Partial<UserScreen>) => setD((x) => ({ ...x, userScreen: { ...x.userScreen, ...u } }));
  const setRules = (u: Partial<PatchRules>) => setD((x) => ({ ...x, rules: { ...x.rules, ...u } }));
  const toggleContinuous = (c: PatchCategory) =>
    setRules({
      continuousCategories: d.rules.continuousCategories.includes(c) ? d.rules.continuousCategories.filter((x) => x !== c) : [...d.rules.continuousCategories, c],
    });
  const setApproval = (c: PatchCategory, a: Partial<Approval>) =>
    setD((x) => ({
      ...x,
      approvals: {
        ...x.approvals,
        [c]: { ...(x.approvals[c] ?? { mode: "manual", delayDays: 0 }), ...a },
      },
    }));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const body: Draft = {
      ...d,
      rules: {
        ...d.rules,
        exclusions: exclusions
          .split("\n")
          .map((x) => x.trim())
          .filter(Boolean),
      },
    };
    try {
      if (policy) await put(`/patches/policies/${policy.id}`, body);
      else await post("/patches/policies", body);
      onSaved();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={!!editing}
      onClose={onClose}
      wide
      title={policy ? t("patches.editPolicy") : t("patches.addPolicy")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="policy-form" loading={busy}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="policy-form" onSubmit={submit} className="space-y-6">
        {error && <Alert tone="danger">{error}</Alert>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("patches.policyName")}>{(id) => <Input id={id} required maxLength={100} value={d.name} onChange={(e) => set("name", e.target.value)} />}</Field>
          <Field label={t("groups.description")}>{(id) => <Input id={id} maxLength={500} value={d.description} onChange={(e) => set("description", e.target.value)} />}</Field>
        </div>
        <Switch checked={d.enabled} onChange={(v) => set("enabled", v)} label={t("patches.enabled")} description={t("patches.enabledHint")} />

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.window")}</h3>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("patches.rules.schedule")}>
              {(id) => (
                <Select id={id} value={d.rules.schedule} onChange={(e) => setRules({ schedule: e.target.value as PatchSchedule })}>
                  <option value="weekly">{t("patches.rules.schedules.weekly")}</option>
                  <option value="patchTuesday">{t("patches.rules.schedules.patchTuesday")}</option>
                </Select>
              )}
            </Field>
            {d.rules.schedule === "patchTuesday" && (
              <Field label={t("patches.rules.patchTuesdayOffset")} hint={t("patches.rules.patchTuesdayHint")}>
                {(id) => (
                  <Input
                    id={id}
                    type="number"
                    min={0}
                    max={27}
                    value={d.rules.patchTuesdayOffset}
                    onChange={(e) =>
                      setRules({
                        patchTuesdayOffset: Math.min(27, Math.max(0, Number(e.target.value) || 0)),
                      })
                    }
                  />
                )}
              </Field>
            )}
          </div>
          {d.rules.schedule === "weekly" && (
            <div className="flex flex-wrap gap-2" role="group" aria-label={t("patches.windowDays")}>
              {weekOrder.map((day) => {
                const on = (d.windowDays & (1 << day)) !== 0;
                return (
                  <button
                    key={day}
                    type="button"
                    aria-pressed={on}
                    onClick={() => set("windowDays", d.windowDays ^ (1 << day))}
                    className={`h-8 min-w-12 rounded-md border px-3 text-xs font-medium capitalize transition-colors ${on ? "border-primary bg-primary text-primary-contrast" : "border-line bg-surface text-muted hover:text-fg"}`}
                  >
                    {days[day]}
                  </button>
                );
              })}
            </div>
          )}
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t("patches.windowStart")}>
              {(id) => <Input id={id} type="time" required value={minutesToTime(d.windowStart)} onChange={(e) => set("windowStart", timeToMinutes(e.target.value))} />}
            </Field>
            <Field label={t("patches.windowLength")}>
              {(id) => (
                <Select id={id} value={d.windowMinutes} onChange={(e) => set("windowMinutes", Number(e.target.value))}>
                  {[...new Set([...durations, d.windowMinutes])]
                    .sort((a, b) => a - b)
                    .map((m) => (
                      <option key={m} value={m}>
                        {t("patches.hours", { count: m / 60 })}
                      </option>
                    ))}
                </Select>
              )}
            </Field>
            <Field label={t("patches.timeZone")}>
              {(id) => (
                <Select id={id} value={d.timeZone} onChange={(e) => set("timeZone", e.target.value)}>
                  <option value="">{t("patches.serverTimeZone", { zone: serverTimeZone })}</option>
                  {zones.map((z) => (
                    <option key={z} value={z}>
                      {z}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          </div>
          <p className="text-xs text-muted">{t("patches.windowHint")}</p>
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.approvals")}</h3>
          <p className="text-xs text-muted">{t("patches.approvalsHint")}</p>
          <div className="divide-y divide-line rounded-md border border-line">
            {categories.map((c) => {
              const a = d.approvals[c] ?? {
                mode: "manual" as ApprovalMode,
                delayDays: 0,
              };
              return (
                <div key={c} className="flex flex-wrap items-center gap-3 px-3 py-2">
                  <div className="min-w-48 flex-1">
                    <div className="text-sm font-medium">{t(`patches.categories.${c}`)}</div>
                    <div className="text-xs text-muted">{t(`patches.categoryHints.${c}`)}</div>
                  </div>
                  <div className="w-60 shrink-0">
                    <Select value={a.mode} onChange={(e) => setApproval(c, { mode: e.target.value as ApprovalMode })} aria-label={t(`patches.categories.${c}`)}>
                      <option value="auto">{t("patches.modes.auto")}</option>
                      <option value="manual">{t("patches.modes.manual")}</option>
                      <option value="never">{t("patches.modes.never")}</option>
                    </Select>
                  </div>
                  <label className={`flex shrink-0 items-center gap-2 text-sm ${a.mode === "auto" ? "" : "invisible"}`}>
                    {t("patches.after")}
                    <span className="w-20">
                      <Input
                        type="number"
                        min={0}
                        max={365}
                        value={a.delayDays}
                        onChange={(e) =>
                          setApproval(c, {
                            delayDays: Math.max(0, Number(e.target.value) || 0),
                          })
                        }
                      />
                    </span>
                    {t("patches.days")}
                  </label>
                </div>
              );
            })}
          </div>
          <Switch checked={d.rules.useTestDevices} onChange={(v) => setRules({ useTestDevices: v })} label={t("patches.rules.useTestDevices")} description={t("patches.rules.useTestDevicesHint")} />
          {d.rules.useTestDevices && (
            <Link to="/patches?tab=autoApproval" className="text-xs font-medium text-primary hover:underline">
              {t("patches.rules.testDevicesLink")}
            </Link>
          )}
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.rules.continuousSection")}</h3>
          <Switch checked={d.rules.continuous} onChange={(v) => setRules({ continuous: v })} label={t("patches.rules.continuous")} description={t("patches.rules.continuousHint")} />
          {d.rules.continuous && (
            <>
              <div className="flex flex-wrap gap-2" role="group" aria-label={t("patches.rules.continuousCategories")}>
                {continuousCategories.map((c) => {
                  const on = d.rules.continuousCategories.includes(c);
                  return (
                    <button
                      key={c}
                      type="button"
                      aria-pressed={on}
                      onClick={() => toggleContinuous(c)}
                      className={`h-8 rounded-md border px-3 text-xs font-medium transition-colors ${on ? "border-primary bg-primary text-primary-contrast" : "border-line bg-surface text-muted hover:text-fg"}`}
                    >
                      {t(`patches.categories.${c}`)}
                    </button>
                  );
                })}
              </div>
              <Field label={t("patches.rules.rebootUpdates")} hint={t(`patches.rules.rebootUpdatesHints.${d.rules.rebootUpdates}`)}>
                {(id) => (
                  <Select
                    id={id}
                    value={d.rules.rebootUpdates}
                    onChange={(e) =>
                      setRules({
                        rebootUpdates: e.target.value as RebootUpdates,
                      })
                    }
                  >
                    {(["window", "install", "immediate"] as RebootUpdates[]).map((r) => (
                      <option key={r} value={r}>
                        {t(`patches.rules.rebootUpdatesModes.${r}`)}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            </>
          )}
          <Switch
            checked={d.rules.scheduledReboot}
            onChange={(v) => setRules({ scheduledReboot: v })}
            label={t("patches.rules.scheduledReboot")}
            description={t("patches.rules.scheduledRebootHint")}
          />
          {d.rules.scheduledReboot && (
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label={t("patches.rules.rebootDay")}>
                {(id) => (
                  <Select id={id} value={d.rules.rebootDay} onChange={(e) => setRules({ rebootDay: Number(e.target.value) })}>
                    {weekOrder.map((day) => (
                      <option key={day} value={day} className="capitalize">
                        {days[day]}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
              <Field label={t("patches.rules.rebootTime")}>
                {(id) => <Input id={id} type="time" required value={minutesToTime(d.rules.rebootTime)} onChange={(e) => setRules({ rebootTime: timeToMinutes(e.target.value) })} />}
              </Field>
            </div>
          )}
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.rules.exclusions")}</h3>
          <Field label={t("patches.rules.exclusionsLabel")} hint={t("patches.rules.exclusionsHint")}>
            {(id) => (
              <textarea
                id={id}
                rows={4}
                value={exclusions}
                onChange={(e) => setExclusions(e.target.value)}
                placeholder={"Visual C++\nKB5034441\nnginx*"}
                className="w-full rounded-md border border-line bg-surface px-3 py-2 font-mono text-sm focus:border-primary focus:outline-none focus:ring-2 focus:ring-primary/30"
              />
            )}
          </Field>
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.driversSection")}</h3>
          <p className="text-xs text-muted">{t("patches.driversSectionHint")}</p>
          <Switch checked={d.drivers} onChange={(v) => set("drivers", v)} label={t("patches.drivers")} description={t("patches.driversHint")} />
          <Switch checked={d.firmware} onChange={(v) => set("firmware", v)} label={t("patches.firmware")} description={t("patches.firmwareHint")} />
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.powerSection")}</h3>
          <Switch checked={d.wakeForWindow} onChange={(v) => set("wakeForWindow", v)} label={t("patches.wakeForWindow")} description={t("patches.wakeForWindowHint")} />
          <Switch checked={d.shutdownAfter} onChange={(v) => set("shutdownAfter", v)} label={t("patches.shutdownAfter")} description={t("patches.shutdownAfterHint")} />
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.restartAndUsers")}</h3>
          <Field label={t("patches.rebootPolicy")} hint={t(`patches.rebootHints.${d.reboot}`)}>
            {(id) => (
              <Select id={id} value={d.reboot} onChange={(e) => set("reboot", e.target.value as RebootPolicy)}>
                {(["deadline", "prompt", "automatic", "never"] as RebootPolicy[]).map((r) => (
                  <option key={r} value={r}>
                    {t(`patches.reboot.${r}`)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Switch checked={d.notifyUsers} onChange={(v) => set("notifyUsers", v)} label={t("patches.notifyUsers")} description={t("patches.notifyUsersHint")} />
          {(d.notifyUsers || d.reboot === "prompt" || d.reboot === "automatic") && (
            <div className="grid gap-4 sm:grid-cols-3">
              <Field label={t("patches.maxPostpones")}>
                {(id) => <Input id={id} type="number" min={0} max={20} value={d.maxPostpones} onChange={(e) => set("maxPostpones", Number(e.target.value) || 0)} />}
              </Field>
              <Field label={t("patches.postponeMinutes")}>
                {(id) => <Input id={id} type="number" min={5} max={1440} value={d.postponeMinutes} onChange={(e) => set("postponeMinutes", Number(e.target.value) || 5)} />}
              </Field>
              <Field label={t("patches.countdown")} hint={t("patches.countdownHint")}>
                {(id) => <Input id={id} type="number" min={30} max={3600} value={d.countdownSeconds} onChange={(e) => set("countdownSeconds", Number(e.target.value) || 30)} />}
              </Field>
            </div>
          )}
        </section>

        <UserScreenSection value={d.userScreen} reboot={d.reboot} onChange={setScreen} />

        <section className="space-y-3">
          <h3 className="text-sm font-semibold">{t("patches.advanced")}</h3>
          <Switch checked={d.takeOver} onChange={(v) => set("takeOver", v)} label={t("patches.takeOver")} description={t("patches.takeOverHint")} />
          <p className="text-xs text-muted">{t("patches.scanIntervalMoved")}</p>
        </section>
      </form>
    </Modal>
  );
}
