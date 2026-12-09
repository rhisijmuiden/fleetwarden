import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowDown, ArrowUp, Braces, ExternalLink, Folder, FolderPlus, Info, Link2, ListPlus, Plus, ShieldAlert, Trash2, X } from "lucide-react";
import { get, type ManagedBrowser, type BrowserPolicyLevel, type BrowserPolicyValue, type CatalogPolicy } from "../../api";
import { Badge, Button, Input, Modal, Select, Spinner } from "../../components/ui";
import { docsURL, linkPolicies } from "./quick";

// A sensible first value when a policy is switched on.
export function initialValue(p: CatalogPolicy): unknown {
  switch (p.type) {
    case "bool":
      return true;
    case "int":
      return p.min ?? 0;
    case "enum":
      return p.options?.[0]?.value ?? 0;
    case "string":
      return typeof p.example === "string" ? "" : "";
    case "list":
      return [""];
    case "json":
      return linkPolicies[p.name] ? [] : Array.isArray(p.example) ? [] : {};
  }
}

// Whether a value is ready to save (the server checks it too).
export function valueProblem(p: CatalogPolicy, v: unknown): string | null {
  switch (p.type) {
    case "string":
      return typeof v === "string" && v.trim() ? null : "empty";
    case "list":
      return Array.isArray(v) && v.some((x) => typeof x === "string" && x.trim()) ? null : "empty";
    case "int":
      if (typeof v !== "number" || !Number.isInteger(v)) return "number";
      if ((p.min !== undefined && v < p.min) || (p.max !== undefined && v > p.max)) return "range";
      return null;
    case "json":
      return typeof v === "string" ? "json" : null;
  }
  return null;
}

// ---- the row of one policy ----

export function PolicyRow({
  browser,
  policy,
  value,
  onChange,
  disabled,
  onInfo,
}: {
  browser: ManagedBrowser;
  policy: CatalogPolicy;
  value: BrowserPolicyValue | undefined;
  onChange: (v: BrowserPolicyValue | undefined) => void;
  disabled?: boolean;
  onInfo: (p: CatalogPolicy) => void;
}) {
  const { t } = useTranslation();
  const on = value !== undefined;
  const problem = on ? valueProblem(policy, value.value) : null;
  return (
    <div className={`rounded-lg border px-4 py-3 transition-colors ${on ? "border-primary/40 bg-primary/[0.03]" : "border-line"}`}>
      <div className="flex flex-wrap items-start gap-3">
        <label className={`mt-0.5 flex min-w-0 flex-1 items-start gap-3 ${disabled ? "" : "cursor-pointer"}`}>
          <input
            type="checkbox"
            className="mt-1 size-4 shrink-0 accent-primary"
            checked={on}
            disabled={disabled}
            onChange={(e) => onChange(e.target.checked ? { value: initialValue(policy), level: "mandatory" } : undefined)}
            aria-label={t("browsers.policy.configure", { name: policy.caption })}
          />
          <span className="min-w-0">
            <span className="block text-sm font-medium">{policy.caption}</span>
            <span className="mt-0.5 flex flex-wrap items-center gap-1.5">
              <code className="font-mono text-xs text-muted">{policy.name}</code>
              {policy.deprecated && <Badge tone="warning">{t("browsers.policy.deprecated")}</Badge>}
              {policy.domainOnly && (
                <span title={t(`browsers.policy.domainOnly.${browser}`)} className="inline-flex items-center gap-1 text-xs text-warning">
                  <ShieldAlert className="size-3.5" /> {t("browsers.policy.domainOnlyShort")}
                </span>
              )}
            </span>
          </span>
        </label>
        <div className="flex items-center gap-1">
          {on && policy.recommended && (
            <LevelToggle level={value.level} disabled={disabled} onChange={(level) => onChange({ ...value, level })} />
          )}
          {on && !policy.recommended && <Badge>{t("browsers.level.mandatory")}</Badge>}
          <button type="button" className="rounded-md p-1.5 text-muted hover:bg-surface-muted hover:text-fg" title={t("browsers.policy.info")} onClick={() => onInfo(policy)}>
            <Info className="size-4" />
          </button>
        </div>
      </div>
      {on && (
        <div className="mt-3 pl-7">
          <ValueEditor policy={policy} value={value.value} disabled={disabled} onChange={(v) => onChange({ ...value, value: v })} />
          {problem && <p className="mt-1.5 text-xs text-danger">{t(`browsers.problem.${problem}`)}</p>}
        </div>
      )}
    </div>
  );
}

