import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Boxes, CheckCircle2, Layers, Pencil, Plus, Search, Trash2, Users, X } from "lucide-react";
import { del, get, post, put, type DeviceGroup, type PackagesView, type SoftwareSetView } from "../../api";
import { useAuth } from "../../auth";
import { Alert, Badge, Button, Card, Field, Input, Modal, Spinner, useErrorText } from "../../components/ui";
import { PlatformBadge } from "../devices/util";

// Software sets: packages that belong together ("Standard workstation"),
// linked to groups. Every package of a set is an ongoing deployment, so
// devices that join a group get the whole set and keep it current.

type Form = { id?: number; name: string; description: string; packageIds: number[]; groupIds: number[] };

export function Sets() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const { can } = useAuth();
  const deploy = can("software.deploy");
  const [sets, setSets] = useState<SoftwareSetView[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [form, setForm] = useState<Form | null>(null);
  const [deleting, setDeleting] = useState<SoftwareSetView | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    get<SoftwareSetView[]>("/software/sets")
      .then(setSets)
      .catch((e) => setError(errorText(e)));
  }, []);
  useEffect(load, [load]);

  const remove = async () => {
    if (!deleting) return;
    setBusy(true);
    try {
      await del(`/software/sets/${deleting.id}`);
      setDeleting(null);
      load();
    } catch (e) {
      setError(errorText(e));
      setDeleting(null);
    } finally {
      setBusy(false);
    }
  };

  if (!sets) return error ? <Alert tone="danger">{error}</Alert> : <Spinner />;
  return (
    <div className="space-y-6">
      {error && <Alert tone="danger">{error}</Alert>}
      <Card
        title={t("software.sets.title", { count: sets.length })}
        description={t("software.sets.hint")}
        actions={
          deploy && (
            <Button icon={<Plus className="size-4" />} onClick={() => setForm({ name: "", description: "", packageIds: [], groupIds: [] })}>
              {t("software.sets.add")}
            </Button>
          )
        }
      >
        {sets.length === 0 ? (
          <div className="flex flex-col items-center gap-3 py-10 text-center">
            <span className="grid size-12 place-items-center rounded-full bg-primary/10 text-primary">
              <Layers className="size-6" />
            </span>
            <p className="font-medium">{t("software.sets.emptyTitle")}</p>
            <p className="max-w-md text-sm text-muted">{t("software.sets.emptyText")}</p>
          </div>
        ) : (
          <div className="grid gap-4 xl:grid-cols-2">
            {sets.map((s) => (
              <SetCard
                key={s.id}
                set={s}
                manage={deploy}
                onEdit={() => setForm({ id: s.id, name: s.name, description: s.description, packageIds: [...s.packageIds], groupIds: [...s.groupIds] })}
                onDelete={() => setDeleting(s)}
              />
            ))}
          </div>
        )}
      </Card>
      {form && (
        <SetForm
          form={form}
          onClose={() => setForm(null)}
          onSaved={() => {
            setForm(null);
            load();
          }}
        />
      )}
      <Modal
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={t("software.sets.deleteTitle")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setDeleting(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" loading={busy} onClick={remove}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <p className="text-sm">{t("software.sets.deleteText", { name: deleting?.name ?? "" })}</p>
      </Modal>
    </div>
  );
}

function SetCard({ set, manage, onEdit, onDelete }: { set: SoftwareSetView; manage: boolean; onEdit: () => void; onDelete: () => void }) {
  const { t } = useTranslation();
  const c = set.compliance;
  const pct = c.devices ? Math.round((c.compliant / c.devices) * 100) : 0;
  return (
    <div className="flex flex-col gap-4 rounded-xl border border-line bg-surface p-5">
      <div className="flex items-start gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-gradient-to-br from-primary/20 to-primary/5 text-primary">
          <Boxes className="size-5" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="font-semibold">{set.name}</div>
          {set.description && <div className="text-sm text-muted">{set.description}</div>}
        </div>
        {manage && (
          <div className="flex gap-1">
            <Button size="sm" variant="ghost" onClick={onEdit} aria-label={t("common.edit")} title={t("common.edit")}>
              <Pencil className="size-4" />
            </Button>
            <Button size="sm" variant="ghost" onClick={onDelete} aria-label={t("common.delete")} title={t("common.delete")}>
              <Trash2 className="size-4" />
            </Button>
          </div>
        )}
      </div>
      <ol className="space-y-1.5">
        {set.packages.map((p, i) => {
          const d = set.deployments.find((x) => x.packageId === p.id);
          const done = d ? d.counts.completed + d.counts.skipped : 0;
          return (
            <li key={p.id} className="flex items-center gap-2 text-sm">
              <span className="grid size-5 shrink-0 place-items-center rounded-full bg-surface-muted text-[11px] text-muted tabular-nums">{i + 1}</span>
              <span className="min-w-0 flex-1 truncate">{p.name}</span>
              <PlatformBadge platform={p.platform} />
              {d && (
                <Link to={`/deployments/${d.id}`} className="text-xs text-muted tabular-nums hover:text-primary">
                  {done}/{d.counts.total}
                  {d.counts.failed > 0 && <span className="ml-1 text-danger">· {t("software.sets.failedCount", { count: d.counts.failed })}</span>}
                </Link>
              )}
            </li>
          );
        })}
      </ol>
      <div className="flex flex-wrap items-center gap-1.5">
        <Users className="size-4 text-muted" />
        {set.groups.length === 0 ? <span className="text-sm text-muted">{t("software.sets.noGroups")}</span> : set.groups.map((g) => <Badge key={g.id}>{g.name}</Badge>)}
      </div>
      <div className="space-y-1.5">
        <div className="flex h-2 overflow-hidden rounded-full bg-surface-muted" role="img" aria-label={t("software.sets.compliance", { pct, done: c.compliant, total: c.devices })}>
          <div className="bg-success" style={{ width: `${c.devices ? (c.compliant / c.devices) * 100 : 0}%` }} />
          <div className="bg-primary/60" style={{ width: `${c.devices ? (c.pending / c.devices) * 100 : 0}%` }} />
          <div className="bg-danger" style={{ width: `${c.devices ? (c.failed / c.devices) * 100 : 0}%` }} />
        </div>
        <div className="flex items-center gap-1.5 text-xs text-muted">
          <CheckCircle2 className={`size-3.5 ${c.devices > 0 && c.compliant === c.devices ? "text-success" : ""}`} />
          {c.devices === 0 ? t("software.sets.noDevices") : t("software.sets.compliance", { pct, done: c.compliant, total: c.devices })}
          {c.failed > 0 && <span className="text-danger">· {t("software.sets.failedDevices", { count: c.failed })}</span>}
        </div>
      </div>
    </div>
  );
}

function SetForm({ form: initial, onClose, onSaved }: { form: Form; onClose: () => void; onSaved: () => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [form, setForm] = useState(initial);
  const [pkgs, setPkgs] = useState<PackagesView | null>(null);
  const [groups, setGroups] = useState<DeviceGroup[]>([]);
  const [filter, setFilter] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    get<PackagesView>("/software/packages")
      .then(setPkgs)
      .catch((e) => setError(errorText(e)));
    get<DeviceGroup[]>("/groups")
      .then(setGroups)
      .catch(() => setGroups([]));
  }, []);
  const byId = useMemo(() => new Map((pkgs?.packages ?? []).map((p) => [p.id, p])), [pkgs]);
  const candidates = (pkgs?.packages ?? []).filter((p) => !form.packageIds.includes(p.id) && (!filter.trim() || p.name.toLowerCase().includes(filter.trim().toLowerCase())));
  const move = (i: number, d: number) => {
    const ids = [...form.packageIds];
    [ids[i], ids[i + d]] = [ids[i + d], ids[i]];
    setForm({ ...form, packageIds: ids });
  };
  const save = async () => {
    setBusy(true);
    setError(null);
    try {
      const body = { name: form.name, description: form.description, packageIds: form.packageIds, groupIds: form.groupIds };
      if (form.id) await put(`/software/sets/${form.id}`, body);
      else await post("/software/sets", body);
      onSaved();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={form.id ? t("software.sets.editTitle") : t("software.sets.newTitle")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button loading={busy} disabled={!form.name.trim() || form.packageIds.length === 0} onClick={save}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div className="space-y-5">
        {error && <Alert tone="danger">{error}</Alert>}
        <div className="grid gap-4 md:grid-cols-2">
          <Field label={t("software.sets.name")}>
            {(id) => <Input id={id} value={form.name} placeholder={t("software.sets.namePlaceholder")} onChange={(e) => setForm({ ...form, name: e.target.value })} />}
          </Field>
          <Field label={t("software.sets.description")}>{(id) => <Input id={id} value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />}</Field>
        </div>
        <div className="grid gap-4 md:grid-cols-2">
          <div className="space-y-2">
            <div className="text-sm font-medium">{t("software.sets.packages", { count: form.packageIds.length })}</div>
            <p className="text-xs text-muted">{t("software.sets.orderHint")}</p>
            <ol className="min-h-24 space-y-1 rounded-lg border border-line p-2">
              {form.packageIds.length === 0 && <li className="p-2 text-sm text-muted">{t("software.sets.noPackages")}</li>}
              {form.packageIds.map((id, i) => (
                <li key={id} className="flex items-center gap-2 rounded-md bg-surface-muted/60 px-2 py-1.5 text-sm">
                  <span className="w-5 text-xs text-muted tabular-nums">{i + 1}</span>
                  <span className="min-w-0 flex-1 truncate">{byId.get(id)?.name ?? `#${id}`}</span>
                  <button type="button" disabled={i === 0} onClick={() => move(i, -1)} className="text-muted hover:text-fg disabled:opacity-30" aria-label={t("software.builder.up")}>
                    <ArrowUp className="size-4" />
                  </button>
                  <button
                    type="button"
                    disabled={i === form.packageIds.length - 1}
                    onClick={() => move(i, 1)}
                    className="text-muted hover:text-fg disabled:opacity-30"
                    aria-label={t("software.builder.down")}
                  >
                    <ArrowDown className="size-4" />
                  </button>
                  <button
                    type="button"
                    onClick={() => setForm({ ...form, packageIds: form.packageIds.filter((x) => x !== id) })}
                    className="text-muted hover:text-danger"
                    aria-label={t("common.delete")}
                  >
                    <X className="size-4" />
                  </button>
                </li>
              ))}
            </ol>
          </div>
          <div className="space-y-2">
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
              <Input value={filter} onChange={(e) => setFilter(e.target.value)} placeholder={t("software.filter")} className="pl-9" aria-label={t("software.filter")} />
            </div>
            <ul className="max-h-60 space-y-1 overflow-auto rounded-lg border border-line p-2">
              {candidates.map((p) => (
                <li key={p.id}>
                  <button
                    type="button"
                    onClick={() => setForm({ ...form, packageIds: [...form.packageIds, p.id] })}
                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-surface-muted"
                  >
                    <Plus className="size-4 text-primary" />
                    <span className="min-w-0 flex-1 truncate">{p.name}</span>
                    <PlatformBadge platform={p.platform} />
                  </button>
                </li>
              ))}
            </ul>
          </div>
        </div>
        <div className="space-y-2">
          <div className="text-sm font-medium">{t("software.sets.groups")}</div>
          <div className="flex flex-wrap gap-2">
            {groups.map((g) => {
              const on = form.groupIds.includes(g.id);
              return (
                <button
                  key={g.id}
                  type="button"
                  aria-pressed={on}
                  onClick={() => setForm({ ...form, groupIds: on ? form.groupIds.filter((x) => x !== g.id) : [...form.groupIds, g.id] })}
                  className={`rounded-full border px-3 py-1.5 text-sm transition-colors ${on ? "border-primary bg-primary text-white" : "border-line bg-surface hover:border-primary"}`}
                >
                  {g.name}
                </button>
              );
            })}
          </div>
          <p className="text-xs text-muted">{t("software.sets.groupsHint")}</p>
        </div>
      </div>
    </Modal>
  );
}
