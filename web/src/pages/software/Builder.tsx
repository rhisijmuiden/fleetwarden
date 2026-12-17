import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { useTranslation } from "react-i18next";
import {
  AppWindow,
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Check,
  ChevronLeft,
  ChevronRight,
  Cpu,
  FileCode,
  FileUp,
  Globe,
  Link2,
  ListChecks,
  Package,
  Plus,
  Save,
  ScanSearch,
  Sparkles,
  Store,
  Terminal,
  Trash2,
  Workflow,
  X,
} from "lucide-react";
import { get, post, put, type DetectOp, type DetectRule, type DetectRuleType, type InstallerKind, type PackageSource, type PackagesView, type SoftwarePackage, type SoftwareTemplate } from "../../api";
import { useAuth } from "../../auth";
import { useModules } from "../../modules";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select, Spinner, Switch, useErrorText } from "../../components/ui";
import { UploadPart, WingetPart } from "./PackageForm";
import { TemplateGallery, packageCategories, useText } from "./Templates";
import { SourceBadge } from "./util";
import { OfficeStep, defaultOffice } from "./M365";

type Draft = Partial<SoftwarePackage> & { source: PackageSource };
type Step = "source" | "files" | "office" | "install" | "detect" | "requirements" | "links" | "selfservice";

const stepIcons: Record<Step, ReactNode> = {
  source: <Sparkles className="size-4" />,
  files: <FileUp className="size-4" />,
  office: <AppWindow className="size-4" />,
  install: <Terminal className="size-4" />,
  detect: <ScanSearch className="size-4" />,
  requirements: <Cpu className="size-4" />,
  links: <Workflow className="size-4" />,
  selfservice: <Store className="size-4" />,
};

const textarea =
  "w-full rounded-md border border-line bg-surface px-3 py-2 font-mono text-xs leading-relaxed text-fg outline-none placeholder:text-muted/70 focus-visible:ring-2 focus-visible:ring-primary";

const empty = (source: PackageSource): Draft => (source === "m365" ? emptyOffice() : emptyOf(source));

const emptyOffice = (): Draft => ({
  ...emptyOf("m365"),
  name: "Microsoft 365 Apps for enterprise",
  publisher: "Microsoft",
  category: "office",
  installerKind: "odt",
  anyHash: true,
  timeoutMinutes: 120,
  requirements: { minFreeMb: 10240 },
  office: { ...defaultOffice, products: [...defaultOffice.products], languages: [...defaultOffice.languages], excludeApps: [...defaultOffice.excludeApps] },
});

const emptyOf = (source: PackageSource): Draft => ({
  source,
  name: "",
  publisher: "",
  description: "",
  version: "",
  installArgs: "",
  detectName: "",
  productCode: "",
  anyHash: source === "url",
  timeoutMinutes: 60,
  installerKind: source === "apt" ? "apt" : source === "script" ? "script" : source === "url" ? "msi" : "",
  platform: source === "apt" ? "linux" : "windows",
  category: "",
  downloadUrl: "",
  installCommand: "",
  script: "",
  preScript: "",
  postScript: "",
  uninstallArgs: "",
  successCodes: [],
  rebootCodes: [],
  detectRules: [],
  requirements: {},
  dependencies: [],
  supersedes: [],
});

const codesText = (c?: number[]) => (c ?? []).join(", ");
const parseCodes = (v: string) =>
  v
    .split(/[\s,;]+/)
    .map((x) => Number(x))
    .filter((n) => Number.isInteger(n) && n !== 0);

const slug = (v: string) =>
  v
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 60) || "package";