function LevelToggle({ level, onChange, disabled }: { level: BrowserPolicyLevel; onChange: (l: BrowserPolicyLevel) => void; disabled?: boolean }) {
  const { t } = useTranslation();
  const btn = (l: BrowserPolicyLevel) =>
    `px-2.5 py-1 text-xs font-medium transition-colors ${level === l ? "bg-primary text-primary-contrast" : "text-muted hover:text-fg"}`;
  return (
    <div className="inline-flex overflow-hidden rounded-md border border-line" role="radiogroup" aria-label={t("browsers.level.label")}>
      {(["mandatory", "recommended"] as const).map((l) => (
        <button key={l} type="button" role="radio" aria-checked={level === l} disabled={disabled} className={btn(l)} title={t(`browsers.level.${l}Hint`)} onClick={() => onChange(l)}>
          {t(`browsers.level.${l}`)}
        </button>
      ))}
    </div>
  );
}

// ---- value editors ----

export function ValueEditor({ policy, value, onChange, disabled }: { policy: CatalogPolicy; value: unknown; onChange: (v: unknown) => void; disabled?: boolean }) {
  const { t } = useTranslation();
  switch (policy.type) {
    case "bool":
      return (
        <div className="inline-flex overflow-hidden rounded-md border border-line">
          {[true, false].map((b) => (
            <button
              key={String(b)}
              type="button"
              disabled={disabled}
              onClick={() => onChange(b)}
              className={`px-3 py-1.5 text-sm font-medium ${value === b ? (b ? "bg-success text-white" : "bg-danger text-white") : "text-muted hover:text-fg"}`}
            >
              {b ? t("browsers.value.enabled") : t("browsers.value.disabled")}
            </button>
          ))}
        </div>
      );
    case "int":
      return (
        <Input
          type="number"
          className="max-w-48"
          value={typeof value === "number" ? value : ""}
          min={policy.min}
          max={policy.max}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value === "" ? "" : Number(e.target.value))}
        />
      );
    case "enum":
      return (
        <Select className="max-w-xl" value={String(value)} disabled={disabled} onChange={(e) => {
          const o = policy.options?.find((x) => String(x.value) === e.target.value);
          if (o) onChange(o.value);
        }}>
          {policy.options?.map((o) => (
            <option key={String(o.value)} value={String(o.value)}>
              {o.label}
            </option>
          ))}
        </Select>
      );
    case "string":
      return (
        <Input
          className="max-w-xl"
          value={typeof value === "string" ? value : ""}
          placeholder={typeof policy.example === "string" ? policy.example : ""}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
        />
      );
    case "list":
      return <ListEditor value={Array.isArray(value) ? (value as string[]) : []} onChange={onChange} disabled={disabled} example={policy.example} />;
    case "json": {
      const kind = linkPolicies[policy.name];
      if (kind) return <LinkPolicyEditor kind={kind} value={value} onChange={onChange} disabled={disabled} example={policy.example} />;
      return <JSONEditor value={value} onChange={onChange} disabled={disabled} example={policy.example} />;
    }
  }
}

function ListEditor({ value, onChange, disabled, example }: { value: string[]; onChange: (v: string[]) => void; disabled?: boolean; example?: unknown }) {
  const { t } = useTranslation();
  const rows = value.length ? value : [""];
  const hint = Array.isArray(example) && typeof example[0] === "string" ? (example[0] as string) : "";
  return (
    <div className="max-w-2xl space-y-1.5">
      {rows.map((v, i) => (
        <div key={i} className="flex gap-1.5">
          <Input value={v} placeholder={i === 0 ? hint : ""} disabled={disabled} onChange={(e) => onChange(rows.map((x, j) => (j === i ? e.target.value : x)))} />
          <button
            type="button"
            disabled={disabled}
            className="rounded-md px-2 text-muted hover:bg-surface-muted hover:text-danger"
            title={t("common.delete")}
            onClick={() => onChange(rows.filter((_, j) => j !== i))}
          >
            <X className="size-4" />
          </button>
        </div>
      ))}
      {!disabled && (
        <div className="flex gap-2">
          <Button variant="ghost" size="sm" icon={<ListPlus className="size-4" />} onClick={() => onChange([...rows, ""])}>
            {t("browsers.value.addEntry")}
          </Button>
          <PasteButton onPaste={(lines) => onChange([...rows.filter((x) => x.trim()), ...lines])} />
        </div>
      )}
    </div>
  );
}

