import { useCallback, useEffect, useId, useMemo, useRef, useState, type ClipboardEvent, type KeyboardEvent } from "react";
import { Link } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowRight, Loader2, Undo2, MapPin, MapPinOff, Pencil, Plus, Server, Trash2, X } from "lucide-react";
import { ApiError, del, get, post, put, type Site, type SiteBody, type SiteList, type SitePreview } from "../../api";
import { Alert, Badge, Button, Card, Field, Input, Modal, PageHeader, Spinner, Switch, useErrorText } from "../../components/ui";
import { primeSites, SatelliteDot } from "../../components/Sites";

const maxSubnets = 50;

// isSubnet is a light client-side check (the server normalizes and decides):
// an IPv4 or IPv6 address with an optional prefix length.
function isSubnet(s: string): boolean {
  const [addr, bits, ...rest] = s.split("/");
  if (rest.length) return false;
  let max: number;
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(addr)) {
    if (addr.split(".").some((o) => Number(o) > 255)) return false;
    max = 32;
  } else if (addr.includes(":") && /^[0-9a-fA-F:.]+$/.test(addr) && (addr.match(/::/g) ?? []).length <= 1) {
    max = 128;
  } else return false;
  if (bits === undefined) return true;
  return /^\d{1,3}$/.test(bits) && Number(bits) <= max;
}

// Admin > Sites: physical locations with their own subnets. Devices belong to
// the site whose subnet contains their address; satellite servers at a site are
// the contact point and download cache for its devices.
export function Sites() {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const [data, setData] = useState<SiteList | null>(null);
  const [msg, setMsg] = useState<{ tone: "success" | "danger"; text: string } | null>(null);
  const [editing, setEditing] = useState<Site | "new" | null>(null);
  const [deleting, setDeleting] = useState<Site | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    get<SiteList>("/sites")
      .then((l) => {
        primeSites(l);
        setData(l);
      })
      .catch((e) => setMsg({ tone: "danger", text: errorText(e) }));
  }, []);
  useEffect(() => {
    load();
    // Refresh the satellite states and counts, but not in a hidden tab.
    const id = setInterval(() => document.visibilityState === "visible" && load(), 15000);
    return () => clearInterval(id);
  }, [load]);

  const remove = async () => {
    if (!deleting) return;
    setBusy(true);
    try {
      await del(`/sites/${deleting.id}`);
      setMsg({ tone: "success", text: t("sites.deleted", { name: deleting.name }) });
      setDeleting(null);
      load();
    } catch (e) {
      setMsg({ tone: "danger", text: errorText(e) });
    } finally {
      setBusy(false);
    }
  };

  const sites = data?.sites ?? [];
  const serverSite = sites.find((s) => s.serverLocation) ?? null;

  return (
    <div className="space-y-6">
      <PageHeader
        title={t("sites.title")}
        description={t("sites.subtitle")}
        actions={
          <Button icon={<Plus className="size-4" />} onClick={() => setEditing("new")}>
            {t("sites.add")}
          </Button>
        }
      />
      {msg && <Alert tone={msg.tone}>{msg.text}</Alert>}
      {!data ? (
        <Spinner />
      ) : (
        <>
          {data.unassignedDevices > 0 && <UnknownHint count={data.unassignedDevices} />}
          {sites.length === 0 ? <Empty onAdd={() => setEditing("new")} /> : <SiteTable sites={sites} onEdit={setEditing} onDelete={setDeleting} />}
        </>
      )}

      <SiteForm
        open={editing !== null}
        site={editing === "new" ? null : editing}
        serverSite={serverSite}
        onClose={() => setEditing(null)}
        onSaved={(s, created) => {
          setEditing(null);
          setMsg({ tone: "success", text: t(created ? "sites.created" : "sites.saved", { name: s.name }) });
          load();
        }}
      />
      <Modal
        open={!!deleting}
        onClose={() => setDeleting(null)}
        title={t("sites.deleteTitle", { name: deleting?.name ?? "" })}
        footer={
          <>
            <Button variant="secondary" onClick={() => setDeleting(null)}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" loading={busy} onClick={remove}>
              {t("sites.delete")}
            </Button>
          </>
        }
      >
        {deleting && (
          <div className="space-y-3 text-sm">
            <p>{t("sites.deleteText")}</p>
            <ul className="list-disc space-y-1 pl-5 text-muted">
              {deleting.satellites.length > 0 && <li>{t("sites.deleteSatellites", { count: deleting.satellites.length })}</li>}
              <li>{t("sites.deleteDevices", { count: deleting.devices })}</li>
              {deleting.serverLocation && <li>{t("sites.deleteServerLocation")}</li>}
            </ul>
          </div>
        )}
      </Modal>
    </div>
  );
}

