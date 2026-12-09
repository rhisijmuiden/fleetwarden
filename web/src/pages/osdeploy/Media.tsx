import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle, ChevronDown, ChevronRight, Disc3, FileArchive, Info, Loader2, Pencil, Plus, RefreshCw, ShieldOff, Trash2, Usb } from "lucide-react";
import { del, get, post, put } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Field, Input, Modal, Select, Spinner, Switch, formatDate } from "../../components/ui";
import { DriverPicker, Empty, TableShell, Th, formatBytes, td, timeAgo, useOsdError } from "./util";
import type { OSDDriver, OSDMedia, OSDSource } from "./types";

function mediaUsable(m: OSDMedia) {
  return !m.revokedAt && (!m.expiresAt || new Date(m.expiresAt).getTime() > Date.now());
}

export function MediaTab({ serverUrl }: { serverUrl: string }) {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const [list, setList] = useState<OSDMedia[] | null>(null);
  const [sources, setSources] = useState<OSDSource[]>([]);
  const [drivers, setDrivers] = useState<OSDDriver[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [edit, setEdit] = useState<OSDMedia | null>(null);
  const manage = can("osdeploy.manage");
  const deploy = can("osdeploy.deploy");

  const load = useCallback(() => {
    get<OSDMedia[]>("/osdeploy/media")
      .then(setList)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(() => {
    load();
    get<OSDSource[]>("/osdeploy/sources")
      .then(setSources)
      .catch(() => undefined);
    get<OSDDriver[]>("/osdeploy/drivers")
      .then(setDrivers)
      .catch(() => undefined);
  }, [load]);
  const building = (list ?? []).some((m) => m.state === "building");
  useEffect(() => {
    if (!building) return;
    const id = setInterval(load, 4000);
    return () => clearInterval(id);
  }, [building, load]);

  const act = (m: OSDMedia, kind: "rebuild" | "revoke" | "delete") => {
    if (kind !== "rebuild" && !confirm(t(`osd.media.confirm.${kind}`, { name: m.name }))) return;
    setError(null);
    (kind === "delete" ? del(`/osdeploy/media/${m.id}`) : post(`/osdeploy/media/${m.id}/${kind}`))
      .then(() => {
        setNotice(t(`osd.media.done.${kind}`, { name: m.name }));
        load();
      })
      .catch((e) => setError(errorText(e)));
  };

  if (error && !list) return <Alert tone="danger">{error}</Alert>;
  if (!list) return <Spinner />;
  const ready = sources.filter((s) => s.state === "ready");

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {error && <Alert tone="danger">{error}</Alert>}
      <Card
        title={t("osd.media.title")}
        description={t("osd.media.hint")}
        actions={
          manage && (
            <Button size="sm" icon={<Plus className="size-4" />} onClick={() => setCreating(true)} disabled={ready.length === 0} title={ready.length === 0 ? t("osd.profiles.needSource") : undefined}>
              {t("osd.media.add")}
            </Button>
          )
        }
      >
        {list.length === 0 ? (
          <Empty icon={<Usb className="size-5" />} title={t("osd.media.empty")}>
            {ready.length === 0 ? t("osd.profiles.needSource") : t("osd.media.emptyHint")}
          </Empty>
        ) : (
          <TableShell
            minWidth={980}
            head={
              <>
                <Th>{t("osd.fields.name")}</Th>
                <Th>{t("osd.media.state")}</Th>
                <Th>{t("osd.media.behaviour")}</Th>
                <Th>{t("osd.media.validity")}</Th>
                <Th className="text-right">
                  <span className="sr-only">{t("common.actions")}</span>
                </Th>
              </>
            }
          >
            {list.map((m) => {
              const usable = mediaUsable(m);
              const expired = !m.revokedAt && !usable;
              return (
                <tr key={m.id} className={usable ? "" : "opacity-70"}>
                  <td className={td}>
                    <div className="font-medium">{m.name}</div>
                    <div className="text-xs text-muted">{m.sourceName || <span className="text-warning">{t("osd.media.sourceGone")}</span>}</div>
                    <div className="mt-1 font-mono text-[11px] text-muted" title={t("osd.media.keyPrefix")}>
                      {m.keyPrefix}…
                    </div>
                  </td>
                  <td className={td}>
                    {m.revokedAt ? (
                      <Badge tone="danger">{t("osd.media.revoked")}</Badge>
                    ) : m.state === "building" ? (
                      <Badge tone="primary">
                        <Loader2 className="mr-1 size-3 animate-spin" />
                        {t("osd.media.states.building")}
                      </Badge>
                    ) : m.state === "failed" ? (
                      <Badge tone="danger">{t("osd.media.states.failed")}</Badge>
                    ) : (
                      <Badge tone="success">{t("osd.media.states.ready")}</Badge>
                    )}
                    {m.state === "failed" && m.error && <p className="mt-1 max-w-64 text-xs break-words text-danger">{m.error}</p>}
                    {m.state === "ready" && (
                      <div className="mt-1 text-xs text-muted">
                        {formatBytes(m.isoSize, i18n.language)} · {formatDate(m.builtAt, i18n.language)}
                      </div>
                    )}
                  </td>
                  <td className={td}>
                    <div className="flex flex-wrap gap-1">
                      {m.autoApprove ? (
                        <Badge tone="warning">
                          <AlertTriangle className="mr-1 size-3" />
                          {t("osd.media.autoApprove")}
                        </Badge>
                      ) : (
                        <Badge>{t("osd.media.needsApproval")}</Badge>
                      )}
                      {m.wizard ? <Badge tone="primary">{t("osd.media.wizard")}</Badge> : <Badge>{t("osd.media.registeredOnly")}</Badge>}
                      {m.driverIds.length > 0 && <Badge>{t("osd.registrations.driverCount", { count: m.driverIds.length })}</Badge>}
                    </div>
                    <div className="mt-1 truncate font-mono text-[11px] text-muted" title={m.serverUrl}>
                      {m.serverUrl}
                    </div>
                  </td>
                  <td className={`${td} text-xs`}>
                    {m.revokedAt ? (
                      <span className="text-danger">{t("osd.media.revokedAt", { date: formatDate(m.revokedAt, i18n.language) })}</span>
                    ) : m.expiresAt ? (
                      <span className={expired ? "text-danger" : ""}>{t(expired ? "osd.media.expired" : "osd.media.expires", { date: formatDate(m.expiresAt, i18n.language) })}</span>
                    ) : (
                      <span>{t("osd.media.noExpiry")}</span>
                    )}
                    <div className="mt-0.5 text-muted">{m.lastUsedAt ? t("osd.media.lastUsed", { when: timeAgo(m.lastUsedAt, i18n.language) }) : t("osd.media.neverUsed")}</div>
                  </td>
                  <td className={`${td} text-right`}>
                    <div className="inline-flex flex-wrap justify-end gap-1">
                      {deploy && m.state === "ready" && usable && (
                        <>
                          <a
                            href={`/api/v1/osdeploy/media/${m.id}/download?format=iso`}
                            className="inline-flex h-8 items-center gap-1.5 rounded-md bg-primary px-3 text-xs font-medium text-primary-contrast outline-none hover:bg-primary-hover focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
                          >
                            <Disc3 className="size-4" />
                            ISO
                          </a>
                          <a
                            href={`/api/v1/osdeploy/media/${m.id}/download?format=zip`}
                            className="inline-flex h-8 items-center gap-1.5 rounded-md border border-line px-3 text-xs font-medium outline-none hover:bg-surface-muted focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface"
                          >
                            <FileArchive className="size-4" />
                            ZIP
                          </a>
                        </>
                      )}
                      {manage && (
                        <>
                          {!m.revokedAt && (
                            <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEdit(m)} aria-label={t("common.edit")} title={t("common.edit")} />
                          )}
                          {!m.revokedAt && m.state !== "building" && (
                            <Button size="sm" variant="ghost" icon={<RefreshCw className="size-4" />} onClick={() => act(m, "rebuild")} aria-label={t("osd.media.rebuild")} title={t("osd.media.rebuild")} />
                          )}
                          {!m.revokedAt && (
                            <Button size="sm" variant="ghost" icon={<ShieldOff className="size-4" />} onClick={() => act(m, "revoke")} aria-label={t("osd.media.revoke")} title={t("osd.media.revoke")} />
                          )}
                          {m.state !== "building" && (
                            <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => act(m, "delete")} aria-label={t("common.delete")} title={t("common.delete")} />
                          )}
                        </>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </TableShell>
        )}
      </Card>

      <section className="grid gap-4 rounded-lg border border-line bg-surface-muted/50 p-5 md:grid-cols-3" aria-label={t("osd.media.helpTitle")}>
        <HelpItem icon={<Disc3 className="size-4" />} title={t("osd.media.help.isoTitle")} text={t("osd.media.help.iso")} />
        <HelpItem icon={<Usb className="size-4" />} title={t("osd.media.help.zipTitle")} text={t("osd.media.help.zip")} />
        <HelpItem icon={<Info className="size-4" />} title={t("osd.media.help.pxeTitle")} text={t("osd.media.help.pxe")} />
      </section>

      {creating && (
        <CreateDialog
          sources={ready}
          drivers={drivers.filter((d) => d.usage === "pe")}
          serverUrl={serverUrl}
          onClose={() => setCreating(false)}
          onSaved={(m) => {
            setCreating(false);
            setNotice(t("osd.media.created", { name: m.name }));
            load();
          }}
        />
      )}
      {edit && (
        <EditDialog
          m={edit}
          onClose={() => setEdit(null)}
          onSaved={(m) => {
            setEdit(null);
            setNotice(t("osd.media.saved", { name: m.name }));
            load();
          }}
        />
      )}
    </div>
  );
}

function HelpItem({ icon, title, text }: { icon: React.ReactNode; title: string; text: string }) {
  return (
    <div className="flex gap-3">
      <span className="grid size-8 shrink-0 place-items-center rounded-full bg-surface text-primary shadow-card">{icon}</span>
      <div>
        <p className="text-sm font-medium">{title}</p>
        <p className="mt-0.5 text-xs leading-relaxed text-muted">{text}</p>
      </div>
    </div>
  );
}

function CreateDialog({ sources, drivers, serverUrl, onClose, onSaved }: { sources: OSDSource[]; drivers: OSDDriver[]; serverUrl: string; onClose: () => void; onSaved: (m: OSDMedia) => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const [f, setF] = useState({
    name: "",
    sourceId: sources[0]?.id ?? 0,
    serverUrl,
    wizard: true,
    autoApprove: false,
    trustRegistrations: true,
    allowShell: false,
    expiresInDays: 0,
    caPem: "",
    driverIds: [] as number[],
  });
  const [advanced, setAdvanced] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    post<OSDMedia>("/osdeploy/media", f)
      .then(onSaved)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("osd.media.add")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-media" loading={busy} disabled={!f.name.trim() || !f.sourceId}>
            {t("osd.media.build")}
          </Button>
        </>
      }
    >
      <form id="osd-media" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("osd.fields.name")}>{(id) => <Input id={id} value={f.name} onChange={(e) => set({ name: e.target.value })} placeholder={t("osd.media.namePlaceholder")} required autoFocus />}</Field>
          <Field label={t("osd.fields.source")} hint={t("osd.media.sourceHint")}>
            {(id) => (
              <Select id={id} value={f.sourceId} onChange={(e) => set({ sourceId: Number(e.target.value) })}>
                {sources.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label={t("osd.fields.serverUrl")} hint={t("osd.media.serverUrlHint")} className="sm:col-span-2">
            {(id) => <Input id={id} type="url" value={f.serverUrl} onChange={(e) => set({ serverUrl: e.target.value })} className="font-mono" />}
          </Field>
          <Field label={t("osd.fields.expires")} hint={t("osd.media.expiresHint")}>
            {(id) => <Input id={id} type="number" min={0} max={3650} value={f.expiresInDays} onChange={(e) => set({ expiresInDays: Math.max(0, Number(e.target.value) || 0) })} />}
          </Field>
        </div>
        <Switch checked={f.trustRegistrations} onChange={(v) => set({ trustRegistrations: v })} label={t("osd.media.trustLabel")} description={t("osd.media.trustHint")} />
        <Switch checked={f.wizard} onChange={(v) => set({ wizard: v })} label={t("osd.media.wizardLabel")} description={t("osd.media.wizardHint")} />
        <Switch checked={f.autoApprove} onChange={(v) => set({ autoApprove: v })} label={t("osd.media.autoApproveLabel")} description={t("osd.media.autoApproveHint")} />
        {f.autoApprove && (
          <Alert tone="warning" title={t("osd.media.autoApproveWarnTitle")}>
            {t("osd.media.autoApproveWarn")}
          </Alert>
        )}
        <div className="rounded-md border border-line">
          <button
            type="button"
            onClick={() => setAdvanced((a) => !a)}
            aria-expanded={advanced}
            className="flex w-full items-center gap-2 px-3 py-2.5 text-left text-sm font-medium outline-none focus-visible:ring-2 focus-visible:ring-primary"
          >
            {advanced ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
            {t("osd.media.advanced")}
          </button>
          {advanced && (
            <div className="space-y-4 border-t border-line px-3 py-3">
              <Switch checked={f.allowShell} onChange={(v) => set({ allowShell: v })} label={t("osd.media.shellLabel")} description={t("osd.media.shellHint")} />
              <div className="space-y-1.5">
                <p className="text-sm font-medium">{t("osd.media.peDrivers")}</p>
                <p className="text-xs text-muted">{t("osd.media.peDriversHint")}</p>
                <DriverPicker drivers={drivers} value={f.driverIds} onChange={(v) => set({ driverIds: v })} empty={t("osd.drivers.nonePe")} />
              </div>
              <Field label={t("osd.fields.caPem")} hint={t("osd.media.caHint")}>
                {(id) => (
                  <textarea
                    id={id}
                    rows={5}
                    value={f.caPem}
                    spellCheck={false}
                    onChange={(e) => set({ caPem: e.target.value })}
                    placeholder={"-----BEGIN CERTIFICATE-----\n…\n-----END CERTIFICATE-----"}
                    className="w-full rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs outline-none focus-visible:ring-2 focus-visible:ring-primary"
                  />
                )}
              </Field>
            </div>
          )}
        </div>
      </form>
    </Modal>
  );
}

function EditDialog({ m, onClose, onSaved }: { m: OSDMedia; onClose: () => void; onSaved: (m: OSDMedia) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const [name, setName] = useState(m.name);
  const [autoApprove, setAutoApprove] = useState(m.autoApprove);
  const [wizard, setWizard] = useState(m.wizard);
  const [trustRegistrations, setTrust] = useState(m.trustRegistrations);
  // 0 keeps the current expiry, -1 removes it, n sets it to n days from now.
  const [expiry, setExpiry] = useState<"keep" | "never" | "set">("keep");
  const [days, setDays] = useState(30);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    put<OSDMedia>(`/osdeploy/media/${m.id}`, { name, autoApprove, wizard, trustRegistrations, expiresInDays: expiry === "keep" ? 0 : expiry === "never" ? -1 : Math.max(1, days) })
      .then(onSaved)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t("osd.media.editTitle", { name: m.name })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-media-edit" loading={busy} disabled={!name.trim()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="osd-media-edit" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <Field label={t("osd.fields.name")}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} required />}</Field>
        <Switch checked={trustRegistrations} onChange={setTrust} label={t("osd.media.trustLabel")} description={t("osd.media.trustHint")} />
        <Switch checked={wizard} onChange={setWizard} label={t("osd.media.wizardLabel")} description={t("osd.media.wizardHint")} />
        <Switch checked={autoApprove} onChange={setAutoApprove} label={t("osd.media.autoApproveLabel")} description={t("osd.media.autoApproveHint")} />
        {autoApprove && !m.autoApprove && <Alert tone="warning">{t("osd.media.autoApproveWarn")}</Alert>}
        <Field label={t("osd.fields.expires")}>
          {(id) => (
            <Select id={id} value={expiry} onChange={(e) => setExpiry(e.target.value as typeof expiry)}>
              <option value="keep">{m.expiresAt ? t("osd.media.keepExpiry", { date: formatDate(m.expiresAt, i18n.language) }) : t("osd.media.keepNoExpiry")}</option>
              <option value="set">{t("osd.media.setExpiry")}</option>
              {m.expiresAt && <option value="never">{t("osd.media.removeExpiry")}</option>}
            </Select>
          )}
        </Field>
        {expiry === "set" && (
          <Field label={t("osd.media.daysFromNow")}>{(id) => <Input id={id} type="number" min={1} max={3650} value={days} onChange={(e) => setDays(Number(e.target.value) || 1)} />}</Field>
        )}
        <p className="text-xs text-muted">{t("osd.media.editNote")}</p>
      </form>
    </Modal>
  );
}