function PasteButton({ onPaste }: { onPaste: (lines: string[]) => void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [text, setText] = useState("");
  return (
    <>
      <Button variant="ghost" size="sm" onClick={() => setOpen(true)}>
        {t("browsers.value.pasteMany")}
      </Button>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t("browsers.value.pasteMany")}
        footer={
          <>
            <Button variant="secondary" onClick={() => setOpen(false)}>
              {t("common.cancel")}
            </Button>
            <Button
              onClick={() => {
                onPaste(text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean));
                setText("");
                setOpen(false);
              }}
            >
              {t("browsers.value.add")}
            </Button>
          </>
        }
      >
        <p className="mb-2 text-sm text-muted">{t("browsers.value.pasteHint")}</p>
        <textarea className="h-48 w-full rounded-md border border-line bg-surface p-2 font-mono text-sm" value={text} onChange={(e) => setText(e.target.value)} />
      </Modal>
    </>
  );
}

// JSONEditor keeps the text while it is not valid JSON; the row shows the
// problem until it is.
function JSONEditor({ value, onChange, disabled, example }: { value: unknown; onChange: (v: unknown) => void; disabled?: boolean; example?: unknown }) {
  const { t } = useTranslation();
  const [text, setText] = useState(() => (typeof value === "string" ? value : JSON.stringify(value, null, 2)));
  useEffect(() => {
    if (typeof value !== "string") {
      const cur = (() => {
        try {
          return JSON.stringify(JSON.parse(text));
        } catch {
          return null;
        }
      })();
      if (cur !== JSON.stringify(value)) setText(JSON.stringify(value, null, 2));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value]);
  const edit = (s: string) => {
    setText(s);
    try {
      const v = JSON.parse(s);
      onChange(v !== null && typeof v === "object" ? v : s);
    } catch {
      onChange(s);
    }
  };
  return (
    <div className="max-w-3xl space-y-1.5">
      <textarea
        className="h-40 w-full rounded-md border border-line bg-surface p-2.5 font-mono text-xs leading-relaxed"
        spellCheck={false}
        value={text}
        disabled={disabled}
        onChange={(e) => edit(e.target.value)}
      />
      {example !== undefined && !disabled && (
        <Button variant="ghost" size="sm" icon={<Braces className="size-4" />} onClick={() => edit(JSON.stringify(example, null, 2))}>
          {t("browsers.value.useExample")}
        </Button>
      )}
    </div>
  );
}

// ---- links: favourites, bookmarks and quick links ----

type Node = { name: string; url?: string; children?: Node[] };

function LinkPolicyEditor({ kind, value, onChange, disabled, example }: {
  kind: "bookmarks" | "edgeQuickLinks" | "chromeShortcuts";
  value: unknown;
  onChange: (v: unknown) => void;
  disabled?: boolean;
  example?: unknown;
}) {
  const { t } = useTranslation();
  const [raw, setRaw] = useState(false);
  const list = Array.isArray(value) ? (value as Record<string, unknown>[]) : [];
  return (
    <div className="max-w-3xl space-y-2">
      <div className="flex justify-end">
        <button type="button" className="text-xs text-primary hover:underline" onClick={() => setRaw(!raw)}>
          {raw ? t("browsers.links.visual") : t("browsers.links.json")}
        </button>
      </div>
      {raw || typeof value === "string" ? (
        <JSONEditor value={value} onChange={onChange} disabled={disabled} example={example} />
      ) : kind === "bookmarks" ? (
        <BookmarkEditor list={list} onChange={onChange} disabled={disabled} />
      ) : (
        <QuickLinkEditor list={list} kind={kind} onChange={onChange} disabled={disabled} />
      )}
    </div>
  );
}

function BookmarkEditor({ list, onChange, disabled }: { list: Record<string, unknown>[]; onChange: (v: unknown) => void; disabled?: boolean }) {
  const { t } = useTranslation();
  const top = list.find((x) => "toplevel_name" in x);
  const nodes = list.filter((x) => !("toplevel_name" in x)) as Node[];
  const emit = (folder: string, ns: Node[]) => onChange([...(folder.trim() ? [{ toplevel_name: folder }] : []), ...ns]);
  const folder = (top?.toplevel_name as string) ?? "";
  return (
    <div className="space-y-3">
      <div className="flex items-center gap-2">
        <Folder className="size-4 shrink-0 text-warning" />
        <Input className="max-w-sm" value={folder} placeholder={t("browsers.links.topFolder")} disabled={disabled} onChange={(e) => emit(e.target.value, nodes)} />
      </div>
      <NodeList nodes={nodes} onChange={(ns) => emit(folder, ns)} disabled={disabled} depth={0} />
    </div>
  );
}

function NodeList({ nodes, onChange, disabled, depth }: { nodes: Node[]; onChange: (n: Node[]) => void; disabled?: boolean; depth: number }) {
  const { t } = useTranslation();
  const set = (i: number, n: Node) => onChange(nodes.map((x, j) => (j === i ? n : x)));
  const move = (i: number, d: number) => {
    const j = i + d;
    if (j < 0 || j >= nodes.length) return;
    const out = [...nodes];
    [out[i], out[j]] = [out[j], out[i]];
    onChange(out);
  };
  return (
    <div className={`space-y-1.5 ${depth > 0 ? "border-l-2 border-line pl-4" : ""}`}>
      {nodes.map((n, i) => (
        <div key={i} className="space-y-1.5">
          <div className="flex items-center gap-1.5">
            {n.children ? <Folder className="size-4 shrink-0 text-warning" /> : <Link2 className="size-4 shrink-0 text-primary" />}
            <Input className="max-w-56" value={n.name ?? ""} placeholder={t("browsers.links.name")} disabled={disabled} onChange={(e) => set(i, { ...n, name: e.target.value })} />
            {!n.children && (
              <Input value={n.url ?? ""} placeholder="https://" disabled={disabled} onChange={(e) => set(i, { ...n, url: e.target.value })} />
            )}
            {!disabled && (
              <span className="ml-auto flex shrink-0">
                <IconBtn title={t("browsers.links.up")} onClick={() => move(i, -1)}>
                  <ArrowUp className="size-4" />
                </IconBtn>
                <IconBtn title={t("browsers.links.down")} onClick={() => move(i, 1)}>
                  <ArrowDown className="size-4" />
                </IconBtn>
                <IconBtn title={t("common.delete")} onClick={() => onChange(nodes.filter((_, j) => j !== i))} danger>
                  <Trash2 className="size-4" />
                </IconBtn>
              </span>
            )}
          </div>
          {n.children && <NodeList nodes={n.children} onChange={(c) => set(i, { ...n, children: c })} disabled={disabled} depth={depth + 1} />}
        </div>
      ))}
      {!disabled && (
        <div className="flex gap-1">
          <Button variant="ghost" size="sm" icon={<Plus className="size-4" />} onClick={() => onChange([...nodes, { name: "", url: "" }])}>
            {t("browsers.links.addLink")}
          </Button>
          {depth < 3 && (
            <Button variant="ghost" size="sm" icon={<FolderPlus className="size-4" />} onClick={() => onChange([...nodes, { name: "", children: [] }])}>
              {t("browsers.links.addFolder")}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

function IconBtn({ title, onClick, children, danger }: { title: string; onClick: () => void; children: React.ReactNode; danger?: boolean }) {
  return (
    <button type="button" title={title} onClick={onClick} className={`rounded-md p-1.5 text-muted hover:bg-surface-muted ${danger ? "hover:text-danger" : "hover:text-fg"}`}>
      {children}
    </button>
  );
}

// Quick links on the new tab page: Edge {title, url, pinned}, Chrome
// {name, url, allow_user_edit, allow_user_delete}.
function QuickLinkEditor({ list, kind, onChange, disabled }: { list: Record<string, unknown>[]; kind: "edgeQuickLinks" | "chromeShortcuts"; onChange: (v: unknown) => void; disabled?: boolean }) {
  const { t } = useTranslation();
  const nameKey = kind === "edgeQuickLinks" ? "title" : "name";
  const set = (i: number, patch: Record<string, unknown>) => onChange(list.map((x, j) => (j === i ? { ...x, ...patch } : x)));
  return (
    <div className="space-y-1.5">
      {list.map((x, i) => (
        <div key={i} className="flex flex-wrap items-center gap-1.5">
          <Input className="max-w-48" value={(x[nameKey] as string) ?? ""} placeholder={t("browsers.links.name")} disabled={disabled} onChange={(e) => set(i, { [nameKey]: e.target.value })} />
          <Input className="max-w-sm" value={(x.url as string) ?? ""} placeholder="https://" disabled={disabled} onChange={(e) => set(i, { url: e.target.value })} />
          {kind === "edgeQuickLinks" ? (
            <label className="flex items-center gap-1.5 text-xs text-muted">
              <input type="checkbox" className="accent-primary" checked={x.pinned === true} disabled={disabled} onChange={(e) => set(i, { pinned: e.target.checked })} />
              {t("browsers.links.pinned")}
            </label>
          ) : (
            <label className="flex items-center gap-1.5 text-xs text-muted">
              <input
                type="checkbox"
                className="accent-primary"
                checked={x.allow_user_edit === false && x.allow_user_delete === false}
                disabled={disabled}
                onChange={(e) => set(i, { allow_user_edit: !e.target.checked, allow_user_delete: !e.target.checked })}
              />
              {t("browsers.links.locked")}
            </label>
          )}
          {!disabled && (
            <IconBtn title={t("common.delete")} onClick={() => onChange(list.filter((_, j) => j !== i))} danger>
              <Trash2 className="size-4" />
            </IconBtn>
          )}
        </div>
      ))}
      {!disabled && (
        <Button
          variant="ghost"
          size="sm"
          icon={<Plus className="size-4" />}
          onClick={() => onChange([...list, kind === "edgeQuickLinks" ? { title: "", url: "", pinned: true } : { name: "", url: "", allow_user_edit: false, allow_user_delete: false }])}
        >
          {t("browsers.links.addLink")}
        </Button>
      )}
    </div>
  );
}

// ---- help text of a policy ----

export function PolicyInfo({ browser, policy, onClose }: { browser: ManagedBrowser; policy: CatalogPolicy | null; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const [full, setFull] = useState<CatalogPolicy | null>(null);
  useEffect(() => {
    setFull(null);
    if (!policy) return;
    get<CatalogPolicy>(`/browsers/catalog/${browser}/policies/${policy.name}?lang=${i18n.language}`)
      .then(setFull)
      .catch(() => setFull({ ...policy, explain: "" }));
  }, [policy, browser, i18n.language]);
  if (!policy) return null;
  return (
    <Modal open onClose={onClose} title={policy.caption} wide>
      <div className="space-y-4 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <code className="rounded-sm bg-surface-muted px-1.5 py-0.5 font-mono text-xs">{policy.name}</code>
          <Badge tone="primary">{t(`browsers.types.${policy.type}`)}</Badge>
          {policy.recommended && <Badge>{t("browsers.policy.canRecommend")}</Badge>}
          {policy.since && <Badge>{t("browsers.policy.since", { version: policy.since })}</Badge>}
          {policy.deprecated && <Badge tone="warning">{t("browsers.policy.deprecated")}</Badge>}
        </div>
        {policy.domainOnly && (
          <p className="flex gap-2 rounded-md bg-warning/10 p-3 text-warning">
            <ShieldAlert className="size-4 shrink-0" /> {t(`browsers.policy.domainOnly.${browser}`)}
          </p>
        )}
        {!full ? <Spinner /> : <div className="max-h-[50vh] overflow-y-auto whitespace-pre-wrap text-muted">{full.explain}</div>}
        <a href={docsURL(browser, policy.name)} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1.5 text-primary hover:underline">
          {t(`browsers.policy.docs.${browser}`)} <ExternalLink className="size-3.5" />
        </a>
      </div>
    </Modal>
  );
}