// PackageBuilder makes or edits a package step by step: source (template,
// catalog, upload, download link, script, apt), files, install, detection,
// requirements, dependencies and replaced packages, self-service.
export function PackageBuilder() {
  const { t } = useTranslation();
  const { id } = useParams();
  const navigate = useNavigate();
  const errorText = useErrorText();
  const { can } = useAuth();
  const { on } = useModules();
  const editing = id !== undefined && id !== "new";
  const [view, setView] = useState<PackagesView | null>(null);
  const [draft, setDraft] = useState<Draft | null>(null);
  const [step, setStep] = useState<Step>(editing ? "install" : "source");
  const [template, setTemplate] = useState<SoftwareTemplate | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [offer, setOffer] = useState({ on: false, category: "", approval: false });

  useEffect(() => {
    get<PackagesView>("/software/packages")
      .then((v) => {
        setView(v);
        if (editing) {
          const p = v.packages.find((x) => String(x.id) === id);
          if (p) setDraft({ ...p });
          else setError(t("errors.not_found"));
        }
      })
      .catch((e) => setError(errorText(e)));
  }, [id]);

  const set = (p: Partial<Draft>) => setDraft((d) => (d ? { ...d, ...p } : d));
  const windows = (draft?.platform ?? "windows") === "windows";
  const steps: Step[] = useMemo(() => {
    const all: Step[] = ["source", draft?.source === "m365" ? "office" : "files", "install"];
    if (draft?.source !== "apt" && draft?.source !== "m365") all.push("detect");
    if (windows) all.push("requirements");
    all.push("links");
    if (!editing && windows && on("selfservice") && can("selfservice.manage")) all.push("selfservice");
    return all;
  }, [draft?.source, windows, editing]);

  const ready =
    !!draft &&
    !!draft.name &&
    (draft.source !== "winget" || !!draft.wingetId) &&
    (draft.source !== "upload" || !!draft.fileSha256) &&
    (draft.source !== "apt" || !!draft.aptPackage) &&
    (draft.source !== "url" || !!draft.downloadUrl) &&
    (draft.source !== "script" || !!draft.script?.trim()) &&
    (draft.source !== "m365" || (draft.office?.products.length ?? 0) > 0) &&
    (draft.installerKind !== "zip" || !!draft.installCommand?.trim());

  const save = async () => {
    if (!draft) return;
    setBusy(true);
    setError(null);
    try {
      let saved: SoftwarePackage;
      if (editing) saved = await put<SoftwarePackage>(`/software/packages/${id}`, draft);
      else saved = await post<SoftwarePackage>("/software/packages", draft);
      if (offer.on && !editing) {
        await post("/selfservice/items", { packageId: saved.id, category: offer.category, approval: offer.approval, groupIds: [] });
      }
      navigate("/software", { state: { saved: saved.name } });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };
  const saveTemplate = async () => {
    if (!draft) return;
    setError(null);
    setNotice(null);
    try {
      const key = slug(draft.name || "package");
      await post("/software/templates", {
        key,
        name: draft.name,
        publisher: draft.publisher,
        category: draft.category,
        description: { en: draft.description, nl: draft.description },
        source: draft.source,
        wingetId: draft.wingetId,
        downloadUrl: draft.downloadUrl,
        fileName: draft.source === "url" ? draft.fileName : "",
        installerKind: draft.installerKind,
        installArgs: draft.installArgs,
        installCommand: draft.installCommand,
        script: draft.script,
        preScript: draft.preScript,
        postScript: draft.postScript,
        uninstallArgs: draft.uninstallArgs,
        detectName: draft.detectName,
        productCode: draft.productCode,
        successCodes: draft.successCodes,
        rebootCodes: draft.rebootCodes,
        detectRules: draft.detectRules,
        requirements: draft.requirements ?? {},
        timeoutMinutes: draft.timeoutMinutes,
        office: draft.source === "m365" ? draft.office : undefined,
      });
      setNotice(t("software.builder.templateSaved", { name: draft.name }));
    } catch (e) {
      setError(errorText(e));
    }
  };

  if (!view) return error ? <Alert tone="danger">{error}</Alert> : <Spinner />;
  const at = steps.indexOf(step);
  const go = (d: number) => setStep(steps[Math.min(Math.max(at + d, 0), steps.length - 1)]);
  const startWith = (d: Draft, tpl?: SoftwareTemplate) => {
    setDraft(d);
    setTemplate(tpl ?? null);
    setStep(d.source === "m365" ? "office" : d.source === "upload" || d.source === "winget" || !tpl ? "files" : "install");
  };

  return (
    <div className="mx-auto w-full max-w-[160rem]">
      <Link to="/software" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-fg">
        <ArrowLeft className="size-4" />
        {t("software.builder.back")}
      </Link>
      <PageHeader
        title={editing ? t("software.builder.editTitle", { name: draft?.name ?? "" }) : t("software.builder.title")}
        description={t("software.builder.subtitle")}
        actions={draft && <SourceBadge source={draft.source} />}
      />
      <div className="grid gap-6 lg:grid-cols-[220px_1fr]">
        <nav aria-label={t("software.builder.steps")} className="h-fit">
          <ol className="relative space-y-1">
            {steps.map((s, i) => {
              const active = s === step;
              const done = i < at;
              const locked = !draft && s !== "source";
              return (
                <li key={s}>
                  <button
                    type="button"
                    disabled={locked || (editing && s === "source")}
                    onClick={() => setStep(s)}
                    className={`flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left text-sm transition-colors disabled:cursor-not-allowed disabled:opacity-40 ${active ? "bg-primary/10 font-medium text-primary" : "text-muted hover:bg-surface-muted hover:text-fg"}`}
                  >
                    <span
                      className={`grid size-7 shrink-0 place-items-center rounded-full border ${active ? "border-primary bg-primary text-white" : done ? "border-success/40 bg-success/10 text-success" : "border-line bg-surface"}`}
                    >
                      {done ? <Check className="size-3.5" /> : stepIcons[s]}
                    </span>
                    {t(`software.builder.step.${s}`)}
                  </button>
                </li>
              );
            })}
          </ol>
        </nav>

        <div className="min-w-0 space-y-4">
          {error && <Alert tone="danger">{error}</Alert>}
          {notice && <Alert tone="success">{notice}</Alert>}
          {template?.notes && step !== "source" && (
            <Alert tone="info" title={template.name}>
              <TemplateNote tpl={template} />
            </Alert>
          )}
          <Card title={t(`software.builder.step.${step}`)} description={t(`software.builder.stepHint.${step}`)}>
            {step === "source" && <SourceStep editing={editing} draft={draft} onPick={(s) => startWith(empty(s))} onTemplate={(p, tpl) => startWith({ ...empty(p.source), ...p }, tpl)} />}
            {draft && step === "files" && <FilesStep draft={draft} set={set} view={view} editing={editing} />}
            {draft && step === "office" && draft.office && <OfficeStep office={draft.office} onChange={(office) => set({ office })} />}
            {draft && step === "install" && <InstallStep draft={draft} set={set} view={view} />}
            {draft && step === "detect" && <DetectStep draft={draft} set={set} />}
            {draft && step === "requirements" && <RequirementsStep draft={draft} set={set} />}
            {draft && step === "links" && <LinksStep draft={draft} set={set} view={view} />}
            {draft && step === "selfservice" && (
              <div className="space-y-4">
                <Switch checked={offer.on} onChange={(v) => setOffer({ ...offer, on: v })} label={t("software.builder.offer")} description={t("software.builder.offerHint")} />
                {offer.on && (
                  <div className="grid gap-4 md:grid-cols-2">
                    <Field label={t("software.builder.offerCategory")}>{(fid) => <Input id={fid} value={offer.category} onChange={(e) => setOffer({ ...offer, category: e.target.value })} />}</Field>
                    <div className="pt-6">
                      <Switch checked={offer.approval} onChange={(v) => setOffer({ ...offer, approval: v })} label={t("software.builder.offerApproval")} />
                    </div>
                  </div>
                )}
              </div>
            )}
          </Card>
          {draft && (
            <div className="sticky -bottom-8 z-10 flex flex-wrap items-center gap-2 border-t border-line bg-bg/90 pt-3 pb-11 backdrop-blur">
              <Button variant="secondary" icon={<ChevronLeft className="size-4" />} disabled={at <= (editing ? 1 : 0)} onClick={() => go(-1)}>
                {t("software.builder.prev")}
              </Button>
              {at < steps.length - 1 && (
                <Button variant="secondary" onClick={() => go(1)}>
                  {t("software.builder.next")}
                  <ChevronRight className="size-4" />
                </Button>
              )}
              <div className="ml-auto flex gap-2">
                {windows && draft.source !== "upload" && (
                  <Button variant="ghost" icon={<Sparkles className="size-4" />} disabled={!draft.name} onClick={saveTemplate}>
                    {t("software.builder.saveTemplate")}
                  </Button>
                )}
                <Button icon={<Save className="size-4" />} loading={busy} disabled={!ready} onClick={save}>
                  {editing ? t("common.save") : t("software.builder.create")}
                </Button>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

function TemplateNote({ tpl }: { tpl: SoftwareTemplate }) {
  const text = useText();
  return <>{text(tpl.notes)}</>;
}

function SourceStep({
  editing,
  draft,
  onPick,
  onTemplate,
}: {
  editing: boolean;
  draft: Draft | null;
  onPick: (s: PackageSource) => void;
  onTemplate: (p: SoftwarePackage, tpl: SoftwareTemplate) => void;
}) {
  const { t } = useTranslation();
  const [gallery, setGallery] = useState(false);
  if (editing && draft) return <SourceBadge source={draft.source} />;
  if (gallery)
    return (
      <div className="space-y-3">
        <Button variant="ghost" size="sm" icon={<ArrowLeft className="size-4" />} onClick={() => setGallery(false)}>
          {t("software.builder.otherSource")}
        </Button>
        <TemplateGallery onUse={onTemplate} />
      </div>
    );
  const options: { s: PackageSource | "template"; icon: ReactNode }[] = [
    { s: "template", icon: <Sparkles className="size-5" /> },
    { s: "winget", icon: <Globe className="size-5" /> },
    { s: "upload", icon: <FileUp className="size-5" /> },
    { s: "m365", icon: <AppWindow className="size-5" /> },
    { s: "url", icon: <Link2 className="size-5" /> },
    { s: "script", icon: <FileCode className="size-5" /> },
    { s: "apt", icon: <Terminal className="size-5" /> },
  ];
  return (
    <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
      {options.map((o) => (
        <button
          key={o.s}
          type="button"
          onClick={() => (o.s === "template" ? setGallery(true) : onPick(o.s))}
          className={`group flex flex-col items-start gap-2 rounded-xl border p-4 text-left transition-all hover:-translate-y-0.5 hover:border-primary hover:shadow-sm focus-visible:ring-2 focus-visible:ring-primary focus-visible:outline-none ${o.s === "template" ? "border-primary/40 bg-gradient-to-br from-primary/10 via-surface to-surface" : "border-line bg-surface"}`}
        >
          <span className="rounded-lg bg-primary/10 p-2 text-primary">{o.icon}</span>
          <span className="flex items-center gap-2 font-medium">
            {t(`software.form.source.${o.s}`)}
            {o.s === "template" && <Badge tone="primary">{t("software.builder.recommended")}</Badge>}
          </span>
          <span className="text-sm text-muted">{t(`software.form.source.${o.s}Hint`)}</span>
        </button>
      ))}
    </div>
  );
}

const urlKinds: InstallerKind[] = ["msi", "exe", "inno", "nullsoft", "burn", "zip"];

function FilesStep({ draft, set, view, editing }: { draft: Draft; set: (p: Partial<Draft>) => void; view: PackagesView; editing: boolean }) {
  const { t } = useTranslation();
  switch (draft.source) {
    case "winget":
      return <WingetPart draft={draft} set={set} catalogEmpty={view.catalog.packages === 0} editing={editing} />;
    case "upload":
      return <UploadPart draft={draft} set={set} view={view} />;
    case "url":
      return (
        <div className="space-y-4">
          <Field label={t("software.builder.downloadUrl")} hint={t("software.builder.downloadUrlHint")}>
            {(id) => <Input id={id} value={draft.downloadUrl ?? ""} onChange={(e) => set({ downloadUrl: e.target.value.trim() })} placeholder="https://" className="font-mono" />}
          </Field>
          <div className="grid gap-4 md:grid-cols-2">
            <Field label={t("software.form.kind")} hint={t(`software.kinds.${draft.installerKind || "msi"}Hint`)}>
              {(id) => (
                <Select id={id} value={draft.installerKind || "msi"} onChange={(e) => set({ installerKind: e.target.value as InstallerKind })}>
                  {urlKinds.map((k) => (
                    <option key={k} value={k}>
                      {t(`software.kinds.${k}`)}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
            <Field label={t("software.builder.fileName")} hint={t("software.builder.fileNameHint")}>
              {(id) => <Input id={id} value={draft.fileName ?? ""} onChange={(e) => set({ fileName: e.target.value })} placeholder="setup.exe" className="font-mono" />}
            </Field>
          </div>
          <Alert tone="info">{t("software.builder.urlNote")}</Alert>
        </div>
      );
    case "script":
      return (
        <Field label={t("software.builder.script")} hint={t("software.builder.scriptHint")}>
          {(id) => <textarea id={id} rows={16} spellCheck={false} value={draft.script ?? ""} onChange={(e) => set({ script: e.target.value })} className={textarea} placeholder={"# PowerShell\n"} />}
        </Field>
      );
    case "apt":
      return (
        <Field label={t("software.form.aptPackage")} hint={t("software.form.aptPackageHint")}>
          {(id) => (
            <Input
              id={id}
              value={draft.aptPackage ?? ""}
              onChange={(e) => set({ aptPackage: e.target.value.trim().toLowerCase(), name: draft.name || e.target.value.trim() })}
              placeholder="htop"
              className="font-mono"
            />
          )}
        </Field>
      );
  }
  return null;
}

function InstallStep({ draft, set, view }: { draft: Draft; set: (p: Partial<Draft>) => void; view: PackagesView }) {
  const { t } = useTranslation();
  const kinds = (view.kinds[draft.platform ?? "windows"] ?? []).filter((k) => k !== "apt" && k !== "script" && k !== "odt") as InstallerKind[];
  const kind = draft.installerKind || "";
  const windows = draft.platform !== "linux";
  const defaultArgs = kind ? view.defaultArgs[kind] : "";
  const argsHint =
    draft.source === "winget"
      ? t("software.form.argsWinget")
      : kind === "msi"
        ? t("software.form.argsMsi")
        : kind === "deb" || draft.source === "apt"
          ? t("software.form.argsApt")
          : defaultArgs
            ? t("software.form.argsDefault", { args: defaultArgs })
            : t("software.form.argsRequired");
  return (
    <div className="space-y-5">
      <div className="grid gap-4 md:grid-cols-2">
        <Field label={t("software.form.name")}>{(id) => <Input id={id} value={draft.name ?? ""} onChange={(e) => set({ name: e.target.value })} />}</Field>
        <Field label={t("software.form.publisher")}>{(id) => <Input id={id} value={draft.publisher ?? ""} onChange={(e) => set({ publisher: e.target.value })} />}</Field>
        <Field label={t("software.builder.category")}>
          {(id) => (
            <Select id={id} value={draft.category ?? ""} onChange={(e) => set({ category: e.target.value })}>
              <option value="">–</option>
              {packageCategories.map((c) => (
                <option key={c} value={c}>
                  {t(`software.categories.${c}`)}
                </option>
              ))}
            </Select>
          )}
        </Field>
        {draft.source === "upload" && (
          <Field label={t("software.form.kind")} hint={t(`software.kinds.${kind || "exe"}Hint`)}>
            {(id) => (
              <Select id={id} value={kind} onChange={(e) => set({ installerKind: e.target.value as InstallerKind })}>
                {kinds.map((k) => (
                  <option key={k} value={k}>
                    {t(`software.kinds.${k}`)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        )}
        {draft.source !== "winget" && draft.source !== "script" && draft.source !== "m365" && (
          <Field label={t("software.form.fileVersion")} hint={t("software.form.fileVersionHint")}>
            {(id) => <Input id={id} value={draft.version ?? ""} onChange={(e) => set({ version: e.target.value })} placeholder="1.0.0" />}
          </Field>
        )}
      </div>
      <Field label={t("software.builder.description")}>
        {(id) => <textarea id={id} rows={2} value={draft.description ?? ""} onChange={(e) => set({ description: e.target.value })} className={textarea.replace("font-mono text-xs", "text-sm")} />}
      </Field>
      {draft.source === "m365" ? null : kind === "zip" ? (
        <Field label={t("software.builder.command")} hint={t("software.builder.commandHint")}>
          {(id) => <Input id={id} value={draft.installCommand ?? ""} onChange={(e) => set({ installCommand: e.target.value })} placeholder="setup.exe /S" className="font-mono" />}
        </Field>
      ) : (
        draft.source !== "script" && (
          <Field label={draft.source === "upload" && kind !== "msi" && kind !== "deb" ? t("software.form.silentArgs") : t("software.form.extraArgs")} hint={argsHint}>
            {(id) => <Input id={id} value={draft.installArgs ?? ""} onChange={(e) => set({ installArgs: e.target.value })} placeholder={defaultArgs || ""} className="font-mono" />}
          </Field>
        )
      )}
      {windows && (
        <div className="grid gap-4 md:grid-cols-2">
          <Field label={t("software.builder.preScript")} hint={t("software.builder.preScriptHint")}>
            {(id) => <textarea id={id} rows={5} spellCheck={false} value={draft.preScript ?? ""} onChange={(e) => set({ preScript: e.target.value })} className={textarea} />}
          </Field>
          <Field label={t("software.builder.postScript")} hint={t("software.builder.postScriptHint")}>
            {(id) => <textarea id={id} rows={5} spellCheck={false} value={draft.postScript ?? ""} onChange={(e) => set({ postScript: e.target.value })} className={textarea} />}
          </Field>
        </div>
      )}
      <div className="grid gap-4 md:grid-cols-3">
        {windows && draft.source !== "m365" && (
          <>
            <Field label={t("software.builder.successCodes")} hint={t("software.builder.successCodesHint")}>
              {(id) => <CodesInput id={id} value={draft.successCodes} onChange={(v) => set({ successCodes: v })} placeholder="1638" />}
            </Field>
            <Field label={t("software.builder.rebootCodes")} hint={t("software.builder.rebootCodesHint")}>
              {(id) => <CodesInput id={id} value={draft.rebootCodes} onChange={(v) => set({ rebootCodes: v })} placeholder="3011" />}
            </Field>
          </>
        )}
        <Field label={t("software.form.timeout")}>
          {(id) => <Input id={id} type="number" min={5} max={600} value={draft.timeoutMinutes ?? 60} onChange={(e) => set({ timeoutMinutes: Number(e.target.value) || 60 })} />}
        </Field>
      </div>
      {windows && draft.source !== "m365" && (
        <Field label={t("software.builder.uninstallArgs")} hint={t("software.builder.uninstallArgsHint")}>
          {(id) => <Input id={id} value={draft.uninstallArgs ?? ""} onChange={(e) => set({ uninstallArgs: e.target.value })} className="font-mono" />}
        </Field>
      )}
      {draft.source === "winget" && <Switch checked={!!draft.anyHash} onChange={(v) => set({ anyHash: v })} label={t("software.form.anyHash")} description={t("software.form.anyHashHint")} />}
    </div>
  );
}

function CodesInput({ id, value, onChange, placeholder }: { id: string; value?: number[]; onChange: (v: number[]) => void; placeholder: string }) {
  const [text, setText] = useState(codesText(value));
  return <Input id={id} value={text} placeholder={placeholder} className="font-mono" onChange={(e) => setText(e.target.value)} onBlur={() => onChange(parseCodes(text))} />;
}

const ruleTypes: DetectRuleType[] = ["program", "file", "registry", "msi", "script"];

function DetectStep({ draft, set }: { draft: Draft; set: (p: Partial<Draft>) => void }) {
  const { t } = useTranslation();
  const rules = draft.detectRules ?? [];
  const windows = draft.platform !== "linux";
  const setRule = (i: number, p: Partial<DetectRule>) => set({ detectRules: rules.map((r, j) => (j === i ? { ...r, ...p } : r)) });
  return (
    <div className="space-y-5">
      <div className={`grid gap-4 md:grid-cols-2 ${rules.length > 0 ? "opacity-50" : ""}`}>
        <Field label={t("software.form.detectName")} hint={t("software.form.detectNameHint")}>
          {(id) => <Input id={id} value={draft.detectName ?? ""} onChange={(e) => set({ detectName: e.target.value })} />}
        </Field>
        {windows && (
          <Field label={t("software.form.productCode")} hint={t("software.form.productCodeHint")}>
            {(id) => (
              <Input id={id} value={draft.productCode ?? ""} onChange={(e) => set({ productCode: e.target.value })} placeholder="{00000000-0000-0000-0000-000000000000}" className="font-mono" />
            )}
          </Field>
        )}
      </div>
      {windows && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-sm font-semibold">{t("software.builder.rules")}</h3>
              <p className="text-xs text-muted">{t("software.builder.rulesHint")}</p>
            </div>
            <Select
              aria-label={t("software.builder.addRule")}
              className="!w-52"
              value=""
              onChange={(e) => e.target.value && set({ detectRules: [...rules, { type: e.target.value as DetectRuleType, op: "" }] })}
            >
              <option value="">{t("software.builder.addRule")}</option>
              {ruleTypes.map((r) => (
                <option key={r} value={r}>
                  {t(`software.builder.rule.${r}`)}
                </option>
              ))}
            </Select>
          </div>
          {rules.length === 0 && <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("software.builder.noRules")}</p>}
          {rules.map((r, i) => (
            <div key={i} className="space-y-3 rounded-lg border border-line bg-surface-muted/30 p-3">
              <div className="flex items-center gap-2">
                {i > 0 && <Badge tone="primary">{t("software.builder.and")}</Badge>}
                <span className="text-sm font-medium">{t(`software.builder.rule.${r.type}`)}</span>
                <button
                  type="button"
                  onClick={() => set({ detectRules: rules.filter((_, j) => j !== i) })}
                  className="ml-auto rounded p-1 text-muted hover:bg-surface-muted hover:text-danger"
                  aria-label={t("common.delete")}
                >
                  <X className="size-4" />
                </button>
              </div>
              <RuleFields rule={r} set={(p) => setRule(i, p)} />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function RuleFields({ rule, set }: { rule: DetectRule; set: (p: Partial<DetectRule>) => void }) {
  const { t } = useTranslation();
  const op = (withExists: boolean, withHas = false) => (
    <Field label={t("software.builder.op")}>
      {(id) => (
        <Select id={id} value={rule.op ?? ""} onChange={(e) => set({ op: e.target.value as DetectOp })}>
          {withExists && <option value="">{t("software.builder.ops.exists")}</option>}
          <option value="ge">{t("software.builder.ops.ge")}</option>
          <option value="eq">{t("software.builder.ops.eq")}</option>
          {withHas && <option value="has">{t("software.builder.ops.has")}</option>}
        </Select>
      )}
    </Field>
  );
  const version = rule.op ? (
    <Field label={t("software.builder.version")}>{(id) => <Input id={id} value={rule.version ?? ""} onChange={(e) => set({ version: e.target.value })} className="font-mono" />}</Field>
  ) : null;
  switch (rule.type) {
    case "program":
      return (
        <div className="grid gap-3 md:grid-cols-3">
          <Field label={t("software.builder.programName")}>{(id) => <Input id={id} value={rule.name ?? ""} onChange={(e) => set({ name: e.target.value })} />}</Field>
          {op(true)}
          {version}
        </div>
      );
    case "file":
      return (
        <div className="grid gap-3 md:grid-cols-3">
          <Field label={t("software.builder.path")} className="md:col-span-3">
            {(id) => <Input id={id} value={rule.path ?? ""} onChange={(e) => set({ path: e.target.value })} placeholder="%ProgramFiles%\Vendor\app.exe" className="font-mono" />}
          </Field>
          {op(true)}
          {version}
        </div>
      );
    case "registry":
      return (
        <div className="grid gap-3 md:grid-cols-3">
          <Field label={t("software.builder.regKey")} className="md:col-span-3">
            {(id) => <Input id={id} value={rule.key ?? ""} onChange={(e) => set({ key: e.target.value })} placeholder="HKLM\SOFTWARE\Vendor\App" className="font-mono" />}
          </Field>
          <Field label={t("software.builder.regValue")}>{(id) => <Input id={id} value={rule.value ?? ""} onChange={(e) => set({ value: e.target.value })} className="font-mono" />}</Field>
          {op(true, true)}
          {rule.op ? (
            <Field label={t("software.builder.regData")}>{(id) => <Input id={id} value={rule.data ?? ""} onChange={(e) => set({ data: e.target.value })} className="font-mono" />}</Field>
          ) : null}
        </div>
      );
    case "msi":
      return (
        <div className="grid gap-3 md:grid-cols-3">
          <Field label={t("software.form.productCode")}>
            {(id) => <Input id={id} value={rule.productCode ?? ""} onChange={(e) => set({ productCode: e.target.value })} placeholder="{00000000-0000-…}" className="font-mono" />}
          </Field>
          {op(true)}
          {version}
        </div>
      );
    case "script":
      return (
        <Field label={t("software.builder.detectScript")} hint={t("software.builder.detectScriptHint")}>
          {(id) => <textarea id={id} rows={5} spellCheck={false} value={rule.script ?? ""} onChange={(e) => set({ script: e.target.value, op: "" })} className={textarea} />}
        </Field>
      );
  }
  return null;
}

const builds: { v: number; label: string }[] = [
  { v: 19045, label: "Windows 10 22H2 (19045)" },
  { v: 22621, label: "Windows 11 22H2 (22621)" },
  { v: 22631, label: "Windows 11 23H2 (22631)" },
  { v: 26100, label: "Windows 11 24H2 (26100)" },
  { v: 26200, label: "Windows 11 25H2 (26200)" },
];

function RequirementsStep({ draft, set }: { draft: Draft; set: (p: Partial<Draft>) => void }) {
  const { t } = useTranslation();
  const req = draft.requirements ?? {};
  const arch = req.arch ?? [];
  const toggle = (a: string) => set({ requirements: { ...req, arch: arch.includes(a) ? arch.filter((x) => x !== a) : [...arch, a] } });
  return (
    <div className="space-y-5">
      <div>
        <div className="mb-2 text-sm font-medium">{t("software.builder.arch")}</div>
        <div className="flex flex-wrap gap-2">
          {[
            ["amd64", "x64"],
            ["arm64", "ARM64"],
            ["386", "x86"],
          ].map(([k, label]) => (
            <button
              key={k}
              type="button"
              onClick={() => toggle(k)}
              className={`rounded-lg border px-4 py-2 text-sm font-medium transition-colors ${arch.includes(k) ? "border-primary bg-primary/10 text-primary" : "border-line text-muted hover:text-fg"}`}
            >
              {arch.includes(k) && <Check className="mr-1 inline size-3.5" />}
              {label}
            </button>
          ))}
        </div>
        <p className="mt-1.5 text-xs text-muted">{t("software.builder.archHint")}</p>
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        <Field label={t("software.builder.minBuild")} hint={t("software.builder.minBuildHint")}>
          {(id) => (
            <Select id={id} value={String(req.minOsBuild ?? 0)} onChange={(e) => set({ requirements: { ...req, minOsBuild: Number(e.target.value) } })}>
              <option value="0">{t("software.builder.anyBuild")}</option>
              {builds.map((b) => (
                <option key={b.v} value={b.v}>
                  {b.label}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <Field label={t("software.builder.minFree")} hint={t("software.builder.minFreeHint")}>
          {(id) => <Input id={id} type="number" min={0} value={req.minFreeMb ?? 0} onChange={(e) => set({ requirements: { ...req, minFreeMb: Math.max(0, Number(e.target.value) || 0) } })} />}
        </Field>
      </div>
    </div>
  );
}

function LinksStep({ draft, set, view }: { draft: Draft; set: (p: Partial<Draft>) => void; view: PackagesView }) {
  const { t } = useTranslation();
  const others = view.packages.filter((p) => p.id !== draft.id && p.platform === (draft.platform ?? "windows"));
  const name = (id: number) => others.find((p) => p.id === id)?.name ?? `#${id}`;
  const deps = draft.dependencies ?? [];
  const sup = draft.supersedes ?? [];
  const move = (i: number, d: number) => {
    const next = [...deps];
    [next[i], next[i + d]] = [next[i + d], next[i]];
    set({ dependencies: next });
  };
  const picker = (exclude: number[], onPick: (id: number) => void, label: string) => (
    <Select aria-label={label} className="!w-64" value="" onChange={(e) => e.target.value && onPick(Number(e.target.value))}>
      <option value="">{label}</option>
      {others
        .filter((p) => !exclude.includes(p.id))
        .map((p) => (
          <option key={p.id} value={p.id}>
            {p.name}
          </option>
        ))}
    </Select>
  );
  return (
    <div className="grid gap-6 xl:grid-cols-2">
      <section className="space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <h3 className="flex items-center gap-2 text-sm font-semibold">
              <ListChecks className="size-4 text-primary" />
              {t("software.builder.dependencies")}
            </h3>
            <p className="text-xs text-muted">{t("software.builder.dependenciesHint")}</p>
          </div>
          {picker([...deps, ...sup.map((s) => s.packageId)], (id) => set({ dependencies: [...deps, id] }), t("software.builder.addDependency"))}
        </div>
        {deps.length === 0 ? (
          <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("software.builder.noDependencies")}</p>
        ) : (
          <ol className="space-y-2">
            {deps.map((id, i) => (
              <li key={id} className="flex items-center gap-2 rounded-lg border border-line bg-surface px-3 py-2 text-sm">
                <span className="grid size-6 place-items-center rounded-full bg-primary/10 text-xs font-semibold text-primary">{i + 1}</span>
                <Package className="size-4 text-muted" />
                <span className="flex-1 truncate">{name(id)}</span>
                <button type="button" disabled={i === 0} onClick={() => move(i, -1)} className="rounded p-1 text-muted hover:text-fg disabled:opacity-30" aria-label={t("software.builder.up")}>
                  <ArrowUp className="size-4" />
                </button>
                <button
                  type="button"
                  disabled={i === deps.length - 1}
                  onClick={() => move(i, 1)}
                  className="rounded p-1 text-muted hover:text-fg disabled:opacity-30"
                  aria-label={t("software.builder.down")}
                >
                  <ArrowDown className="size-4" />
                </button>
                <button type="button" onClick={() => set({ dependencies: deps.filter((x) => x !== id) })} className="rounded p-1 text-muted hover:text-danger" aria-label={t("common.delete")}>
                  <Trash2 className="size-4" />
                </button>
              </li>
            ))}
          </ol>
        )}
      </section>
      <section className="space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <h3 className="flex items-center gap-2 text-sm font-semibold">
              <Plus className="size-4 rotate-45 text-primary" />
              {t("software.builder.supersedes")}
            </h3>
            <p className="text-xs text-muted">{t("software.builder.supersedesHint")}</p>
          </div>
          {picker([...deps, ...sup.map((s) => s.packageId)], (id) => set({ supersedes: [...sup, { packageId: id, uninstall: false }] }), t("software.builder.addSupersedes"))}
        </div>
        {sup.length === 0 ? (
          <p className="rounded-md border border-dashed border-line px-4 py-6 text-center text-sm text-muted">{t("software.builder.noSupersedes")}</p>
        ) : (
          <ul className="space-y-2">
            {sup.map((s) => (
              <li key={s.packageId} className="space-y-2 rounded-lg border border-line bg-surface px-3 py-2 text-sm">
                <div className="flex items-center gap-2">
                  <Package className="size-4 text-muted" />
                  <span className="flex-1 truncate">{name(s.packageId)}</span>
                  <button
                    type="button"
                    onClick={() => set({ supersedes: sup.filter((x) => x.packageId !== s.packageId) })}
                    className="rounded p-1 text-muted hover:text-danger"
                    aria-label={t("common.delete")}
                  >
                    <Trash2 className="size-4" />
                  </button>
                </div>
                <Switch
                  checked={s.uninstall}
                  onChange={(v) => set({ supersedes: sup.map((x) => (x.packageId === s.packageId ? { ...x, uninstall: v } : x)) })}
                  label={t("software.builder.uninstallFirst")}
                  description={t("software.builder.uninstallFirstHint")}
                />
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
