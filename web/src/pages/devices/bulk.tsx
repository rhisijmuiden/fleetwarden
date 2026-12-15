// Bulk actions on selected devices: the action bar, the Assign policy dialog,
// the result toast and the CSV export.
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { CheckCircle2, CircleSlash, Layers, Loader2, Sparkles, Users, WifiOff, X } from "lucide-react";
import {
  ApiError,
  get,
  post,
  type AssignPolicyKind,
  type AssignPolicyResult,
  type BrowserProfileList,
  type BulkResult,
  type ConfigProfile,
  type DeviceGroup,
  type EndpointPolicyList,
  type SoftwareSetView,
} from "../../api";
import { useAuth } from "../../auth";
import { useModules, type ModuleKey } from "../../modules";
import { Alert, Button, Field, Modal, Select, useErrorText } from "../../components/ui";
import { useGroups } from "../../components/GroupScope";

// ---- the floating bar ----
/** Buttons on the dark bar: Ink surface, Volt focus ring. */
export const barButton =
  "inline-flex h-9 shrink-0 items-center gap-2 rounded-md px-3 text-sm font-medium text-white/85 transition-colors hover:bg-white/10 hover:text-white disabled:opacity-40 outline-none focus-visible:ring-2 focus-visible:ring-accent";

export function BulkBar({
  count,
  total,
  allMatching,
  selectingAll,
  onSelectAllMatching,
  onClear,
  children,
}: {
  count: number;
  total: number;
  allMatching: boolean;
  selectingAll: boolean;
  onSelectAllMatching: (() => void) | null;
  onClear: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  return (
    <div className="pointer-events-none sticky bottom-4 z-30 flex justify-center">
      <div
        role="toolbar"
        aria-label={t("bulk.toolbar")}
        className="pointer-events-auto flex max-w-full flex-wrap items-center gap-1 rounded-xl bg-sidebar p-1.5 text-white shadow-pop ring-1 ring-white/10 dark:bg-surface-muted dark:ring-white/15 motion-safe:animate-[bulk-in_180ms_ease-out]"
      >
        <div className="flex items-center gap-2 pr-2 pl-1.5">
          <span className="inline-flex h-7 min-w-7 items-center justify-center rounded-md bg-accent px-2 text-sm font-bold text-accent-contrast tabular-nums">{count}</span>
          <span className="text-sm text-white/80">{allMatching ? t("bulk.allMatching", { count }) : t("bulk.selected", { count })}</span>
          {onSelectAllMatching && !allMatching && total > count && (
            <button type="button" onClick={onSelectAllMatching} disabled={selectingAll} className={`${barButton} h-7 px-2 text-accent underline-offset-4 hover:underline`}>
              {selectingAll && <Loader2 className="size-3.5 animate-spin" />}
              {t("bulk.selectAllMatching", { count: total })}
            </button>
          )}
        </div>
        <span className="mx-1 hidden h-6 w-px bg-white/15 sm:block" aria-hidden />
        {children}
        <span className="mx-1 hidden h-6 w-px bg-white/15 sm:block" aria-hidden />
        <button type="button" onClick={onClear} className={`${barButton} px-2`} aria-label={t("devices.clearSelection")} title={t("devices.clearSelection")}>
          <X className="size-4" />
        </button>
      </div>
    </div>
  );
}

// ---- result toast ----
export type Notice = { tone: "success" | "warning" | "danger"; title: string; result?: BulkResult; detail?: string };

export function ResultToast({ notice, onClose }: { notice: Notice | null; onClose: () => void }) {
  const { t } = useTranslation();
  useEffect(() => {
    if (!notice || notice.tone === "danger") return;
    const id = setTimeout(onClose, 9000);
    return () => clearTimeout(id);
  }, [notice]);
  return (
    <div aria-live="polite" className="pointer-events-none fixed top-20 right-4 z-50 w-[min(380px,calc(100vw-32px))]">
      {notice && (
        <div role={notice.tone === "danger" ? "alert" : "status"} className="pointer-events-auto rounded-lg border border-line bg-surface p-4 shadow-pop motion-safe:animate-[bulk-in_180ms_ease-out]">
          <div className="flex items-start gap-3">
            {notice.tone === "danger" ? (
              <CircleSlash className="mt-0.5 size-5 shrink-0 text-danger" />
            ) : (
              <CheckCircle2 className={`mt-0.5 size-5 shrink-0 ${notice.tone === "warning" ? "text-warning" : "text-success"}`} />
            )}
            <div className="min-w-0 flex-1">
              <p className="text-sm font-semibold">{notice.title}</p>
              {notice.detail && <p className="mt-0.5 text-sm text-muted">{notice.detail}</p>}
              {notice.result && (
                <dl className="mt-3 grid grid-cols-3 gap-2 text-center">
                  <Stat label={t("bulk.result.done")} value={notice.result.done} tone="text-success" />
                  <Stat label={t("bulk.result.skipped")} value={notice.result.skipped} tone="text-fg" />
                  <Stat label={t("bulk.result.offline")} value={notice.result.offline} tone="text-muted" icon={<WifiOff className="size-3" />} />
                </dl>
              )}
            </div>
            <button
              type="button"
              onClick={onClose}
              aria-label={t("common.close")}
              className="grid size-7 place-items-center rounded-md text-muted outline-none hover:bg-surface-muted hover:text-fg focus-visible:ring-2 focus-visible:ring-primary"
            >
              <X className="size-4" />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

function Stat({ label, value, tone, icon }: { label: string; value: number; tone: string; icon?: ReactNode }) {
  return (
    <div className="rounded-md bg-surface-muted px-2 py-1.5">
      <dd className={`text-lg leading-tight font-bold tabular-nums ${tone}`}>{value}</dd>
      <dt className="flex items-center justify-center gap-1 text-xs text-muted">
        {icon}
        {label}
      </dt>
    </div>
  );
}

// ---- CSV export ----
/**
 * Downloads the CSV of the list filters (with sort and dir). A selection of ids goes in a POST body: thousands of
 * ids do not fit in a URL.
 */
export async function downloadCsv(filters: URLSearchParams, ids?: string[]) {
  const headers: Record<string, string> = { "X-Requested-With": "fleetwarden" };
  const init: RequestInit = { credentials: "same-origin", headers };
  let path = `/api/v1/devices/export.csv?${filters}`;
  if (ids) {
    path = "/api/v1/devices/export.csv";
    headers["Content-Type"] = "application/json";
    Object.assign(init, { method: "POST", body: JSON.stringify({ ids, filters: Object.fromEntries(filters) }) });
  }
  const res = await fetch(path, init);
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    throw new ApiError(res.status, data.error ?? `http_${res.status}`, data.detail);
  }
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `devices-${new Date().toISOString().slice(0, 10)}.csv`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

// ---- assign policy ----
type PolicyOption = { id: number; name: string; detail?: string };
type KindMeta = { kind: AssignPolicyKind; module: ModuleKey; allowed: boolean; load: () => Promise<PolicyOption[]> };

export function useAssignKinds(): KindMeta[] {
  const { can } = useAuth();
  const { on } = useModules();
  return useMemo(() => {
    const all: KindMeta[] = [
      {
        kind: "endpoint",
        module: "endpoint-management",
        allowed: can("config.manage"),
        load: () => get<EndpointPolicyList>("/endpoint/policies").then((l) => l.items.map((p) => ({ id: p.id, name: p.name, detail: p.description }))),
      },
      {
        kind: "configProfile",
        module: "configurations",
        allowed: can("config.manage"),
        load: () => get<ConfigProfile[]>("/config-profiles").then((l) => l.map((p) => ({ id: p.id, name: p.name, detail: p.description }))),
      },
      {
        kind: "browserProfile",
        module: "browsers",
        allowed: can("config.manage"),
        load: () => get<BrowserProfileList>("/browsers/profiles").then((l) => l.items.map((p) => ({ id: p.id, name: p.name, detail: p.browser === "edge" ? "Microsoft Edge" : "Google Chrome" }))),
      },
      {
        kind: "softwareSet",
        module: "software",
        allowed: can("software.deploy"),
        load: () => get<SoftwareSetView[]>("/software/sets").then((l) => l.map((p) => ({ id: p.id, name: p.name, detail: p.description }))),
      },
    ];
    return all.filter((k) => k.allowed && on(k.module));
  }, [can, on]);
}

export function AssignPolicyDialog({ open, ids, onClose, onDone }: { open: boolean; ids: string[]; onClose: () => void; onDone: (n: Notice) => void }) {
  const { t } = useTranslation();
  const errorText = useErrorText();
  const kinds = useAssignKinds();
  const groups = useGroups(open ? 1 : 0);
  const [kind, setKind] = useState<AssignPolicyKind | "">("");
  const [options, setOptions] = useState<PolicyOption[] | null>(null);
  const [policy, setPolicy] = useState("");
  const [target, setTarget] = useState<"own" | "group">("own");
  const [group, setGroup] = useState("");
  const [preview, setPreview] = useState<AssignPolicyResult | null>(null);
  const [previewBusy, setPreviewBusy] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    setKind(kinds[0]?.kind ?? "");
    setTarget("own");
    setGroup("");
    setError(null);
  }, [open]);

  useEffect(() => {
    setOptions(null);
    setPolicy("");
    setPreview(null);
    const meta = kinds.find((k) => k.kind === kind);
    if (!open || !meta) return;
    let live = true;
    meta
      .load()
      .then((o) => live && setOptions(o))
      .catch((e) => {
        if (!live) return;
        setOptions([]);
        setError(errorText(e));
      });
    return () => {
      live = false;
    };
  }, [kind, open]);

  const body = useMemo(
    () => (kind && policy && (target === "own" || group) ? { ids, kind, policyId: Number(policy), groupId: target === "group" ? Number(group) : undefined } : null),
    [ids, kind, policy, target, group],
  );

  useEffect(() => {
    setPreview(null);
    if (!open || !body) return;
    let live = true;
    setPreviewBusy(true);
    const id = setTimeout(() => {
      post<AssignPolicyResult>("/devices/assign-policy", { ...body, dryRun: true })
        .then((p) => {
          if (!live) return;
          setPreview(p);
          setError(null);
        })
        .catch((e) => live && setError(errorText(e)))
        .finally(() => live && setPreviewBusy(false));
    }, 250);
    return () => {
      live = false;
      clearTimeout(id);
    };
  }, [body, open]);

  const policyName = options?.find((o) => String(o.id) === policy)?.name ?? "";
  const assign = async () => {
    if (!body) return;
    setBusy(true);
    setError(null);
    try {
      const r = await post<AssignPolicyResult>("/devices/assign-policy", body);
      const groupNames = r.groups.map((g) => g.name).join(", ");
      // applied is false when every group already had the policy: nothing changed.
      onDone(
        r.applied
          ? { tone: "success", title: t("assign.done", { name: policyName }), detail: t("assign.doneDetail", { count: r.devices, groups: groupNames }) }
          : { tone: "warning", title: t("assign.already", { name: policyName }), detail: t("assign.alreadyDetail", { count: r.devices, groups: groupNames }) },
      );
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  const sorted = (groups ?? []).slice().sort((a, b) => Number(a.dynamic) - Number(b.dynamic) || a.name.localeCompare(b.name));
  return (
    <Modal
      open={open}
      onClose={onClose}
      size="lg"
      title={t("assign.title", { count: ids.length })}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button onClick={assign} loading={busy} disabled={!body || !preview || preview.added.length === 0} icon={<Layers className="size-4" />}>
            {t("assign.submit")}
          </Button>
        </>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      {kinds.length === 0 ? (
        <Alert tone="info">{t("assign.noKinds")}</Alert>
      ) : (
        <>
          <fieldset>
            <legend className="mb-1.5 text-sm font-medium">{t("assign.kind")}</legend>
            <div className="grid gap-2 sm:grid-cols-2">
              {kinds.map((k) => (
                <label
                  key={k.kind}
                  className={`flex cursor-pointer items-start gap-2.5 rounded-md border px-3 py-2.5 text-sm transition-colors has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-primary ${
                    kind === k.kind ? "border-primary bg-primary/5" : "border-line hover:bg-surface-muted"
                  }`}
                >
                  <input type="radio" name="assign-kind" className="mt-0.5 size-4 accent-primary" checked={kind === k.kind} onChange={() => setKind(k.kind)} />
                  <span>
                    <span className="block font-medium">{t(`assign.kinds.${k.kind}`)}</span>
                    <span className="block text-xs text-muted">{t(`assign.kindHints.${k.kind}`)}</span>
                  </span>
                </label>
              ))}
            </div>
          </fieldset>

          <Field label={t(`assign.choose.${kind || "endpoint"}`)}>
            {(id) => (
              <Select id={id} value={policy} onChange={(e) => setPolicy(e.target.value)} disabled={!options}>
                <option value="">{options === null ? t("common.loading") : options.length === 0 ? t("assign.nonePolicies") : t("assign.choosePlaceholder")}</option>
                {(options ?? []).map((o) => (
                  <option key={o.id} value={o.id}>
                    {o.detail ? `${o.name} (${o.detail})` : o.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>

          <fieldset className="space-y-2">
            <legend className="mb-1.5 text-sm font-medium">{t("assign.target")}</legend>
            <label className="flex cursor-pointer items-start gap-2.5 text-sm">
              <input type="radio" name="assign-target" className="mt-0.5 size-4 accent-primary" checked={target === "own"} onChange={() => setTarget("own")} />
              <span>
                <span className="block font-medium">{t("assign.targetOwn")}</span>
                <span className="block text-xs text-muted">{t("assign.targetOwnHint")}</span>
              </span>
            </label>
            <label className="flex cursor-pointer items-start gap-2.5 text-sm">
              <input type="radio" name="assign-target" className="mt-0.5 size-4 accent-primary" checked={target === "group"} onChange={() => setTarget("group")} />
              <span className="flex-1">
                <span className="block font-medium">{t("assign.targetGroup")}</span>
                <span className="block text-xs text-muted">{t("assign.targetGroupHint")}</span>
              </span>
            </label>
            {target === "group" && (
              <div className="pl-6.5">
                <GroupSelect groups={sorted} value={group} onChange={setGroup} allowDynamic label={t("devices.group")} />
              </div>
            )}
          </fieldset>

          <PreviewBox preview={preview} busy={previewBusy} ready={!!body} selected={ids.length} />
        </>
      )}
    </Modal>
  );
}

function PreviewBox({ preview, busy, ready, selected }: { preview: AssignPolicyResult | null; busy: boolean; ready: boolean; selected: number }) {
  const { t } = useTranslation();
  return (
    <section aria-live="polite" className="rounded-lg border border-line bg-surface-muted/60 px-4 py-3">
      <h3 className="flex items-center gap-2 text-sm font-semibold">
        {t("assign.preview")}
        {busy && <Loader2 className="size-3.5 animate-spin text-muted" />}
      </h3>
      {!ready ? (
        <p className="mt-1 text-sm text-muted">{t("assign.previewWaiting")}</p>
      ) : !preview ? (
        <p className="mt-1 text-sm text-muted">{t("common.loading")}</p>
      ) : (
        <div className={`mt-2 space-y-3 transition-opacity ${busy ? "opacity-50" : ""}`}>
          <div>
            <p className="text-xs text-muted">{t("assign.previewGroups", { count: preview.groups.length })}</p>
            <ul className="mt-1.5 flex flex-wrap gap-1.5">
              {preview.groups.map((g) => {
                const has = !preview.added.some((a) => a.id === g.id);
                return (
                  <li key={g.id} className="inline-flex items-center gap-1.5 rounded-md border border-line bg-surface px-2 py-1 text-sm font-medium">
                    <Users className="size-3.5 text-muted" aria-hidden />
                    {g.name}
                    {has && <span className="text-xs font-normal text-muted">{t("assign.hasIt")}</span>}
                  </li>
                );
              })}
            </ul>
          </div>
          <p className="text-sm">
            {t("assign.previewDevices", { count: preview.devices })}{" "}
            {preview.extraDevices > 0 ? (
              <span className="font-medium text-warning">{t("assign.previewExtra", { count: preview.extraDevices })}</span>
            ) : (
              <span className="text-muted">{t("assign.previewNoExtra", { count: selected })}</span>
            )}
          </p>
        </div>
      )}
    </section>
  );
}

/** Group picker that lists static groups first; dynamic groups are marked and can be excluded. */
export function GroupSelect({
  groups,
  value,
  onChange,
  allowDynamic,
  label,
  id,
  placeholder,
}: {
  groups: DeviceGroup[];
  value: string;
  onChange: (v: string) => void;
  allowDynamic: boolean;
  label?: string;
  id?: string;
  placeholder?: string;
}) {
  const { t } = useTranslation();
  const statics = groups.filter((g) => !g.dynamic);
  const dynamics = groups.filter((g) => g.dynamic);
  return (
    <Select id={id} value={value} onChange={(e) => onChange(e.target.value)} aria-label={id ? undefined : label}>
      <option value="">{placeholder ?? t("devices.chooseGroup")}</option>
      <optgroup label={t("groups.staticGroups")}>
        {statics.map((g) => (
          <option key={g.id} value={g.id}>
            {g.name}
          </option>
        ))}
      </optgroup>
      {dynamics.length > 0 && (
        <optgroup label={allowDynamic ? t("groups.dynamicGroups") : t("groups.dynamicGroupsNotHere")}>
          {dynamics.map((g) => (
            <option key={g.id} value={g.id} disabled={!allowDynamic}>
              {g.name}
            </option>
          ))}
        </optgroup>
      )}
    </Select>
  );
}

/** Small chip for a dynamic group membership. */
export function DynamicChip({ name, onClick }: { name: string; onClick?: () => void }) {
  const { t } = useTranslation();
  const cls = "inline-flex max-w-40 items-center gap-1 rounded-full border border-primary/25 bg-primary/5 px-1.5 py-px text-[11px] leading-4 font-medium text-primary";
  const body = (
    <>
      <Sparkles className="size-3 shrink-0" aria-hidden />
      <span className="truncate">{name}</span>
    </>
  );
  return onClick ? (
    <button type="button" onClick={onClick} className={`${cls} outline-none hover:bg-primary/10 focus-visible:ring-2 focus-visible:ring-primary`} title={t("groups.dynamicMember", { name })}>
      {body}
    </button>
  ) : (
    <span className={cls} title={t("groups.dynamicMember", { name })}>
      {body}
    </span>
  );
}