function UnknownHint({ count }: { count: number }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-warning/40 bg-warning/5 px-4 py-3 text-sm" role="status">
      <MapPinOff className="size-4 shrink-0 text-warning" aria-hidden />
      <p className="min-w-[14rem] flex-1">
        <span className="font-medium">{t("sites.unknown", { count })}</span> <span className="text-muted">{t("sites.unknownHint")}</span>
      </p>
      <Link
        to="/devices?site=none"
        className="inline-flex items-center gap-1 rounded-md font-medium text-primary hover:underline focus-visible:ring-2 focus-visible:ring-primary focus-visible:outline-none"
      >
        {t("sites.showDevices")}
        <ArrowRight className="size-4" aria-hidden />
      </Link>
    </div>
  );
}

function Empty({ onAdd }: { onAdd: () => void }) {
  const { t } = useTranslation();
  return (
    <Card title={t("sites.empty.title")} description={t("sites.empty.subtitle")}>
      <ol className="space-y-3 text-sm">
        <li>1. {t("sites.empty.server")}</li>
        <li>2. {t("sites.empty.branches")}</li>
        <li>3. {t("sites.empty.satellites")}</li>
      </ol>
      <div className="mt-4">
        <Button icon={<Plus className="size-4" />} onClick={onAdd}>
          {t("sites.add")}
        </Button>
      </div>
    </Card>
  );
}

function SubnetChip({ value }: { value: string }) {
  return <span className="inline-flex items-center rounded-sm border border-line bg-surface-muted px-1.5 py-0.5 font-mono text-xs whitespace-nowrap">{value}</span>;
}

// The parts of one site row, shared by the table (wide screens) and the stacked list (phones).
function SiteName({ s }: { s: Site }) {
  const { t } = useTranslation();
  return (
    <div className="flex items-start gap-3">
      <span className={`grid size-8 shrink-0 place-items-center rounded-md ${s.serverLocation ? "bg-primary/10 text-primary" : "bg-surface-muted text-muted"}`} aria-hidden>
        {s.serverLocation ? <Server className="size-4" /> : <MapPin className="size-4" />}
      </span>
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{s.name}</span>
          {s.serverLocation && <Badge tone="primary">{t("sites.serverLocation")}</Badge>}
        </div>
        {s.description && <p className="mt-0.5 max-w-xs text-xs text-muted">{s.description}</p>}
      </div>
    </div>
  );
}

function SubnetList({ s }: { s: Site }) {
  const { t } = useTranslation();
  const shown = 4;
  if (s.subnets.length === 0) return <span className="text-muted">{t("sites.noSubnets")}</span>;
  return (
    <div className="flex max-w-sm flex-wrap gap-1.5">
      {s.subnets.slice(0, shown).map((n) => (
        <SubnetChip key={n} value={n} />
      ))}
      {s.subnets.length > shown && (
        <span className="inline-flex items-center px-1 text-xs text-muted" title={s.subnets.slice(shown).join(", ")}>
          {t("sites.moreSubnets", { count: s.subnets.length - shown })}
        </span>
      )}
    </div>
  );
}

