import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { Ban, Check, Cpu, FolderSync, HardDrive, KeyRound, MemoryStick, MonitorSmartphone, Network, Trash2, UserPlus, X } from "lucide-react";
import { del, get, post } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Button, Card, Field, Input, Modal, Select, Spinner, formatDate } from "../../components/ui";
import { CodeBadge, Empty, machineName, PasswordDialog, validHostname, StateBadge, StepProgress, TableShell, Th, formatBytes, td, timeAgo, useOsdError } from "./util";
import { MigrationStateBadge } from "./Migrations";
import { activeStates, captureOpenStates, waitingStates, type OSDDeployment, type OSDProfile } from "./types";

export { validHostname };

export function DeploymentsTab({ onChange }: { onChange: () => void }) {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const [filter, setFilter] = useState<"active" | "all">("active");
  const [list, setList] = useState<OSDDeployment[] | null>(null);
  const [profiles, setProfiles] = useState<OSDProfile[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [approve, setApprove] = useState<OSDDeployment | null>(null);
  const [register, setRegister] = useState<OSDDeployment | null>(null);
  const [password, setPassword] = useState<OSDDeployment | null>(null);
  const deploy = can("osdeploy.deploy");

  const load = useCallback(() => {
    get<OSDDeployment[]>(`/osdeploy/deployments${filter === "active" ? "?active=1" : ""}`)
      .then((l) => {
        setList(l);
        setError(null);
      })
      .catch((e) => setError(errorText(e)));
  }, [filter]);
  useEffect(() => {
    load();
    const id = setInterval(load, 5000);
    return () => clearInterval(id);
  }, [load]);
  useEffect(() => {
    get<OSDProfile[]>("/osdeploy/profiles")
      .then(setProfiles)
      .catch(() => setProfiles([]));
  }, []);

  const refresh = () => {
    load();
    onChange();
  };
  const act = (d: OSDDeployment, kind: "reject" | "cancel" | "delete") => {
    const label = d.hostname || d.code;
    if (!confirm(t(`osd.deployments.confirm.${kind}`, { name: label }))) return;
    setError(null);
    (kind === "delete" ? del(`/osdeploy/deployments/${d.id}`) : post(`/osdeploy/deployments/${d.id}/${kind}`))
      .then(() => {
        setNotice(t(`osd.deployments.done.${kind}`, { name: label }));
        refresh();
      })
      .catch((e) => setError(errorText(e)));
  };

  const waiting = useMemo(() => (list ?? []).filter((d) => waitingStates.includes(d.state)), [list]);
  const others = useMemo(() => (list ?? []).filter((d) => !waitingStates.includes(d.state)), [list]);

  if (error && !list) return <Alert tone="danger">{error}</Alert>;
  if (!list) return <Spinner />;

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {error && <Alert tone="danger">{error}</Alert>}

      {waiting.length > 0 && (
        <section aria-labelledby="osd-waiting" className="space-y-3">
          <div className="flex items-center gap-2">
            <span className="relative flex size-2.5">
              <span className="absolute inline-flex size-full animate-ping rounded-full bg-warning opacity-60" />
              <span className="relative inline-flex size-2.5 rounded-full bg-warning" />
            </span>
            <h2 id="osd-waiting" className="text-base font-semibold">
              {t("osd.deployments.waitingTitle")}
            </h2>
            <span className="text-sm text-muted">{t("osd.deployments.waitingHint")}</span>
          </div>
          <div className="grid gap-4 lg:grid-cols-2">
            {waiting.map((d) => (
              <WaitingCard key={d.id} d={d} canDeploy={deploy} onApprove={() => setApprove(d)} onRegister={() => setRegister(d)} onReject={() => act(d, "reject")} />
            ))}
          </div>
        </section>
      )}

      <Card
        title={t("osd.deployments.title")}
        description={t("osd.deployments.hint")}
        actions={
          <div className="inline-flex rounded-md border border-line p-0.5" role="radiogroup" aria-label={t("osd.deployments.filter")}>
            {(["active", "all"] as const).map((f) => (
              <button
                key={f}
                type="button"
                role="radio"
                aria-checked={filter === f}
                onClick={() => {
                  setList(null);
                  setFilter(f);
                }}
                className={`h-7 rounded-sm px-3 text-xs font-medium outline-none focus-visible:ring-2 focus-visible:ring-primary ${filter === f ? "bg-primary text-primary-contrast" : "text-muted hover:text-fg"}`}
              >
                {t(`osd.deployments.filters.${f}`)}
              </button>
            ))}
          </div>
        }
      >
        {others.length === 0 ? (
          <Empty icon={<MonitorSmartphone className="size-5" />} title={filter === "active" ? t("osd.deployments.emptyActive") : t("osd.deployments.empty")}>
            {t("osd.deployments.emptyHint")}
          </Empty>
        ) : (
          <TableShell
            minWidth={980}
            head={
              <>
                <Th>{t("osd.deployments.code")}</Th>
                <Th>{t("osd.deployments.machine")}</Th>
                <Th>{t("osd.deployments.identity")}</Th>
                <Th>{t("osd.deployments.profile")}</Th>
                <Th>{t("osd.deployments.progress")}</Th>
                <Th className="text-right">
                  <span className="sr-only">{t("common.actions")}</span>
                </Th>
              </>
            }
          >
            {others.map((d) => {
              const active = activeStates.includes(d.state);
              return (
                <tr key={d.id}>
                  <td className={`${td} whitespace-nowrap`}>
                    <CodeBadge code={d.code} />
                    <div className="mt-1.5">
                      <StateBadge state={d.state} />
                    </div>
                  </td>
                  <td className={td}>
                    {d.deviceId ? (
                      <Link to={`/devices/${d.deviceId}`} className="font-medium whitespace-nowrap hover:text-primary">
                        {d.hostname || "–"}
                      </Link>
                    ) : (
                      <div className="font-medium whitespace-nowrap">{d.hostname || <span className="text-muted">{t("osd.deployments.noHostname")}</span>}</div>
                    )}
                    <div className="text-xs text-muted">{machineName(d.manufacturer, d.model) || "–"}</div>
                  </td>
                  <td className={`${td} font-mono text-xs text-muted`}>
                    <div>{d.serial || "–"}</div>
                    <div>{d.mac || "–"}</div>
                  </td>
                  <td className={td}>
                    <div>{d.profileName || "–"}</div>
                    <div className="text-xs text-muted">{d.groupName || "–"}</div>
                    {d.migrationId && <MigrationLink d={d} />}
                  </td>
                  <td className={td}>
                    {d.state === "approved" ? (
                      <span className="text-xs text-muted">{t("osd.deployments.approvedWait")}</span>
                    ) : d.state === "rejected" || d.state === "canceled" ? (
                      <span className="text-xs text-muted">{d.message || "–"}</span>
                    ) : (
                      <StepProgress step={d.step} percent={d.percent} state={d.state} />
                    )}
                    {d.error && <p className="mt-1 max-w-72 text-xs break-words text-danger">{d.error}</p>}
                    {!d.error && d.message && d.state !== "rejected" && d.state !== "canceled" && <p className="mt-1 max-w-72 truncate text-xs text-muted">{d.message}</p>}
                    <p className="mt-1 text-xs text-muted" title={formatDate(d.updatedAt, i18n.language)}>
                      {timeAgo(d.updatedAt, i18n.language)}
                    </p>
                  </td>
                  <td className={`${td} text-right whitespace-nowrap`}>
                    <div className="inline-flex gap-1">
                      {d.state === "completed" && d.hasAdminPassword && can("security.keys") && (
                        <Button size="sm" variant="ghost" icon={<KeyRound className="size-4" />} onClick={() => setPassword(d)}>
                          {t("osd.deployments.password")}
                        </Button>
                      )}
                      {deploy && !d.registrationId && (d.mac || d.serial || d.uuid) && (
                        <Button
                          size="sm"
                          variant="ghost"
                          icon={<UserPlus className="size-4" />}
                          onClick={() => setRegister(d)}
                          title={t("osd.deployments.register")}
                          aria-label={t("osd.deployments.register")}
                        />
                      )}
                      {deploy && active && (
                        <Button size="sm" variant="ghost" icon={<Ban className="size-4" />} onClick={() => act(d, "cancel")}>
                          {t("osd.deployments.cancel")}
                        </Button>
                      )}
                      {deploy && !active && (
                        <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => act(d, "delete")} title={t("common.delete")} aria-label={t("common.delete")} />
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </TableShell>
        )}
      </Card>

      {approve && (
        <ApproveDialog
          d={approve}
          profiles={profiles}
          onClose={() => setApprove(null)}
          onDone={(name) => {
            setApprove(null);
            setNotice(t("osd.deployments.done.approve", { name }));
            refresh();
          }}
        />
      )}
      {register && (
        <RegisterDialog
          d={register}
          profiles={profiles}
          onClose={() => setRegister(null)}
          onDone={(name) => {
            setRegister(null);
            setNotice(t("osd.deployments.done.register", { name }));
            refresh();
          }}
        />
      )}
      {password && (
        <PasswordDialog
          title={t("osd.password.title", { name: password.hostname })}
          hint={t("osd.password.hint")}
          load={() => get<{ user: string; password: string }>(`/osdeploy/deployments/${password.id}/password`).then((v) => ({ account: `${password.hostname}\\${v.user}`, password: v.password }))}
          onClose={() => setPassword(null)}
        />
      )}
    </div>
  );
}

function WaitingCard({ d, canDeploy, onApprove, onRegister, onReject }: { d: OSDDeployment; canDeploy: boolean; onApprove: () => void; onRegister: () => void; onReject: () => void }) {
  const { t, i18n } = useTranslation();
  const hw = d.hardware;
  const disks = hw.disks ?? [];
  const backup = !!d.migrationId && !!d.migrationState && captureOpenStates.includes(d.migrationState);
  return (
    <article className="flex flex-col rounded-lg border border-warning/40 bg-surface shadow-card">
      <div className="flex items-start gap-4 px-5 pt-4">
        <CodeBadge code={d.code} size="lg" />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <StateBadge state={d.state} />
            <span className="text-xs text-muted">{timeAgo(d.createdAt, i18n.language)}</span>
          </div>
          <p className="mt-1 truncate font-medium">{machineName(d.manufacturer, d.model) || t("osd.deployments.unknownModel")}</p>
          <p className="text-xs text-muted">{backup ? t("osd.deployments.backupHint") : d.state === "wizard" ? t("osd.deployments.wizardHint") : t("osd.deployments.pendingHint")}</p>
        </div>
      </div>
      {backup && d.migrationState && (
        <div className={`mx-5 mt-4 flex items-start gap-3 rounded-md border px-3 py-2.5 ${d.migrationState === "capture_failed" ? "border-danger/30 bg-danger/5" : "border-primary/30 bg-primary/5"}`}>
          <FolderSync className={`mt-0.5 size-4 shrink-0 ${d.migrationState === "capture_failed" ? "text-danger" : "text-primary"}`} aria-hidden />
          <div className="min-w-0 flex-1 text-sm">
            <p className="flex flex-wrap items-center gap-2 font-medium">
              {d.migrationState === "capture_failed" ? t("osd.deployments.backupFailed") : t("osd.deployments.backupWaiting")}
              <MigrationStateBadge state={d.migrationState} />
            </p>
            <p className="mt-0.5 text-xs text-muted">{d.migrationState === "capture_failed" ? t("osd.deployments.backupFailedText") : t("osd.deployments.backupWaitingText")}</p>
            <Link to={`/os-deployment?tab=migrations&migration=${d.migrationId}`} className="mt-1 inline-block text-xs font-medium text-primary hover:underline">
              {t("osd.deployments.backupView")}
            </Link>
          </div>
        </div>
      )}
      <dl className="mx-5 mt-4 grid grid-cols-2 gap-x-4 gap-y-2 rounded-md bg-surface-muted/60 px-3 py-2.5 text-xs">
        <Fact icon={<Cpu className="size-3.5" />} label={t("osd.deployments.serial")} value={d.serial || "–"} mono />
        <Fact icon={<Network className="size-3.5" />} label={t("osd.deployments.mac")} value={d.mac || "–"} mono />
        <Fact icon={<MemoryStick className="size-3.5" />} label={t("osd.deployments.memory")} value={hw.memoryBytes ? formatBytes(hw.memoryBytes, i18n.language) : "–"} />
        <Fact
          icon={<HardDrive className="size-3.5" />}
          label={t("osd.deployments.disks")}
          value={disks.length ? disks.map((k) => `${formatBytes(k.sizeBytes, i18n.language)} ${k.bus}`).join(", ") : "–"}
        />
        {(d.hostname || d.profileName) && (
          <div className="col-span-2 border-t border-line pt-2">
            <span className="text-muted">{t("osd.deployments.chosen")}: </span>
            <span className="font-medium">{[d.hostname, d.profileName].filter(Boolean).join(" · ")}</span>
          </div>
        )}
        <div className="col-span-2 text-muted">
          {t("osd.deployments.via", { media: d.mediaName || "–", ip: d.ip || "–" })}
          {hw.firmware && ` · ${hw.firmware.toUpperCase()}`}
        </div>
      </dl>
      {canDeploy && (
        <div className="mt-auto flex flex-wrap items-center gap-2 px-5 pt-4 pb-4">
          <Button size="sm" icon={<Check className="size-4" />} onClick={onApprove} disabled={backup} title={backup ? t("osd.deployments.backupApprove") : undefined}>
            {t("osd.deployments.approve")}
          </Button>
          <Button size="sm" variant="secondary" icon={<UserPlus className="size-4" />} onClick={onRegister} disabled={!d.mac && !d.serial && !d.uuid}>
            {t("osd.deployments.register")}
          </Button>
          <Button size="sm" variant="ghost" className="ml-auto hover:text-danger" icon={<X className="size-4" />} onClick={onReject}>
            {t("osd.deployments.reject")}
          </Button>
        </div>
      )}
    </article>
  );
}

/** The profile migration that belongs to a deployment. */
function MigrationLink({ d }: { d: OSDDeployment }) {
  const { t } = useTranslation();
  return (
    <Link
      to={`/os-deployment?tab=migrations&migration=${d.migrationId}`}
      className="mt-1.5 inline-flex items-center gap-1.5 rounded-sm text-xs text-muted hover:text-fg"
      title={t("osd.deployments.migration")}
    >
      <FolderSync className="size-3.5 text-primary" aria-hidden />
      <span className="sr-only">{t("osd.deployments.migration")}: </span>
      {d.migrationState ? <MigrationStateBadge state={d.migrationState} /> : t("osd.deployments.migration")}
    </Link>
  );
}

function Fact({ icon, label, value, mono }: { icon: React.ReactNode; label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <dt className="flex items-center gap-1 text-muted">
        {icon}
        {label}
      </dt>
      <dd className={`truncate ${mono ? "font-mono" : ""}`} title={value}>
        {value}
      </dd>
    </div>
  );
}

function useProfileGroup(profiles: OSDProfile[], profileId: number) {
  return profiles.find((p) => p.id === profileId);
}

function ApproveDialog({ d, profiles, onClose, onDone }: { d: OSDDeployment; profiles: OSDProfile[]; onClose: () => void; onDone: (name: string) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const groups = useGroups();
  const [hostname, setHostname] = useState(d.hostname);
  const [profileId, setProfileId] = useState<number>(d.profileId ?? profiles[0]?.id ?? 0);
  const [groupId, setGroupId] = useState<string>(d.groupId != null && d.groupId !== profiles.find((p) => p.id === d.profileId)?.groupId ? String(d.groupId) : "");
  const [disk, setDisk] = useState<number>(d.disk ?? -1);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const profile = useProfileGroup(profiles, profileId);
  const hostOk = validHostname(hostname.trim());
  const needGroup = !groupId && profile && profile.groupId == null;

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    post(`/osdeploy/deployments/${d.id}/approve`, {
      hostname: hostname.trim(),
      profileId,
      groupId: groupId ? Number(groupId) : null,
      disk,
    })
      .then(() => onDone(hostname.trim().toUpperCase()))
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("osd.approve.title", { code: d.code })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-approve" loading={busy} disabled={!hostOk || !profileId || !!needGroup} icon={<Check className="size-4" />}>
            {t("osd.approve.submit")}
          </Button>
        </>
      }
    >
      <form id="osd-approve" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <div className="flex items-center gap-3 rounded-md bg-surface-muted/60 px-3 py-2.5 text-sm">
          <CodeBadge code={d.code} />
          <span className="min-w-0 truncate">
            {machineName(d.manufacturer, d.model)} {d.serial && <span className="font-mono text-xs text-muted">· {d.serial}</span>}
          </span>
        </div>
        <p className="text-sm text-muted">{t("osd.approve.hint")}</p>
        {profiles.length === 0 && <Alert tone="warning">{t("osd.approve.noProfiles")}</Alert>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("osd.fields.hostname")} hint={hostname && !hostOk ? <span className="text-danger">{t("osd.fields.hostnameInvalid")}</span> : t("osd.fields.hostnameHint")}>
            {(id) => (
              <Input
                id={id}
                value={hostname}
                maxLength={15}
                required
                autoFocus
                onChange={(e) => setHostname(e.target.value.toUpperCase())}
                className="font-mono uppercase"
                aria-invalid={!!hostname && !hostOk}
              />
            )}
          </Field>
          <Field label={t("osd.fields.profile")}>
            {(id) => (
              <Select id={id} value={profileId} onChange={(e) => setProfileId(Number(e.target.value))} required>
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label={t("osd.fields.group")} hint={needGroup ? <span className="text-danger">{t("osd.fields.groupRequired")}</span> : t("osd.fields.groupOverrideHint")}>
            {(id) => (
              <Select id={id} value={groupId} onChange={(e) => setGroupId(e.target.value)}>
                <option value="">{profile?.groupName ? t("osd.fields.profileGroup", { name: profile.groupName }) : t("osd.fields.noGroup")}</option>
                {(groups ?? []).filter((g) => !g.dynamic).map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label={t("osd.fields.disk")} hint={t("osd.fields.diskHint")}>
            {(id) => (
              <Select id={id} value={disk} onChange={(e) => setDisk(Number(e.target.value))}>
                <option value={-1}>{t("osd.fields.firstDisk")}</option>
                {(d.hardware.disks ?? []).map((k) => (
                  <option key={k.number} value={k.number}>
                    {t("osd.fields.diskOption", { n: k.number, model: k.model || "–", size: formatBytes(k.sizeBytes, i18n.language), bus: k.bus })}
                    {k.removable ? ` · ${t("osd.fields.removable")}` : ""}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>
        <Alert tone="warning">{t("osd.approve.wipe")}</Alert>
      </form>
    </Modal>
  );
}

function RegisterDialog({ d, profiles, onClose, onDone }: { d: OSDDeployment; profiles: OSDProfile[]; onClose: () => void; onDone: (name: string) => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const groups = useGroups();
  const [hostname, setHostname] = useState(d.hostname);
  const [profileId, setProfileId] = useState<number>(d.profileId ?? profiles[0]?.id ?? 0);
  const [groupId, setGroupId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const profile = useProfileGroup(profiles, profileId);
  const hostOk = validHostname(hostname.trim());

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    post(`/osdeploy/deployments/${d.id}/register`, { hostname: hostname.trim(), profileId, groupId: groupId ? Number(groupId) : null })
      .then(() => onDone(hostname.trim().toUpperCase()))
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t("osd.registerFrom.title")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-register" loading={busy} disabled={!hostOk || !profileId} icon={<UserPlus className="size-4" />}>
            {t("osd.registerFrom.submit")}
          </Button>
        </>
      }
    >
      <form id="osd-register" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <p className="text-sm text-muted">{t("osd.registerFrom.hint")}</p>
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 rounded-md bg-surface-muted/60 px-3 py-2.5 font-mono text-xs">
          <dt className="font-sans text-muted">MAC</dt>
          <dd>{d.mac || "–"}</dd>
          <dt className="font-sans text-muted">{t("osd.deployments.serial")}</dt>
          <dd>{d.serial || "–"}</dd>
          <dt className="font-sans text-muted">UUID</dt>
          <dd className="break-all">{d.uuid || "–"}</dd>
        </dl>
        <Field label={t("osd.fields.hostname")} hint={hostname && !hostOk ? <span className="text-danger">{t("osd.fields.hostnameInvalid")}</span> : t("osd.fields.hostnameHint")}>
          {(id) => <Input id={id} value={hostname} maxLength={15} autoFocus onChange={(e) => setHostname(e.target.value.toUpperCase())} className="font-mono uppercase" />}
        </Field>
        <Field label={t("osd.fields.profile")}>
          {(id) => (
            <Select id={id} value={profileId} onChange={(e) => setProfileId(Number(e.target.value))}>
              {profiles.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label={t("osd.fields.group")} hint={t("osd.fields.groupOverrideHint")}>
          {(id) => (
            <Select id={id} value={groupId} onChange={(e) => setGroupId(e.target.value)}>
              <option value="">{profile?.groupName ? t("osd.fields.profileGroup", { name: profile.groupName }) : t("osd.fields.noGroup")}</option>
              {(groups ?? []).filter((g) => !g.dynamic).map((g) => (
                <option key={g.id} value={g.id}>
                  {g.name}
                </option>
              ))}
            </Select>
          )}
        </Field>
      </form>
    </Modal>
  );
}
