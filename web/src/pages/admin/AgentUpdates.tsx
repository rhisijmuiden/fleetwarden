import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { CheckCircle2, CircleAlert, Clock, Loader2, Pause, Play, RefreshCw, RotateCcw } from "lucide-react";
import { get, post, put, type AgentUpdates as Data } from "../../api";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Spinner, formatDate, useErrorText } from "../../components/ui";

const statusTone = { active: "primary", paused: "warning", completed: "success", cancelled: "neutral", superseded: "neutral" } as const;

// Agent updates: the agent version belongs to the server version. After a
// server update every agent follows by itself, in its group's update window.
export function AgentUpdates() {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [data, setData] = useState<Data | null>(null);
  const [msg, setMsg] = useState<{ tone: "success" | "danger" | "warning"; text: string } | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [maxFailures, setMaxFailures] = useState<number | null>(null);

  const load = useCallback(() => {
    get<Data>("/agent/updates")
      .then(setData)
      .catch((e) => setMsg({ tone: "danger", text: errorText(e) }));
  }, []);
  useEffect(() => {
    load();
    const id = setInterval(load, 15000);
    return () => clearInterval(id);
  }, [load]);

  const run = async (key: string, fn: () => Promise<Data>, ok?: string) => {
    setBusy(key);
    setMsg(null);
    try {
      const d = await fn();
      setData(d);
      if (ok) setMsg({ tone: "success", text: ok });
      return d;
    } catch (e) {
      setMsg({ tone: "danger", text: errorText(e) });
    } finally {
      setBusy(null);
    }
  };

  if (!data) return msg ? <Alert tone="danger">{msg.text}</Alert> : <Spinner />;
  const lang = i18n.language;
  const ro = data.rollout;
  const st = data.stats;
  const pct = st.devices ? Math.round((st.updated / st.devices) * 100) : 100;
  const versions = Object.entries(data.versions).sort((a, b) => b[1] - a[1]);
  const check = () =>
    run("check", async () => {
      const d = await post<Data>("/agent/updates/check");
      if (d.settings.lastError) setMsg({ tone: "warning", text: t("agentUpdates.checkFailed", { error: d.settings.lastError }) });
      else setMsg({ tone: "success", text: t("agentUpdates.checked") });
      return d;
    });
  const action = (a: string) => ro && run(`${a}`, () => post<Data>(`/agent/rollouts/${ro.id}/${a}`));
  const saveSettings = () =>
    maxFailures != null && run("settings", () => put<Data>("/agent/updates/settings", { ...data.settings, maxFailures }), t("agentUpdates.saved")).then(() => setMaxFailures(null));

  const tiles = [
    { key: "updated", value: st.updated, icon: CheckCircle2, tone: "text-success" },
    { key: "inProgress", value: st.inProgress, icon: Loader2, tone: "text-primary" },
    { key: "pending", value: st.pending, icon: Clock, tone: "text-muted" },
    { key: "failedCount", value: st.failed, icon: CircleAlert, tone: st.failed ? "text-danger" : "text-muted" },
  ];

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("agentUpdates.title")}
        description={t("agentUpdates.subtitle")}
        actions={
          <Button variant="secondary" icon={<RefreshCw className="size-4" />} loading={busy === "check"} onClick={check}>
            {t("agentUpdates.checkNow")}
          </Button>
        }
      />
      {msg && <Alert tone={msg.tone}>{msg.text}</Alert>}
      {!data.supported && <Alert tone="warning">{t("agentUpdates.devBuild", { version: data.serverVersion })}</Alert>}
      {data.supported && data.settings.lastError && <Alert tone="warning">{t("agentUpdates.checkFailed", { error: data.settings.lastError })}</Alert>}

      <Card
        title={t("agentUpdates.followTitle", { version: data.serverVersion })}
        description={t("agentUpdates.followHint")}
        actions={
          ro && (
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={statusTone[ro.status]}>{t(`agentUpdates.status.${ro.status}`)}</Badge>
              {ro.status === "active" && (
                <Button size="sm" variant="secondary" icon={<Pause className="size-4" />} loading={busy === "pause"} onClick={() => action("pause")}>
                  {t("agentUpdates.actions.pause")}
                </Button>
              )}
              {ro.status === "paused" && (
                <Button size="sm" icon={<Play className="size-4" />} loading={busy === "resume"} onClick={() => action("resume")}>
                  {t("agentUpdates.actions.resume")}
                </Button>
              )}
              {st.failed > 0 && ro.status !== "paused" && (
                <Button size="sm" variant="secondary" icon={<RotateCcw className="size-4" />} loading={busy === "retry"} onClick={() => action("retry")}>
                  {t("agentUpdates.actions.retry")}
                </Button>
              )}
            </div>
          )
        }
      >
        <div className="space-y-4">
          <div>
            <div className="mb-1.5 flex items-baseline justify-between text-sm">
              <span className="font-medium">{t("agentUpdates.updatedOf", { updated: st.updated, total: st.devices })}</span>
              <span className="text-muted">{pct}%</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-line">
              <div className="h-full rounded-full bg-primary transition-all" style={{ width: `${pct}%` }} />
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
            {tiles.map(({ key, value, icon: Icon, tone }) => (
              <div key={key} className="flex items-center gap-3 rounded-lg border border-line px-4 py-3">
                <Icon className={`size-5 ${tone}`} />
                <div>
                  <div className="text-xl font-semibold tabular-nums">{value}</div>
                  <div className="text-xs text-muted">{t(`agentUpdates.tiles.${key}`)}</div>
                </div>
              </div>
            ))}
          </div>
          {ro?.message && <p className="text-sm text-warning">{ro.message}</p>}
          <p className="text-xs text-muted">
            {t("agentUpdates.pendingHint")}{" "}
            {t("agentUpdates.lastCheck", { date: data.settings.lastCheck && !data.settings.lastCheck.startsWith("0001") ? formatDate(data.settings.lastCheck, lang) : t("agentUpdates.never") })}
          </p>
        </div>
      </Card>

      {data.problems.length > 0 && (
        <Card title={t("agentUpdates.problems")} description={t("agentUpdates.problemsHint")}>
          <div className="-mx-5 -my-5 overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="border-b border-line text-left text-xs text-muted uppercase">
                <tr>
                  <th className="px-5 py-3 font-medium">{t("agentUpdates.device")}</th>
                  <th className="px-3 py-3 font-medium">{t("agentUpdates.version")}</th>
                  <th className="px-3 py-3 font-medium">{t("agentUpdates.stateLabel")}</th>
                  <th className="px-5 py-3 font-medium">{t("agentUpdates.message")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {data.problems.map((p) => (
                  <tr key={p.deviceId}>
                    <td className="px-5 py-3">
                      <Link to={`/devices/${p.deviceId}`} className="font-medium hover:text-primary">
                        {p.hostname}
                      </Link>
                    </td>
                    <td className="px-3 py-3 whitespace-nowrap font-mono text-xs">
                      {p.from} → {p.version}
                    </td>
                    <td className="px-3 py-3">
                      <Badge tone="danger">{t(`agentUpdates.state.${p.state}`)}</Badge>
                      {p.at && <div className="mt-0.5 text-xs text-muted">{formatDate(p.at, lang)}</div>}
                    </td>
                    <td className="px-5 py-3 text-muted">{p.message || "–"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      <div className="grid gap-6 xl:grid-cols-3">
        <Card title={t("agentUpdates.versionsTitle")} description={t("agentUpdates.versionsHint")}>
          {versions.length === 0 ? (
            <p className="text-sm text-muted">{t("agentUpdates.noDevices")}</p>
          ) : (
            <ul className="divide-y divide-line text-sm">
              {versions.map(([v, n]) => (
                <li key={v} className="flex items-center justify-between py-2">
                  <span className="flex items-center gap-2 font-mono text-xs">
                    {v || "?"}
                    {v === data.serverVersion && <Badge tone="success">{t("agentUpdates.current")}</Badge>}
                  </span>
                  <span className="tabular-nums">{t("agentUpdates.devicesCount", { count: n })}</span>
                </li>
              ))}
            </ul>
          )}
        </Card>
        <Card title={t("agentUpdates.packages")} description={t("agentUpdates.packagesHint")}>
          {!data.release ? (
            <p className="text-sm text-muted">{t("agentUpdates.noPackages")}</p>
          ) : (
            <ul className="divide-y divide-line text-sm">
              {data.release.packages.map((p) => (
                <li key={p.name} className="py-2">
                  <div className="truncate font-mono text-xs" title={p.name}>
                    {p.name}
                  </div>
                  <div className="text-xs text-muted">
                    {t(`agentUpdates.sources.${p.source}`)} · {(p.size / 1048576).toFixed(1)} MB
                  </div>
                </li>
              ))}
            </ul>
          )}
        </Card>
        <Card title={t("agentUpdates.settings")}>
          <div className="space-y-3">
            <Field label={t("agentUpdates.maxFailures")} hint={t("agentUpdates.maxFailuresAllHint")}>
              {(id) => <Input id={id} type="number" min={0} max={1000} value={maxFailures ?? data.settings.maxFailures} onChange={(e) => setMaxFailures(Math.max(0, Number(e.target.value) || 0))} />}
            </Field>
            <Button size="sm" disabled={maxFailures == null || maxFailures === data.settings.maxFailures} loading={busy === "settings"} onClick={saveSettings}>
              {t("common.save")}
            </Button>
          </div>
        </Card>
      </div>
    </div>
  );
}