function SatelliteList({ s }: { s: Site }) {
  const { t } = useTranslation();
  if (s.satellites.length === 0) return <span className="text-muted">{s.serverLocation ? t("sites.direct") : t("sites.noSatellites")}</span>;
  return (
    <ul className="space-y-1">
      {s.satellites.map((sat) => (
        <li key={sat.id} className="flex items-center gap-2">
          <SatelliteDot state={sat.state} />
          <Link to="/admin/distribution" className="truncate hover:text-primary hover:underline focus-visible:ring-2 focus-visible:ring-primary focus-visible:outline-none">
            {sat.name}
          </Link>
        </li>
      ))}
    </ul>
  );
}

function DevicesLink({ s }: { s: Site }) {
  const { t, i18n } = useTranslation();
  return (
    <Link
      to={`/devices?site=${s.id}`}
      className="rounded-sm text-base font-semibold tabular-nums hover:text-primary hover:underline focus-visible:ring-2 focus-visible:ring-primary focus-visible:outline-none"
      aria-label={t("sites.devicesAt", { count: s.devices, name: s.name })}
    >
      {s.devices.toLocaleString(i18n.language)}
    </Link>
  );
}

function RowActions({ s, onEdit, onDelete }: { s: Site; onEdit: (s: Site) => void; onDelete: (s: Site) => void }) {
  const { t } = useTranslation();
  return (
    <div className="flex justify-end gap-1">
      <Button variant="ghost" size="sm" icon={<Pencil className="size-4" />} onClick={() => onEdit(s)} aria-label={t("sites.editTitle", { name: s.name })} title={t("common.edit")} />
      <Button variant="ghost" size="sm" icon={<Trash2 className="size-4" />} onClick={() => onDelete(s)} aria-label={t("sites.deleteTitle", { name: s.name })} title={t("common.delete")} />
    </div>
  );
}

