import { useTranslation } from "react-i18next";
import { BellRing, Lock, Monitor, MonitorOff, PanelBottomOpen, RotateCcw } from "lucide-react";
import type { RebootPolicy, UserScreen, UserScreenLock, UserScreenMode } from "../../api";
import { Field, Input, Select, Switch } from "../../components/ui";

const modes: { mode: UserScreenMode; icon: typeof Monitor }[] = [
  { mode: "off", icon: MonitorOff },
  { mode: "window", icon: PanelBottomOpen },
  { mode: "fullscreen", icon: Monitor },
];
const locks: UserScreenLock[] = ["never", "feature", "reboot", "always"];

// UserScreenSection sets what the logged-on user sees: notifications, the
// progress screen while updates install and the restart deadline.
export function UserScreenSection({ value, reboot, onChange }: { value: UserScreen; reboot: RebootPolicy; onChange: (u: Partial<UserScreen>) => void }) {
  const { t } = useTranslation();
  const num = (v: string, min: number, max: number) => Math.min(max, Math.max(min, Number(v) || min));
  return (
    <section className="space-y-4">
      <div>
        <h3 className="text-sm font-semibold">{t("userScreen.title")}</h3>
        <p className="text-xs text-muted">{t("userScreen.hint")}</p>
      </div>
      <Switch checked={value.notifyActivity} onChange={(v) => onChange({ notifyActivity: v })} label={t("userScreen.notifyActivity")} description={t("userScreen.notifyActivityHint")} />

      <div className="space-y-2">
        <div className="text-sm font-medium">{t("userScreen.screen")}</div>
        <div role="radiogroup" aria-label={t("userScreen.screen")} className="grid gap-2 sm:grid-cols-3">
          {modes.map(({ mode, icon: Icon }) => {
            const on = value.screen === mode;
            return (
              <button
                key={mode}
                type="button"
                role="radio"
                aria-checked={on}
                onClick={() => onChange({ screen: mode })}
                className={`flex flex-col items-start gap-1.5 rounded-lg border p-3 text-left transition ${on ? "border-primary bg-primary/5 ring-1 ring-primary" : "border-line hover:border-muted"}`}
              >
                <Icon className={`size-5 ${on ? "text-primary" : "text-muted"}`} />
                <span className="text-sm font-medium">{t(`userScreen.modes.${mode}`)}</span>
                <span className="text-xs text-muted">{t(`userScreen.modeHints.${mode}`)}</span>
              </button>
            );
          })}
        </div>
      </div>

      {value.screen === "fullscreen" && (
        <Field label={t("userScreen.lock")} hint={t(`userScreen.lockHints.${value.lock}`)}>
          {(id) => (
            <Select id={id} value={value.lock} onChange={(e) => onChange({ lock: e.target.value as UserScreenLock })}>
              {locks.map((l) => (
                <option key={l} value={l}>
                  {t(`userScreen.locks.${l}`)}
                </option>
              ))}
            </Select>
          )}
        </Field>
      )}
      {value.screen === "fullscreen" && value.lock !== "never" && (
        <p className="flex items-start gap-2 rounded-md border border-line bg-surface-muted px-3 py-2 text-xs text-muted">
          <Lock className="mt-0.5 size-3.5 shrink-0" />
          {t("userScreen.lockNote")}
        </p>
      )}

      {reboot === "deadline" && (
        <div className="space-y-3 rounded-lg border border-line p-3">
          <div className="flex items-center gap-2 text-sm font-medium">
            <RotateCcw className="size-4 text-primary" /> {t("userScreen.deadlineTitle")}
          </div>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t("userScreen.maxHours")} hint={t("userScreen.maxHoursHint")}>
              {(id) => <Input id={id} type="number" min={1} max={72} value={value.restartMaxHours} onChange={(e) => onChange({ restartMaxHours: num(e.target.value, 1, 72) })} />}
            </Field>
            <Field label={t("userScreen.warnMinutes")} hint={t("userScreen.warnMinutesHint")}>
              {(id) => <Input id={id} type="number" min={1} max={240} value={value.restartWarnMinutes} onChange={(e) => onChange({ restartWarnMinutes: num(e.target.value, 1, 240) })} />}
            </Field>
            <Field label={t("userScreen.finalMinutes")} hint={t("userScreen.finalMinutesHint")}>
              {(id) => <Input id={id} type="number" min={1} max={60} value={value.restartFinalMinutes} onChange={(e) => onChange({ restartFinalMinutes: num(e.target.value, 1, 60) })} />}
            </Field>
          </div>
          <ol className="grid gap-2 text-xs sm:grid-cols-4">
            {[
              { icon: PanelBottomOpen, text: t("userScreen.flow.pick", { hours: value.restartMaxHours }) },
              { icon: BellRing, text: t("userScreen.flow.warn", { minutes: value.restartWarnMinutes }) },
              { icon: Lock, text: t("userScreen.flow.final", { minutes: value.restartFinalMinutes }) },
              { icon: RotateCcw, text: t("userScreen.flow.restart", { hours: value.restartMaxHours }) },
            ].map(({ icon: Icon, text }, i) => (
              <li key={i} className="flex items-start gap-2 rounded-md bg-surface-muted px-2.5 py-2 text-muted">
                <span className="grid size-5 shrink-0 place-items-center rounded-full bg-primary/10 text-[10px] font-semibold text-primary">{i + 1}</span>
                <span>
                  <Icon className="mr-1 inline size-3.5 align-[-2px]" />
                  {text}
                </span>
              </li>
            ))}
          </ol>
          {value.restartFinalMinutes > value.restartWarnMinutes && <p className="text-xs text-danger">{t("userScreen.finalTooLong")}</p>}
        </div>
      )}
    </section>
  );
}
