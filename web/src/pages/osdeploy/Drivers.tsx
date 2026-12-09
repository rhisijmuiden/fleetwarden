import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Check, Cpu, FileUp, HardDrive, MonitorCog, Pencil, Plus, Trash2 } from "lucide-react";
import { ApiError, del, get, post, put, uploadFile } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Field, Input, Modal, Spinner, formatDate } from "../../components/ui";
import { Bar, Empty, TableShell, Th, formatBytes, td, useOsdError } from "./util";
import type { OSDDriver, OSDDriverUsage } from "./types";

export function DriversTab() {
  const { t, i18n } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const [list, setList] = useState<OSDDriver[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [edit, setEdit] = useState<{ driver: OSDDriver | null; usage: OSDDriverUsage } | null>(null);
  const manage = can("osdeploy.manage");

  const load = useCallback(() => {
    get<OSDDriver[]>("/osdeploy/drivers")
      .then(setList)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(load, [load]);

  const remove = (d: OSDDriver) => {
    if (!confirm(t("osd.drivers.confirmDelete", { name: d.name }))) return;
    del(`/osdeploy/drivers/${d.id}`)
      .then(() => {
        setNotice(t("osd.drivers.deleted", { name: d.name }));
        load();
      })
      .catch((e) => setError(errorText(e)));
  };

  if (error && !list) return <Alert tone="danger">{error}</Alert>;
  if (!list) return <Spinner />;

  const groups: { usage: OSDDriverUsage; icon: React.ReactNode }[] = [
    { usage: "pe", icon: <HardDrive className="size-4" /> },
    { usage: "os", icon: <MonitorCog className="size-4" /> },
  ];

  return (
    <div className="space-y-6">
      {notice && <Alert tone="success">{notice}</Alert>}
      {error && <Alert tone="danger">{error}</Alert>}
      {groups.map(({ usage, icon }) => {
        const items = list.filter((d) => d.usage === usage);
        return (
          <Card
            key={usage}
            title={
              <span className="flex items-center gap-2">
                <span className="text-primary">{icon}</span>
                {t(`osd.drivers.usage.${usage}`)}
              </span>
            }
            description={t(`osd.drivers.usage.${usage}Hint`)}
            actions={
              manage && (
                <Button size="sm" variant={usage === "pe" ? "secondary" : "primary"} icon={<Plus className="size-4" />} onClick={() => setEdit({ driver: null, usage })}>
                  {t("osd.drivers.add")}
                </Button>
              )
            }
          >
            {items.length === 0 ? (
              <Empty icon={<Cpu className="size-5" />} title={usage === "pe" ? t("osd.drivers.nonePe") : t("osd.drivers.noneOs")}>
                {t(`osd.drivers.empty.${usage}`)}
              </Empty>
            ) : (
              <TableShell
                minWidth={760}
                head={
                  <>
                    <Th>{t("osd.fields.name")}</Th>
                    <Th>{t("osd.drivers.match")}</Th>
                    <Th>{t("osd.drivers.file")}</Th>
                    <Th className="text-right">
                      <span className="sr-only">{t("common.actions")}</span>
                    </Th>
                  </>
                }
              >
                {items.map((d) => {
                  const explicitOnly = d.usage === "os" && !d.manufacturer && !d.model;
                  return (
                    <tr key={d.id}>
                      <td className={td}>
                        <div className="font-medium">{d.name}</div>
                        {d.notes && <p className="max-w-72 truncate text-xs text-muted">{d.notes}</p>}
                      </td>
                      <td className={td}>
                        {explicitOnly ? (
                          <Badge>{t("osd.drivers.linkedOnly")}</Badge>
                        ) : !d.manufacturer && !d.model ? (
                          <Badge>{t("osd.drivers.perMedium")}</Badge>
                        ) : (
                          <div className="font-mono text-xs">
                            <div>
                              <span className="font-sans text-muted">{t("osd.fields.manufacturer")}: </span>
                              {d.manufacturer || "*"}
                            </div>
                            <div>
                              <span className="font-sans text-muted">{t("osd.fields.model")}: </span>
                              {d.model || "*"}
                            </div>
                          </div>
                        )}
                      </td>
                      <td className={`${td} text-xs`}>
                        <div className="max-w-64 truncate font-mono" title={d.fileName}>
                          {d.fileName}
                        </div>
                        <div className="text-muted">{formatBytes(d.size, i18n.language)} · {formatDate(d.createdAt, i18n.language)}</div>
                      </td>
                      <td className={`${td} text-right whitespace-nowrap`}>
                        {manage && (
                          <div className="inline-flex gap-1">
                            <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEdit({ driver: d, usage: d.usage })} aria-label={t("common.edit")} title={t("common.edit")} />
                            <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => remove(d)} aria-label={t("common.delete")} title={t("common.delete")} />
                          </div>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </TableShell>
            )}
          </Card>
        );
      })}
      <Alert tone="info" title={t("osd.drivers.matchTitle")}>
        {t("osd.drivers.matchHelp")}
      </Alert>
      {edit && (
        <DriverDialog
          driver={edit.driver}
          usage={edit.usage}
          onClose={() => setEdit(null)}
          onSaved={(d) => {
            setEdit(null);
            setNotice(t("osd.drivers.saved", { name: d.name }));
            load();
          }}
        />
      )}
    </div>
  );
}

function DriverDialog({ driver, usage, onClose, onSaved }: { driver: OSDDriver | null; usage: OSDDriverUsage; onClose: () => void; onSaved: (d: OSDDriver) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useOsdError();
  const input = useRef<HTMLInputElement>(null);
  const [f, setF] = useState({
    name: driver?.name ?? "",
    usage: driver?.usage ?? usage,
    manufacturer: driver?.manufacturer ?? "",
    model: driver?.model ?? "",
    notes: driver?.notes ?? "",
  });
  const [file, setFile] = useState<{ sha256: string; size: number; name: string } | null>(null);
  const [progress, setProgress] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));

  const pick = async (fl: File | undefined) => {
    if (!fl) return;
    setError(null);
    if (!/\.(zip|cab)$/i.test(fl.name)) {
      setError(t("osd.errors.unsupported_driver_file"));
      return;
    }
    setProgress(0);
    try {
      const r = await uploadFile<{ sha256: string; size: number; name: string }>("/osdeploy/drivers/file", fl, setProgress);
      setFile(r);
      if (!f.name) set({ name: r.name.replace(/\.(zip|cab)$/i, "") });
    } catch (e) {
      // uploadFile reports 413 as installer_too_large; here it is a driver.
      setError(errorText(e instanceof ApiError && e.status === 413 ? new ApiError(413, "driver_too_large") : e));
    } finally {
      setProgress(null);
    }
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    (driver ? put<OSDDriver>(`/osdeploy/drivers/${driver.id}`, f) : post<OSDDriver>("/osdeploy/drivers", { ...f, sha256: file?.sha256, fileName: file?.name }))
      .then(onSaved)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={driver ? t("osd.drivers.editTitle", { name: driver.name }) : t("osd.drivers.add")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-driver" loading={busy} disabled={!f.name.trim() || (!driver && !file) || progress != null}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="osd-driver" onSubmit={submit} className="space-y-4">
        {error && <Alert tone="danger">{error}</Alert>}
        {!driver && (
          <div
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => {
              e.preventDefault();
              void pick(e.dataTransfer.files[0]);
            }}
            className="flex flex-col items-center gap-2 rounded-lg border-2 border-dashed border-line px-4 py-6 text-center"
          >
            {file ? (
              <>
                <Check className="size-6 text-success" />
                <div className="font-medium">{file.name}</div>
                <div className="font-mono text-xs break-all text-muted">
                  {formatBytes(file.size, i18n.language)} · SHA-256 {file.sha256.slice(0, 16)}…
                </div>
              </>
            ) : (
              <>
                <FileUp className="size-6 text-muted" />
                <div className="text-sm text-muted">{t("osd.drivers.drop")}</div>
              </>
            )}
            {progress != null ? (
              <div className="w-64">
                <Bar value={progress} label={t("osd.sources.progress")} />
              </div>
            ) : (
              <Button size="sm" variant="secondary" onClick={() => input.current?.click()}>
                {file ? t("osd.sources.other") : t("osd.sources.choose")}
              </Button>
            )}
            <input ref={input} type="file" accept=".zip,.cab" className="hidden" onChange={(e) => void pick(e.target.files?.[0])} />
          </div>
        )}
        <Field label={t("osd.fields.name")}>{(id) => <Input id={id} value={f.name} onChange={(e) => set({ name: e.target.value })} maxLength={200} />}</Field>
        <div className="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-label={t("osd.drivers.usageLabel")}>
          {(["pe", "os"] as OSDDriverUsage[]).map((u) => (
            <label
              key={u}
              className={`flex cursor-pointer gap-3 rounded-md border p-3 focus-within:ring-2 focus-within:ring-primary ${f.usage === u ? "border-primary bg-primary/5" : "border-line hover:bg-surface-muted"}`}
            >
              <input type="radio" name="usage" className="mt-0.5 size-4 accent-primary" checked={f.usage === u} onChange={() => set({ usage: u })} />
              <span>
                <span className="block text-sm font-medium">{t(`osd.drivers.usage.${u}`)}</span>
                <span className="block text-xs text-muted">{t(`osd.drivers.usage.${u}Hint`)}</span>
              </span>
            </label>
          ))}
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("osd.fields.manufacturer")}>{(id) => <Input id={id} value={f.manufacturer} onChange={(e) => set({ manufacturer: e.target.value })} placeholder="HP, Dell Inc., LENOVO" />}</Field>
          <Field label={t("osd.fields.model")}>{(id) => <Input id={id} value={f.model} onChange={(e) => set({ model: e.target.value })} placeholder="HP EliteBook 8* G10" />}</Field>
        </div>
        <p className="-mt-2 text-xs text-muted">{f.usage === "pe" ? t("osd.drivers.peMatchHint") : !f.manufacturer.trim() && !f.model.trim() ? t("osd.drivers.osEmptyMatch") : t("osd.drivers.matchHint")}</p>
        <Field label={t("osd.fields.notes")}>
          {(id) => <textarea id={id} rows={2} value={f.notes} onChange={(e) => set({ notes: e.target.value })} className="w-full rounded-md border border-line bg-surface px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-primary" />}
        </Field>
      </form>
    </Modal>
  );
}