function SiteTable({ sites, onEdit, onDelete }: { sites: Site[]; onEdit: (s: Site) => void; onDelete: (s: Site) => void }) {
  const { t } = useTranslation();
  const th = "py-3 font-medium";
  return (
    <Card>
      <div className="-mx-5 -my-5 hidden md:block">
        <table className="w-full text-sm">
          <caption className="sr-only">{t("sites.title")}</caption>
          <thead className="border-b border-line text-left text-xs text-muted uppercase">
            <tr>
              <th scope="col" className={`px-5 ${th}`}>
                {t("sites.site")}
              </th>
              <th scope="col" className={`px-3 ${th}`}>
                {t("sites.subnets")}
              </th>
              <th scope="col" className={`px-3 ${th}`}>
                {t("sites.satellites")}
              </th>
              <th scope="col" className={`px-3 text-right ${th}`}>
                {t("sites.devices")}
              </th>
              <th scope="col" className="w-24 px-5 py-3">
                <span className="sr-only">{t("sites.actions")}</span>
              </th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {sites.map((s) => (
              <tr key={s.id} className="align-top hover:bg-surface-muted/50">
                <td className="px-5 py-3.5">
                  <SiteName s={s} />
                </td>
                <td className="px-3 py-3.5">
                  <SubnetList s={s} />
                </td>
                <td className="px-3 py-3.5">
                  <SatelliteList s={s} />
                </td>
                <td className="px-3 py-3.5 text-right">
                  <DevicesLink s={s} />
                </td>
                <td className="px-5 py-3">
                  <RowActions s={s} onEdit={onEdit} onDelete={onDelete} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <ul className="-mx-5 -my-5 divide-y divide-line md:hidden" aria-label={t("sites.title")}>
        {sites.map((s) => (
          <li key={s.id} className="space-y-3 px-5 py-4 text-sm">
            <div className="flex items-start justify-between gap-2">
              <SiteName s={s} />
              <RowActions s={s} onEdit={onEdit} onDelete={onDelete} />
            </div>
            <dl className="grid grid-cols-[minmax(96px,35%)_1fr] gap-x-3 gap-y-2.5">
              <dt className="text-muted">{t("sites.subnets")}</dt>
              <dd className="min-w-0">
                <SubnetList s={s} />
              </dd>
              <dt className="text-muted">{t("sites.satellites")}</dt>
              <dd className="min-w-0">
                <SatelliteList s={s} />
              </dd>
              <dt className="text-muted">{t("sites.devices")}</dt>
              <dd>
                <DevicesLink s={s} />
              </dd>
            </dl>
          </li>
        ))}
      </ul>
      <p className="-mx-5 mt-5 -mb-5 border-t border-line px-5 py-3 text-xs text-muted">{t("sites.matching")}</p>
    </Card>
  );
}

// SubnetInput: subnets as chips. Enter, comma or space adds what was typed;
// Backspace in the empty box removes the last one; pasting a list adds them all.
function SubnetInput({ id, value, onChange, draft, onDraft }: { id: string; value: string[]; onChange: (v: string[]) => void; draft: string; onDraft: (v: string) => void }) {
  const { t } = useTranslation();
  const hintId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const add = (raw: string) => {
    const parts = raw
      .split(/[\s,;]+/)
      .map((p) => p.trim())
      .filter(Boolean);
    if (!parts.length) return;
    const next = [...value];
    for (const p of parts) if (!next.includes(p)) next.push(p);
    onChange(next);
    onDraft("");
  };
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if ((e.key === "Enter" || e.key === "," || e.key === " " || e.key === ";") && draft.trim()) {
      e.preventDefault();
      add(draft);
    } else if (e.key === "Enter") {
      e.preventDefault();
    } else if (e.key === "Backspace" && !draft && value.length) {
      onChange(value.slice(0, -1));
    }
  };
  const onPaste = (e: ClipboardEvent<HTMLInputElement>) => {
    const text = e.clipboardData.getData("text");
    if (/[\s,;]/.test(text.trim())) {
      e.preventDefault();
      add(draft + text);
    }
  };
  const invalid = value.filter((v) => !isSubnet(v));
  return (
    <div>
      <div
        className="flex min-h-9 w-full cursor-text flex-wrap items-center gap-1.5 rounded-md border border-line bg-surface px-2 py-1.5 focus-within:ring-2 focus-within:ring-primary focus-within:ring-offset-2 focus-within:ring-offset-surface"
        onClick={() => inputRef.current?.focus()}
      >
        <ul className="contents" aria-label={t("sites.subnets")}>
          {value.map((v) => {
            const bad = !isSubnet(v);
            return (
              <li
                key={v}
                className={`inline-flex items-center gap-1 rounded-sm border py-0.5 pr-0.5 pl-1.5 font-mono text-xs ${bad ? "border-danger/50 bg-danger/10 text-danger" : "border-line bg-surface-muted"}`}
                title={bad ? t("sites.errors.invalid_subnet") : undefined}
              >
                {v}
                {bad && <span className="sr-only">({t("sites.invalidChip")})</span>}
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    onChange(value.filter((x) => x !== v));
                  }}
                  aria-label={t("sites.removeSubnet", { subnet: v })}
                  className="grid size-5 place-items-center rounded-sm text-muted hover:bg-line hover:text-fg focus-visible:ring-2 focus-visible:ring-primary focus-visible:outline-none"
                >
                  <X className="size-3" />
                </button>
              </li>
            );
          })}
        </ul>
        <input
          ref={inputRef}
          id={id}
          value={draft}
          onChange={(e) => onDraft(e.target.value)}
          onKeyDown={onKey}
          onPaste={onPaste}
          onBlur={() => draft.trim() && add(draft)}
          placeholder={value.length ? "" : "10.1.0.0/16"}
          aria-describedby={hintId}
          aria-invalid={invalid.length > 0 || undefined}
          autoComplete="off"
          spellCheck={false}
          className="h-6 min-w-[9rem] flex-1 bg-transparent px-1 font-mono text-sm text-fg outline-none placeholder:text-muted/70"
        />
      </div>
      <p id={hintId} className={`mt-1.5 text-xs ${invalid.length ? "text-danger" : "text-muted"}`}>
        {invalid.length ? t("sites.invalidSubnets", { list: invalid.join(", ") }) : value.length > maxSubnets ? t("sites.tooMany", { max: maxSubnets }) : t("sites.subnetsHint")}
      </p>
    </div>
  );
}

