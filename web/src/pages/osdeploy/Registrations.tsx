import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ClipboardList, FileUp, Pencil, Plus, Search, Trash2, Upload } from "lucide-react";
import { ApiError, api, del, get, post, put } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Card, Field, Input, Modal, Select, Spinner, Switch, formatDate } from "../../components/ui";
import { DriverPicker, Empty, TableShell, Th, td, useOsdError } from "./util";
import { validHostname } from "./Deployments";
import type { OSDDriver, OSDImportResult, OSDProfile, OSDRegistration, OSDRegistrationReq } from "./types";

export function RegistrationsTab() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const [list, setList] = useState<OSDRegistration[] | null>(null);
  const [profiles, setProfiles] = useState<OSDProfile[]>([]);
  const [drivers, setDrivers] = useState<OSDDriver[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [edit, setEdit] = useState<OSDRegistration | "new" | null>(null);
  const [importing, setImporting] = useState(false);
  const deploy = can("osdeploy.deploy");

  const load = useCallback(() => {
    get<OSDRegistration[]>("/osdeploy/registrations")
      .then(setList)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(() => {
    load();
    get<OSDProfile[]>("/osdeploy/profiles")
      .then(setProfiles)
      .catch(() => undefined);
    get<OSDDriver[]>("/osdeploy/drivers")
      .then(setDrivers)
      .catch(() => undefined);
  }, [load]);

  const shown = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return list ?? [];
    return (list ?? []).filter((r) => [r.hostname, r.mac, r.serial, r.uuid, r.profileName, r.groupName, r.notes].some((v) => v.toLowerCase().includes(q)));
  }, [list, search]);

  const remove = (r: OSDRegistration) => {
    if (!confirm(t("osd.registrations.confirmDelete", { name: r.hostname }))) return;
    del(`/osdeploy/registrations/${r.id}`)
      .then(() => {
        setNotice(t("osd.registrations.deleted", { name: r.hostname }));
        load();
      })
      .catch((e) => setError(errorText(e)));
  };

  if (error && !list) return <Alert tone="danger">{error}</Alert>;
  if (!list) return <Spinner />;

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {error && <Alert tone="danger">{error}</Alert>}
      <Card
        title={t("osd.registrations.title")}
        description={t("osd.registrations.hint")}
        actions={
          deploy && (
            <>
              <Button size="sm" variant="secondary" icon={<Upload className="size-4" />} onClick={() => setImporting(true)}>
                {t("osd.registrations.import")}
              </Button>
              <Button size="sm" icon={<Plus className="size-4" />} onClick={() => setEdit("new")} disabled={profiles.length === 0} title={profiles.length === 0 ? t("osd.registrations.needProfile") : undefined}>
                {t("osd.registrations.add")}
              </Button>
            </>
          )
        }
      >
        {list.length === 0 ? (
          <Empty icon={<ClipboardList className="size-5" />} title={t("osd.registrations.empty")}>
            {profiles.length === 0 ? t("osd.registrations.needProfile") : t("osd.registrations.emptyHint")}
          </Empty>
        ) : (
          <>
            <div className="relative mb-4 max-w-sm">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
              <Input className="pl-9" placeholder={t("osd.registrations.search")} aria-label={t("osd.registrations.search")} value={search} onChange={(e) => setSearch(e.target.value)} />
            </div>
            <TableShell
              flush={false}
              minWidth={900}
              head={
                <>
                  <Th>{t("osd.fields.hostname")}</Th>
                  <Th>{t("osd.registrations.identifiers")}</Th>
                  <Th>{t("osd.fields.profile")}</Th>
                  <Th>{t("osd.fields.group")}</Th>
                  <Th>{t("osd.registrations.used")}</Th>
                  <Th className="text-right">
                    <span className="sr-only">{t("common.actions")}</span>
                  </Th>
                </>
              }
            >
              {shown.map((r) => (
                <tr key={r.id}>
                  <td className={td}>
                    <div className="font-mono font-medium">{r.hostname}</div>
                    <div className="mt-1 flex flex-wrap gap-1">
                      {r.once && <Badge tone="warning">{t("osd.registrations.onceBadge")}</Badge>}
                      {r.driverIds.length > 0 && <Badge>{t("osd.registrations.driverCount", { count: r.driverIds.length })}</Badge>}
                    </div>
                    {r.notes && <p className="mt-1 max-w-56 truncate text-xs text-muted">{r.notes}</p>}
                  </td>
                  <td className={`${td} font-mono text-xs`}>
                    {r.mac && (
                      <div>
                        <span className="font-sans text-muted">MAC </span>
                        {r.mac}
                      </div>
                    )}
                    {r.serial && (
                      <div>
                        <span className="font-sans text-muted">{t("osd.deployments.serial")} </span>
                        {r.serial}
                      </div>
                    )}
                    {r.uuid && (
                      <div className="max-w-64 truncate" title={r.uuid}>
                        <span className="font-sans text-muted">UUID </span>
                        {r.uuid}
                      </div>
                    )}
                  </td>
                  <td className={td}>{r.profileName}</td>
                  <td className={td}>{r.groupName || <span className="text-muted">{t("osd.fields.fromProfile")}</span>}</td>
                  <td className={`${td} text-xs text-muted`}>{r.usedAt ? formatDate(r.usedAt, i18n.language) : t("osd.registrations.notUsed")}</td>
                  <td className={`${td} text-right whitespace-nowrap`}>
                    {deploy && (
                      <div className="inline-flex gap-1">
                        <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEdit(r)} aria-label={t("common.edit")} title={t("common.edit")} />
                        <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => remove(r)} aria-label={t("common.delete")} title={t("common.delete")} />
                      </div>
                    )}
                  </td>
                </tr>
              ))}
            </TableShell>
          </>
        )}
      </Card>
      {edit && (
        <RegistrationDialog
          reg={edit === "new" ? null : edit}
          profiles={profiles}
          drivers={drivers.filter((d) => d.usage === "os")}
          onClose={() => setEdit(null)}
          onSaved={(r) => {
            setEdit(null);
            setNotice(t("osd.registrations.saved", { name: r.hostname }));
            load();
          }}
        />
      )}
      {importing && (
        <ImportDialog
          onClose={() => setImporting(false)}
          onImported={() => load()}
        />
      )}
    </div>
  );
}

