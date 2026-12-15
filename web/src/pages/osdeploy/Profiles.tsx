import { useCallback, useEffect, useId, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Building2, Copy, KeyRound, Layers, Pencil, Plane, Plus, Server, ShieldCheck, Trash2, Users2, Wand2 } from "lucide-react";
import { del, get, post, put } from "../../api";
import { useAuth } from "../../auth";
import { useGroups } from "../../components/GroupScope";
import { Alert, Badge, Button, Field, Input, Modal, Select, Spinner, Switch } from "../../components/ui";
import { DriverPicker, Empty, TagInput, useOsdError } from "./util";
import { isServerEdition, type OSDDriver, type OSDJoinType, type OSDPasswordMode, type OSDProfile, type OSDProfileReq, type OSDSource } from "./types";

export function ProfilesTab() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const errorText = useOsdError();
  const [list, setList] = useState<OSDProfile[] | null>(null);
  const [sources, setSources] = useState<OSDSource[]>([]);
  const [drivers, setDrivers] = useState<OSDDriver[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [edit, setEdit] = useState<{ profile: OSDProfile | null; copy?: boolean } | null>(null);
  const manage = can("osdeploy.manage");

  const load = useCallback(() => {
    get<OSDProfile[]>("/osdeploy/profiles")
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

  const ready = sources.filter((s) => s.state === "ready");
  const remove = (p: OSDProfile) => {
    if (!confirm(t("osd.profiles.confirmDelete", { name: p.name }))) return;
    del(`/osdeploy/profiles/${p.id}`)
      .then(() => {
        setNotice(t("osd.profiles.deleted", { name: p.name }));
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
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-base font-semibold">{t("osd.profiles.title")}</h2>
          <p className="text-sm text-muted">{t("osd.profiles.hint")}</p>
        </div>
        {manage && (
          <Button icon={<Plus className="size-4" />} onClick={() => setEdit({ profile: null })} disabled={ready.length === 0} title={ready.length === 0 ? t("osd.profiles.needSource") : undefined}>
            {t("osd.profiles.add")}
          </Button>
        )}
      </div>
      {list.length === 0 ? (
        <Empty icon={<Layers className="size-5" />} title={t("osd.profiles.empty")}>
          {ready.length === 0 ? t("osd.profiles.needSource") : t("osd.profiles.emptyHint")}
        </Empty>
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          {list.map((p) => {
            const src = sources.find((s) => s.id === p.sourceId);
            const ed = src?.editions.find((e) => e.index === p.imageIndex);
            const server = ed ? isServerEdition(ed) : /server/i.test(p.editionName);
            return (
              <article key={p.id} className="flex flex-col rounded-lg border border-line bg-surface shadow-card">
                <div className="flex items-start gap-3 px-5 pt-4">
                  <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary">{server ? <Server className="size-5" /> : <Layers className="size-5" />}</span>
                  <div className="min-w-0 flex-1">
                    <h3 className="truncate font-semibold">{p.name}</h3>
                    <p className="truncate text-sm text-muted">{p.editionName || p.sourceName}</p>
                  </div>
                  {manage && (
                    <div className="flex gap-0.5">
                      <Button size="sm" variant="ghost" icon={<Pencil className="size-4" />} onClick={() => setEdit({ profile: p })} aria-label={t("common.edit")} title={t("common.edit")} />
                      <Button size="sm" variant="ghost" icon={<Copy className="size-4" />} onClick={() => setEdit({ profile: p, copy: true })} aria-label={t("osd.profiles.duplicate")} title={t("osd.profiles.duplicate")} />
                      <Button size="sm" variant="ghost" icon={<Trash2 className="size-4" />} onClick={() => remove(p)} aria-label={t("common.delete")} title={t("common.delete")} />
                    </div>
                  )}
                </div>
                {p.description && <p className="px-5 pt-2 text-sm text-muted">{p.description}</p>}
                <dl className="mt-auto grid grid-cols-2 gap-x-4 gap-y-2 px-5 pt-4 pb-4 text-xs">
                  <Info label={t("osd.fields.group")} value={p.groupName || "–"} />
                  <Info label={t("osd.profiles.join")} value={p.joinType === "domain" ? p.domain : `${t("osd.profiles.workgroup")} ${p.workgroup}`} />
                  <Info label={t("osd.fields.hostnameTemplate")} value={p.hostnameTemplate || t("osd.profiles.askName")} mono={!!p.hostnameTemplate} />
                  <Info label={t("osd.profiles.region")} value={`${p.uiLanguage} · ${p.timeZone}`} />
                </dl>
                <div className="flex flex-wrap gap-1.5 border-t border-line px-5 py-3">
                  {server && <Badge tone="primary">Windows Server</Badge>}
                  {p.autopilotHandover && <Badge tone="primary">{t("osd.profiles.handoverBadge")}</Badge>}
                  {p.inWizard ? <Badge tone="success">{t("osd.profiles.inWizard")}</Badge> : <Badge>{t("osd.profiles.notInWizard")}</Badge>}
                  <Badge>{p.adminPasswordMode === "random" ? t("osd.profiles.randomPw") : t("osd.profiles.fixedPw")}</Badge>
                  {p.driverIds.length > 0 && <Badge>{t("osd.registrations.driverCount", { count: p.driverIds.length })}</Badge>}
                  {p.serverFeatures.length > 0 && <Badge>{t("osd.profiles.featureCount", { count: p.serverFeatures.length })}</Badge>}
                  {p.hasProductKey && <Badge>{t("osd.profiles.productKey")}</Badge>}
                </div>
              </article>
            );
          })}
        </div>
      )}
      {edit && (
        <ProfileEditor
          profile={edit.profile}
          copy={!!edit.copy}
          sources={ready}
          drivers={drivers.filter((d) => d.usage === "os")}
          onClose={() => setEdit(null)}
          onSaved={(p) => {
            setEdit(null);
            setNotice(t("osd.profiles.saved", { name: p.name }));
            load();
          }}
        />
      )}
    </div>
  );
}

function Info({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <dt className="text-muted">{label}</dt>
      <dd className={`truncate ${mono ? "font-mono" : ""}`} title={value}>
        {value}
      </dd>
    </div>
  );
}

// ---- editor ----

const uiLanguages = ["en-US", "en-GB", "nl-NL", "de-DE", "fr-FR", "es-ES", "it-IT", "pl-PL", "pt-PT", "sv-SE", "da-DK", "nb-NO", "fi-FI"];
const userLocales = ["nl-NL", "nl-BE", "en-US", "en-GB", "de-DE", "fr-FR", "fr-BE", "es-ES", "it-IT"];
const keyboards: { value: string; key: string }[] = [
  { value: "0409:00020409", key: "usIntl" },
  { value: "0413:00020409", key: "dutchUsIntl" },
  { value: "0409:00000409", key: "us" },
  { value: "0813:0000080c", key: "belgian" },
  { value: "0407:00000407", key: "german" },
  { value: "040c:0000040c", key: "french" },
  { value: "0809:00000809", key: "uk" },
];
export const timeZones = [
  "W. Europe Standard Time",
  "Romance Standard Time",
  "Central Europe Standard Time",
  "Central European Standard Time",
  "GMT Standard Time",
  "UTC",
  "E. Europe Standard Time",
  "FLE Standard Time",
  "GTB Standard Time",
  "Eastern Standard Time",
  "Central Standard Time",
  "Mountain Standard Time",
  "Pacific Standard Time",
  "AUS Eastern Standard Time",
  "Tokyo Standard Time",
  "China Standard Time",
  "India Standard Time",
  "Singapore Standard Time",
];
const serverFeatureSuggestions = [
  "AD-Domain-Services",
  "DNS",
  "DHCP",
  "FS-FileServer",
  "FS-DFS-Namespace",
  "FS-DFS-Replication",
  "Web-Server",
  "Print-Server",
  "Hyper-V",
  "Failover-Clustering",
  "RSAT-AD-Tools",
  "RSAT-DNS-Server",
  "Windows-Server-Backup",
  "NET-Framework-45-Core",
  "RDS-RD-Server",
  "UpdateServices",
];

type Secret = { mode: "keep" } | { mode: "set"; value: string } | { mode: "clear" };
const secretValue = (s: Secret): string | null => (s.mode === "keep" ? null : s.mode === "clear" ? "" : s.value.trim() ? s.value : null);

function blank(src: OSDSource | undefined): Omit<OSDProfileReq, "domainPassword" | "adminPassword" | "productKey"> {
  const ed = src?.editions[0];
  return {
    name: "",
    description: "",
    sourceId: src?.id ?? 0,
    imageIndex: ed?.index ?? 0,
    groupId: null,
    hostnameTemplate: "PC-{serial}",
    uiLanguage: "en-US",
    userLocale: "nl-NL",
    inputLocale: "0409:00020409",
    timeZone: "W. Europe Standard Time",
    joinType: "workgroup",
    workgroup: "WORKGROUP",
    domain: "",
    domainOu: "",
    domainUser: "",
    adminUser: "fwadmin",
    adminPasswordMode: "random",
    organization: "",
    driverIds: [],
    inWizard: true,
    serverFeatures: [],
    autopilotHandover: false,
  };
}

/** Fills a hostname template with sample values, like osdeploy.ExpandHostname. */
function previewHostname(tmpl: string): string {
  if (!tmpl.trim()) return "";
  let v = tmpl.replaceAll("{serial}", "5CG1234XYZ").replaceAll("{mac}", "A1B2C3").replaceAll("{model}", "EliteBook").replaceAll("{rand}", "K7PQ");
  v = v.replace(/[^A-Za-z0-9-]/g, "").replace(/^-+|-+$/g, "").toUpperCase();
  if (v.length > 15) v = v.slice(0, 15).replace(/-+$/, "");
  return v;
}

function ProfileEditor({ profile, copy, sources, drivers, onClose, onSaved }: { profile: OSDProfile | null; copy: boolean; sources: OSDSource[]; drivers: OSDDriver[]; onClose: () => void; onSaved: (p: OSDProfile) => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const groups = useGroups();
  const editing = profile && !copy ? profile : null;
  const [f, setF] = useState(() => {
    if (!profile) return blank(sources[0]);
    const { id: _id, sourceName: _s, editionName: _e, groupName: _g, hasDomainPassword: _d, hasAdminPassword: _a, hasProductKey: _k, createdAt: _c, updatedAt: _u, ...rest } = profile;
    return copy ? { ...rest, name: t("osd.profiles.copyName", { name: profile.name }) } : rest;
  });
  const [domainPw, setDomainPw] = useState<Secret>({ mode: "keep" });
  const [adminPw, setAdminPw] = useState<Secret>({ mode: "keep" });
  const [productKey, setProductKey] = useState<Secret>({ mode: "keep" });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));

  const source = sources.find((s) => s.id === f.sourceId);
  const edition = source?.editions.find((e) => e.index === f.imageIndex);
  const server = edition ? isServerEdition(edition) : false;
  const preview = previewHostname(f.hostnameTemplate);
  // A copied profile has no stored secrets of its own.
  const stored = {
    domain: !!editing?.hasDomainPassword,
    admin: !!editing?.hasAdminPassword,
    key: !!editing?.hasProductKey,
  };
  const handover = !!f.autopilotHandover;
  const needDomainPw = !handover && f.joinType === "domain" && !stored.domain && !secretValue(domainPw);
  const needAdminPwRaw = f.adminPasswordMode === "fixed" && !stored.admin && !secretValue(adminPw);
  const needAdminPw = !handover && needAdminPwRaw;
  const valid = f.name.trim() && f.sourceId && edition && !needDomainPw && !needAdminPw && (handover || f.joinType === "workgroup" || (f.domain.trim() && f.domainUser.trim()));

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    const body: OSDProfileReq = {
      ...f,
      // Autopilot joins the PC to Entra in OOBE: a domain join is refused (400 invalid_join_type).
      joinType: handover ? "workgroup" : f.joinType,
      serverFeatures: server ? f.serverFeatures : [],
      domainPassword: !handover && f.joinType === "domain" ? secretValue(domainPw) : null,
      // No local account with the hand-over: keep the server's admin checks satisfied.
      adminPasswordMode: handover && needAdminPwRaw ? "random" : f.adminPasswordMode,
      adminPassword: f.adminPasswordMode === "fixed" ? secretValue(adminPw) : null,
      productKey: secretValue(productKey),
    };
    (editing ? put<OSDProfile>(`/osdeploy/profiles/${editing.id}`, body) : post<OSDProfile>("/osdeploy/profiles", body))
      .then(onSaved)
      .catch((err) => setError(errorText(err)))
      .finally(() => setBusy(false));
  };

  const langs = useMemo(() => (edition?.languages ?? "").split(/[,\s]+/).filter(Boolean), [edition]);

  return (
    <Modal
      open
      wide
      onClose={onClose}
      title={editing ? t("osd.profiles.editTitle", { name: editing.name }) : t("osd.profiles.add")}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="osd-profile" loading={busy} disabled={!valid}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id="osd-profile" onSubmit={submit} className="space-y-6">
        {error && <Alert tone="danger">{error}</Alert>}

        <Section icon={<Layers className="size-4" />} title={t("osd.profiles.sections.general")}>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("osd.fields.name")}>{(id) => <Input id={id} value={f.name} onChange={(e) => set({ name: e.target.value })} required autoFocus maxLength={120} />}</Field>
            <Field label={t("osd.fields.group")} hint={t("osd.profiles.groupHint")}>
              {(id) => (
                <Select id={id} value={f.groupId ?? ""} onChange={(e) => set({ groupId: e.target.value ? Number(e.target.value) : null })}>
                  <option value="">{t("osd.fields.noGroup")}</option>
                  {(groups ?? []).filter((g) => !g.dynamic).map((g) => (
                    <option key={g.id} value={g.id}>
                      {g.name}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            <Field label={t("osd.fields.description")} className="sm:col-span-2">
              {(id) => <Input id={id} value={f.description} onChange={(e) => set({ description: e.target.value })} maxLength={1000} />}
            </Field>
          </div>
          <Switch checked={f.inWizard} onChange={(v) => set({ inWizard: v })} label={t("osd.profiles.inWizardLabel")} description={t("osd.profiles.inWizardHint")} />
        </Section>

        <Section icon={<Server className="size-4" />} title={t("osd.profiles.sections.windows")}>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("osd.fields.source")}>
              {(id) => (
                <Select
                  id={id}
                  value={f.sourceId}
                  onChange={(e) => {
                    const s = sources.find((x) => x.id === Number(e.target.value));
                    set({ sourceId: Number(e.target.value), imageIndex: s?.editions[0]?.index ?? 0 });
                  }}
                >
                  {sources.map((s) => (
                    <option key={s.id} value={s.id}>
                      {s.name}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            <Field label={t("osd.fields.edition")}>
              {(id) => (
                <Select id={id} value={f.imageIndex} onChange={(e) => set({ imageIndex: Number(e.target.value) })}>
                  {(source?.editions ?? []).map((e) => (
                    <option key={e.index} value={e.index}>
                      {e.name} · {e.build}
                      {isServerEdition(e) ? ` · ${t("osd.profiles.serverMark")}` : ""}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          </div>
          {edition && (
            <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted">
              {server && <Badge tone="primary">Windows Server</Badge>}
              <Badge>{edition.edition}</Badge>
              <Badge>{edition.arch}</Badge>
              <Badge>build {edition.build}</Badge>
              {edition.languages && <Badge>{edition.languages}</Badge>}
            </div>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("osd.fields.organization")}>{(id) => <Input id={id} value={f.organization} onChange={(e) => set({ organization: e.target.value })} maxLength={120} />}</Field>
            <Field label={t("osd.fields.productKey")} hint={t("osd.profiles.productKeyHint")}>
              {(id) => <SecretInput id={id} state={productKey} onChange={setProductKey} stored={stored.key} placeholder="XXXXX-XXXXX-XXXXX-XXXXX-XXXXX" mono />}
            </Field>
          </div>
        </Section>

        <Section icon={<Building2 className="size-4" />} title={t("osd.profiles.sections.region")}>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              label={t("osd.fields.hostnameTemplate")}
              className="sm:col-span-2"
              hint={
                <>
                  {t("osd.profiles.templateHint")}{" "}
                  {preview && (
                    <span>
                      {t("osd.profiles.templateExample")} <span className="font-mono text-fg">{preview}</span>
                    </span>
                  )}
                </>
              }
            >
              {(id) => <Input id={id} value={f.hostnameTemplate} onChange={(e) => set({ hostnameTemplate: e.target.value })} className="font-mono" placeholder="PC-{serial}" maxLength={60} />}
            </Field>
            <Field label={t("osd.fields.uiLanguage")} hint={langs.length ? t("osd.profiles.imageLanguages", { list: langs.join(", ") }) : undefined}>
              {(id) => (
                <>
                  <Input id={id} list={`${id}-l`} value={f.uiLanguage} onChange={(e) => set({ uiLanguage: e.target.value })} className="font-mono" />
                  <datalist id={`${id}-l`}>
                    {[...new Set([...langs, ...uiLanguages])].map((l) => (
                      <option key={l} value={l} />
                    ))}
                  </datalist>
                </>
              )}
            </Field>
            <Field label={t("osd.fields.userLocale")} hint={t("osd.profiles.userLocaleHint")}>
              {(id) => (
                <>
                  <Input id={id} list={`${id}-l`} value={f.userLocale} onChange={(e) => set({ userLocale: e.target.value })} className="font-mono" />
                  <datalist id={`${id}-l`}>
                    {userLocales.map((l) => (
                      <option key={l} value={l} />
                    ))}
                  </datalist>
                </>
              )}
            </Field>
            <Field label={t("osd.fields.keyboard")}>
              {(id) => (
                <>
                  <Input id={id} list={`${id}-l`} value={f.inputLocale} onChange={(e) => set({ inputLocale: e.target.value })} className="font-mono" />
                  <datalist id={`${id}-l`}>
                    {keyboards.map((k) => (
                      <option key={k.value} value={k.value} label={t(`osd.keyboards.${k.key}`)} />
                    ))}
                  </datalist>
                </>
              )}
            </Field>
            <Field label={t("osd.fields.timeZone")}>
              {(id) => (
                <>
                  <Input id={id} list={`${id}-l`} value={f.timeZone} onChange={(e) => set({ timeZone: e.target.value })} />
                  <datalist id={`${id}-l`}>
                    {timeZones.map((z) => (
                      <option key={z} value={z} />
                    ))}
                  </datalist>
                </>
              )}
            </Field>
          </div>
          {keyboards.some((k) => k.value === f.inputLocale) && (
            <p className="-mt-2 text-xs text-muted">{t(`osd.keyboards.${keyboards.find((k) => k.value === f.inputLocale)!.key}`)}</p>
          )}
        </Section>

        <Section icon={<Users2 className="size-4" />} title={t("osd.profiles.sections.join")}>
          <Switch checked={handover} onChange={(v) => set({ autopilotHandover: v })} label={t("osd.profiles.handover")} description={t("osd.profiles.handoverHint")} />
          {handover ? (
            <div className="flex gap-3 rounded-md border border-line bg-surface-muted/50 p-3.5 text-sm">
              <Plane className="mt-0.5 size-4 shrink-0 text-info" aria-hidden />
              <ul className="list-disc space-y-1 pl-4 text-xs text-muted marker:text-line">
                {(["oobe", "account", "agent", "join"] as const).map((k) => (
                  <li key={k}>{t(`osd.profiles.handoverWhat.${k}`)}</li>
                ))}
              </ul>
            </div>
          ) : (
            <>
              <Segmented<OSDJoinType>
                label={t("osd.profiles.join")}
                value={f.joinType}
                onChange={(v) => set({ joinType: v })}
                options={[
                  { value: "workgroup", label: t("osd.profiles.workgroup") },
                  { value: "domain", label: t("osd.profiles.domain") },
                ]}
              />
              {f.joinType === "workgroup" ? (
                <Field label={t("osd.fields.workgroup")}>{(id) => <Input id={id} value={f.workgroup} onChange={(e) => set({ workgroup: e.target.value })} className="font-mono" />}</Field>
              ) : (
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label={t("osd.fields.domain")}>{(id) => <Input id={id} value={f.domain} onChange={(e) => set({ domain: e.target.value })} placeholder="corp.example.com" className="font-mono" required />}</Field>
                  <Field label={t("osd.fields.domainOu")} hint={t("osd.profiles.ouHint")}>
                    {(id) => <Input id={id} value={f.domainOu} onChange={(e) => set({ domainOu: e.target.value })} placeholder="OU=Workstations,DC=corp,DC=example,DC=com" className="font-mono text-xs" />}
                  </Field>
                  <Field label={t("osd.fields.domainUser")} hint={t("osd.profiles.joinAccountHint")}>
                    {(id) => <Input id={id} value={f.domainUser} onChange={(e) => set({ domainUser: e.target.value })} placeholder="CORP\\svc-join" className="font-mono" autoComplete="off" required />}
                  </Field>
                  <Field label={t("osd.fields.domainPassword")} hint={needDomainPw ? <span className="text-danger">{t("osd.profiles.passwordRequired")}</span> : undefined}>
                    {(id) => <SecretInput id={id} state={domainPw} onChange={setDomainPw} stored={stored.domain} password />}
                  </Field>
                </div>
              )}
            </>
          )}
        </Section>

        <Section icon={<KeyRound className="size-4" />} title={t("osd.profiles.sections.admin")}>
          {handover ? (
            <p className="text-xs text-muted">{t("osd.profiles.handoverNoAdmin")}</p>
          ) : (
            <>
              <Field label={t("osd.fields.adminUser")} hint={t("osd.profiles.adminUserHint")}>
                {(id) => <Input id={id} value={f.adminUser} onChange={(e) => set({ adminUser: e.target.value })} className="font-mono sm:max-w-xs" autoComplete="off" />}
              </Field>
              <div className="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-label={t("osd.profiles.passwordMode")}>
                {(["random", "fixed"] as OSDPasswordMode[]).map((m) => (
                  <label
                    key={m}
                    className={`flex cursor-pointer gap-3 rounded-md border p-3 transition-colors focus-within:ring-2 focus-within:ring-primary ${f.adminPasswordMode === m ? "border-primary bg-primary/5" : "border-line hover:bg-surface-muted"}`}
                  >
                    <input type="radio" name="pwmode" className="mt-0.5 size-4 accent-primary" checked={f.adminPasswordMode === m} onChange={() => set({ adminPasswordMode: m })} />
                    <span>
                      <span className="flex items-center gap-2 text-sm font-medium">
                        {t(`osd.profiles.pw.${m}`)}
                        {m === "random" && <Badge tone="success">{t("osd.profiles.recommended")}</Badge>}
                      </span>
                      <span className="mt-0.5 block text-xs text-muted">{t(`osd.profiles.pw.${m}Hint`)}</span>
                    </span>
                  </label>
                ))}
              </div>
              {f.adminPasswordMode === "fixed" && (
                <Field label={t("osd.fields.adminPassword")} hint={needAdminPw ? <span className="text-danger">{t("osd.profiles.passwordRequired")}</span> : undefined}>
                  {(id) => <SecretInput id={id} state={adminPw} onChange={setAdminPw} stored={stored.admin} password noClear />}
                </Field>
              )}
            </>
          )}
        </Section>

        <Section icon={<ShieldCheck className="size-4" />} title={t("osd.profiles.sections.drivers")}>
          <p className="text-xs text-muted">{t("osd.profiles.driversHint")}</p>
          <DriverPicker drivers={drivers} value={f.driverIds} onChange={(v) => set({ driverIds: v })} empty={t("osd.drivers.noneOs")} />
        </Section>

        {server && (
          <Section icon={<Wand2 className="size-4" />} title={t("osd.profiles.sections.server")}>
            <Field label={t("osd.fields.serverFeatures")} hint={t("osd.profiles.serverFeaturesHint")}>
              {(id) => <TagInput id={id} value={f.serverFeatures} onChange={(v) => set({ serverFeatures: v })} placeholder="AD-Domain-Services, DNS, Web-Server" suggestions={serverFeatureSuggestions} />}
            </Field>
            <Alert tone="info">{t("osd.profiles.serverModuleNote")}</Alert>
          </Section>
        )}
      </form>
    </Modal>
  );
}

function Section({ icon, title, children }: { icon: ReactNode; title: string; children: ReactNode }) {
  return (
    <fieldset className="space-y-4">
      <legend className="mb-3 flex w-full items-center gap-2 border-b border-line pb-2 text-sm font-semibold">
        <span className="text-primary">{icon}</span>
        {title}
      </legend>
      {children}
    </fieldset>
  );
}

function Segmented<T extends string>({ label, value, onChange, options }: { label: string; value: T; onChange: (v: T) => void; options: { value: T; label: string }[] }) {
  return (
    <div className="inline-flex rounded-md border border-line p-0.5" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={`h-8 rounded-sm px-4 text-sm font-medium outline-none focus-visible:ring-2 focus-visible:ring-primary ${value === o.value ? "bg-primary text-primary-contrast" : "text-muted hover:text-fg"}`}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** A write-only secret: empty keeps the stored value; "Remove" clears it. */
function SecretInput({ id, state, onChange, stored, placeholder, password, mono, noClear }: { id: string; state: Secret; onChange: (s: Secret) => void; stored: boolean; placeholder?: string; password?: boolean; mono?: boolean; noClear?: boolean }) {
  const { t } = useTranslation();
  const hintId = useId();
  if (state.mode === "clear") {
    return (
      <div className="flex h-9 items-center justify-between gap-2 rounded-md border border-dashed border-warning/60 px-3 text-sm">
        <span id={id} className="text-warning">
          {t("osd.secret.willRemove")}
        </span>
        <button type="button" onClick={() => onChange({ mode: "keep" })} className="text-xs font-medium text-primary hover:underline">
          {t("osd.secret.undo")}
        </button>
      </div>
    );
  }
  return (
    <div className="flex gap-2">
      <Input
        id={id}
        type={password ? "password" : "text"}
        autoComplete="new-password"
        value={state.mode === "set" ? state.value : ""}
        onChange={(e) => onChange(e.target.value ? { mode: "set", value: e.target.value } : { mode: "keep" })}
        placeholder={stored ? t("osd.secret.unchanged") : placeholder}
        className={mono ? "font-mono" : ""}
        aria-describedby={stored ? hintId : undefined}
      />
      {stored && <span id={hintId} className="sr-only">{t("common.secretKept")}</span>}
      {stored && !noClear && (
        <Button variant="ghost" size="md" onClick={() => onChange({ mode: "clear" })}>
          {t("osd.secret.remove")}
        </Button>
      )}
    </div>
  );
}