function SiteForm({ open, site, serverSite, onClose, onSaved }: { open: boolean; site: Site | null; serverSite: Site | null; onClose: () => void; onSaved: (s: Site, created: boolean) => void }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [subnets, setSubnets] = useState<string[]>([]);
  const [draft, setDraft] = useState("");
  const [serverLocation, setServerLocation] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setError(null);
    setName(site?.name ?? "");
    setDescription(site?.description ?? "");
    setSubnets(site?.subnets ?? []);
    setDraft("");
    setServerLocation(site?.serverLocation ?? false);
  }, [open, site]);

  // Site-specific wording for the contract's error codes; anything else falls back to the general text.
  const siteError = (e: unknown) => {
    if (e instanceof ApiError && i18n.exists(`sites.errors.${e.code}`)) {
      const m = t(`sites.errors.${e.code}`);
      return e.detail ? `${m} (${e.detail})` : m;
    }
    return errorText(e);
  };

  const save = async (e: React.FormEvent) => {
    e.preventDefault();
    const all = draft.trim() ? [...subnets, ...draft.split(/[\s,;]+/).filter((p) => p && !subnets.includes(p))] : subnets;
    if (draft.trim()) {
      setSubnets(all);
      setDraft("");
    }
    if (!name.trim()) return setError(t("sites.errors.invalid_name"));
    if (all.some((s) => !isSubnet(s)) || all.length > maxSubnets) return setError(t("sites.errors.invalid_subnet"));
    setBusy(true);
    setError(null);
    const body: SiteBody = { name: name.trim(), description: description.trim(), subnets: all, serverLocation };
    try {
      const saved = site ? await put<Site>(`/sites/${site.id}`, body) : await post<Site>("/sites", body);
      onSaved(saved ?? ({ ...body, id: site?.id ?? 0 } as Site), !site);
    } catch (err) {
      setError(siteError(err));
    } finally {
      setBusy(false);
    }
  };

  const otherServerSite = serverSite && serverSite.id !== site?.id ? serverSite : null;

  return (
    <Modal
      open={open}
      onClose={onClose}
      wide
      title={site ? t("sites.editTitle", { name: site.name }) : t("sites.addTitle")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="site-form" loading={busy} disabled={!name.trim()}>
            {site ? t("common.save") : t("sites.create")}
          </Button>
        </>
      }
    >
      <form id="site-form" onSubmit={save} className="space-y-4" noValidate>
        {error && <Alert tone="danger">{error}</Alert>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t("sites.name")}>
            {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={80} placeholder={t("sites.namePlaceholder")} required autoFocus />}
          </Field>
          <Field label={t("sites.description")}>
            {(id) => <Input id={id} value={description} onChange={(e) => setDescription(e.target.value)} maxLength={200} placeholder={t("sites.descriptionPlaceholder")} />}
          </Field>
        </div>
        <Field label={t("sites.subnets")}>{(id) => <SubnetInput id={id} value={subnets} onChange={setSubnets} draft={draft} onDraft={setDraft} />}</Field>
        <div className="rounded-md border border-line px-3.5 py-3">
          <Switch checked={serverLocation} onChange={setServerLocation} label={t("sites.serverLocationLabel")} description={t("sites.serverLocationHint")} />
          {serverLocation && otherServerSite && <p className="mt-2 pl-12 text-xs text-warning">{t("sites.serverLocationMoves", { name: otherServerSite.name })}</p>}
        </div>
        <Preview open={open} siteId={site?.id ?? 0} subnets={subnets} />
      </form>
    </Modal>
  );
}