function RegistrationDialog({ reg, profiles, drivers, onClose, onSaved }: { reg: OSDRegistration | null; profiles: OSDProfile[]; drivers: OSDDriver[]; onClose: () => void; onSaved: (r: OSDRegistration) => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const groups = useGroups();
  const [f, setF] = useState<OSDRegistrationReq>(
    reg
      ? { mac: reg.mac, serial: reg.serial, uuid: reg.uuid, hostname: reg.hostname, profileId: reg.profileId, groupId: reg.groupId, driverIds: reg.driverIds, notes: reg.notes, once: reg.once }
      : { mac: "", serial: "", uuid: "", hostname: "", profileId: profiles[0]?.id ?? 0, groupId: null, driverIds: [], notes: "", once: false },
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const set = (p: Partial<OSDRegistrationReq>) => setF((x) => ({ ...x, ...p }));
  const profile = profiles.find((p) => p.id === f.profileId);
  const hasId = !!(f.mac.trim() || f.serial.trim() || f.uuid.trim());
  const hostOk = validHostname(f.hostname.trim());

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    (reg ? put<OSDRegistration>(`/osdeploy/registrations/${reg.id}`, f) : post<OSDRegistration>("/osdeploy/registrations", f))
      .then(onSaved)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={reg ? t("osd.registrations.editTitle", { name: reg.hostname }) : t("osd.registrations.add")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-reg" loading={busy} disabled={!hasId || !hostOk || !f.profileId}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="osd-reg" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        <fieldset className="space-y-3 rounded-md border border-line p-3">
          <legend className="px-1 text-sm font-medium">{t("osd.registrations.identifiers")}</legend>
          <p className="text-xs text-muted">{t("osd.registrations.identifiersHint")}</p>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("osd.deployments.mac")}>
              {(id) => <Input id={id} value={f.mac} onChange={(e) => set({ mac: e.target.value })} placeholder="00:11:22:33:44:55" className="font-mono" autoFocus />}
            </Field>
            <Field label={t("osd.deployments.serial")}>
              {(id) => <Input id={id} value={f.serial} onChange={(e) => set({ serial: e.target.value })} placeholder="5CG1234XYZ" className="font-mono" />}
            </Field>
            <Field label="SMBIOS UUID" className="sm:col-span-2">
              {(id) => <Input id={id} value={f.uuid} onChange={(e) => set({ uuid: e.target.value })} placeholder="4c4c4544-0042-3510-8052-b7c04f4e3732" className="font-mono" />}
            </Field>
          </div>
          {!hasId && <p className="text-xs text-warning">{t("osd.registrations.identifierRequired")}</p>}
        </fieldset>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("osd.fields.hostname")} hint={f.hostname && !hostOk ? <span className="text-danger">{t("osd.fields.hostnameInvalid")}</span> : t("osd.fields.hostnameHint")}>
            {(id) => <Input id={id} value={f.hostname} maxLength={15} onChange={(e) => set({ hostname: e.target.value.toUpperCase() })} className="font-mono uppercase" />}
          </Field>
          <Field label={t("osd.fields.profile")}>
            {(id) => (
              <Select id={id} value={f.profileId} onChange={(e) => set({ profileId: Number(e.target.value) })}>
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Field label={t("osd.fields.group")} hint={t("osd.fields.groupOverrideHint")} className="sm:col-span-2">
            {(id) => (
              <Select id={id} value={f.groupId ?? ""} onChange={(e) => set({ groupId: e.target.value ? Number(e.target.value) : null })}>
                <option value="">{profile?.groupName ? t("osd.fields.profileGroup", { name: profile.groupName }) : t("osd.fields.noGroup")}</option>
                {(groups ?? []).filter((g) => !g.dynamic).map((g) => (
                  <option key={g.id} value={g.id}>
                    {g.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>
        <div className="space-y-1.5">
          <p className="text-sm font-medium">{t("osd.registrations.extraDrivers")}</p>
          <p className="text-xs text-muted">{t("osd.registrations.extraDriversHint")}</p>
          <DriverPicker drivers={drivers} value={f.driverIds} onChange={(v) => set({ driverIds: v })} empty={t("osd.drivers.noneOs")} />
        </div>
        <Field label={t("osd.fields.notes")}>
          {(id) => <textarea id={id} rows={2} value={f.notes} onChange={(e) => set({ notes: e.target.value })} className="w-full rounded-md border border-line bg-surface px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-primary" />}
        </Field>
        <Switch checked={f.once} onChange={(v) => set({ once: v })} label={t("osd.registrations.once")} description={t("osd.registrations.onceHint")} />
      </form>
    </Modal>
  );
}

const csvExample = `hostname,mac,serial,uuid,profile,group,notes
PC-SALES-01,00:11:22:33:44:55,,,Windows 11 Pro,Sales,
PC-SALES-02,,5CG1234XYZ,,Windows 11 Pro,,Reception desk`;

function ImportDialog({ onClose, onImported }: { onClose: () => void; onImported: () => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const input = useRef<HTMLInputElement>(null);
  const [text, setText] = useState("");
  const [fileName, setFileName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<OSDImportResult | null>(null);

  const pick = (file: File | undefined) => {
    if (!file) return;
    setFileName(file.name);
    void file.text().then(setText);
  };
  const submit = () => {
    setBusy(true);
    setError(null);
    setResult(null);
    api<OSDImportResult>("POST", "/osdeploy/registrations/import", new Blob([text], { type: "text/csv" }))
      .then((r) => {
        setResult(r);
        if (r.imported > 0) onImported();
      })
      .catch((e) => setError(errorText(e)))
      .finally(() => setBusy(false));
  };

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={t("osd.import.title")}
      footer={
        result && result.errors.length === 0 ? (
          <Button onClick={onClose}>{t("common.done")}</Button>
        ) : (
          <>
            <Button variant="secondary" onClick={onClose}>
              {result ? t("common.close") : t("common.cancel")}
            </Button>
            <Button onClick={submit} loading={busy} disabled={!text.trim()} icon={<Upload className="size-4" />}>
              {t("osd.import.submit")}
            </Button>
          </>
        )
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      {result && (
        <Alert tone={result.errors.length ? "warning" : "success"} title={t("osd.import.result", { count: result.imported })}>
          {result.errors.length > 0 && (
            <ul className="mt-1 max-h-40 space-y-0.5 overflow-y-auto text-xs">
              {result.errors.map((e) => (
                <li key={e.row}>
                  {t("osd.import.rowError", { row: e.row })}: {errorText(new ApiError(400, e.error))}
                </li>
              ))}
            </ul>
          )}
        </Alert>
      )}
      <p className="text-sm text-muted">{t("osd.import.hint")}</p>
      <pre className="overflow-x-auto rounded-md bg-surface-muted px-3 py-2 font-mono text-xs leading-relaxed">{csvExample}</pre>
      <div
        onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => {
          e.preventDefault();
          pick(e.dataTransfer.files[0]);
        }}
        className="flex flex-wrap items-center gap-3 rounded-lg border-2 border-dashed border-line px-4 py-4"
      >
        <FileUp className="size-5 text-muted" />
        <span className="min-w-0 flex-1 truncate text-sm text-muted">{fileName || t("osd.import.drop")}</span>
        <Button size="sm" variant="secondary" onClick={() => input.current?.click()}>
          {t("osd.import.choose")}
        </Button>
        <input ref={input} type="file" accept=".csv,text/csv" className="hidden" onChange={(e) => pick(e.target.files?.[0])} />
      </div>
      <Field label={t("osd.import.paste")}>
        {(id) => (
          <textarea
            id={id}
            rows={6}
            value={text}
            onChange={(e) => setText(e.target.value)}
            spellCheck={false}
            className="w-full rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs outline-none focus-visible:ring-2 focus-visible:ring-primary"
          />
        )}
      </Field>
    </Modal>
  );
}