// Preview: which devices would be at this site with these subnets, refreshed
// while the subnets change.
function Preview({ open, siteId, subnets }: { open: boolean; siteId: number; subnets: string[] }) {
  const { t, i18n } = useTranslation();
  const errorText = useErrorText();
  const valid = useMemo(() => subnets.filter(isSubnet), [subnets]);
  const key = valid.join(",");
  const [data, setData] = useState<SitePreview | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const seq = useRef(0);
  // Answers per subnet list while the dialog is open: removing a subnet again
  // or toggling back shows the earlier answer without asking the server.
  const answers = useRef(new Map<string, SitePreview>());
  useEffect(() => answers.current.clear(), [open, siteId]);

  useEffect(() => {
    if (!open) return;
    const n = ++seq.current;
    if (!valid.length) {
      setData(null);
      setLoading(false);
      setError(null);
      return;
    }
    const known = answers.current.get(key);
    if (known) {
      setData(known);
      setLoading(false);
      setError(null);
      return;
    }
    setLoading(true);
    const id = setTimeout(() => {
      post<SitePreview>("/sites/preview", { id: siteId, subnets: valid })
        .then((d) => {
          answers.current.set(key, d);
          if (n !== seq.current) return;
          setData(d);
          setError(null);
        })
        .catch((e) => n === seq.current && setError(errorText(e)))
        .finally(() => n === seq.current && setLoading(false));
    }, 400);
    return () => clearTimeout(id);
  }, [open, siteId, key]);

  const sample = (data?.sample ?? []).slice(0, 5);
  const fmt = (n: number) => n.toLocaleString(i18n.language);

  return (
    <section className="rounded-lg border border-primary/25 bg-primary/5" aria-labelledby="site-preview-title">
      <header className="flex items-center justify-between gap-3 px-4 pt-3">
        <h3 id="site-preview-title" className="text-sm font-semibold">
          {t("sites.preview.title")}
        </h3>
        {loading && <Loader2 className="size-4 animate-spin text-primary" aria-label={t("common.loading")} />}
      </header>
      <div className="px-4 pt-2 pb-4" aria-live="polite" aria-busy={loading}>
        {!valid.length ? (
          <p className="text-sm text-muted">{t("sites.preview.empty")}</p>
        ) : error ? (
          <p className="text-sm text-danger">{error}</p>
        ) : !data ? (
          <p className="text-sm text-muted">{t("sites.preview.loading")}</p>
        ) : (
          <div className={`space-y-3 transition-opacity ${loading ? "opacity-60" : ""}`}>
            <div className="flex flex-wrap items-baseline gap-x-6 gap-y-1">
              <p className="flex items-baseline gap-2">
                <span className="text-2xl font-semibold tabular-nums">{fmt(data.devices)}</span>
                <span className="text-sm">{t("sites.preview.devices", { count: data.devices })}</span>
              </p>
              {data.devices > 0 && (
                <p className="flex items-baseline gap-2">
                  <span className={`text-2xl font-semibold tabular-nums ${data.moves > 0 ? "text-warning" : "text-muted"}`}>{fmt(data.moves)}</span>
                  <span className="text-sm">{t("sites.preview.moves", { count: data.moves })}</span>
                </p>
              )}
            </div>
            {sample.length > 0 && (
              <div>
                <p className="mb-1.5 text-xs text-muted">{t("sites.preview.examples")}</p>
                <ul className="divide-y divide-line overflow-hidden rounded-md border border-line bg-surface text-sm">
                  {sample.map((d) => (
                    <li key={d.id} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 px-3 py-1.5">
                      <span className="min-w-0 flex-1 truncate font-medium">{d.hostname}</span>
                      <span className="font-mono text-xs text-muted">{d.ip}</span>
                      {d.fromSite && (
                        <span className="inline-flex items-center gap-1 rounded-sm bg-warning/10 px-1.5 py-0.5 text-xs font-medium text-fg">
                          <Undo2 className="size-3 text-warning" aria-hidden />
                          {t("sites.preview.from", { name: d.fromSite })}
                        </span>
                      )}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
