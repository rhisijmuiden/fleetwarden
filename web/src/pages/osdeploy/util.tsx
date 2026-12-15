import { useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Check, X } from "lucide-react";
import { ApiError } from "../../api";
import { Alert, Badge, Button, CopyField, Modal, Spinner, useErrorText } from "../../components/ui";
import { steps, type OSDDriver, type OSDState } from "./types";

export { formatBytes } from "../admin/backup/util";
export { timeAgo } from "../devices/util";

const hostRe = /^[A-Za-z0-9]([A-Za-z0-9-]{0,13}[A-Za-z0-9])?$/;
/** A Windows computer name: 1 to 15 letters, digits and hyphens, not only digits. */
export const validHostname = (v: string) => hostRe.test(v) && /[^0-9]/.test(v);

// Error codes of the OS deployment API: a module-specific text when there is
// one (osd.errors.<code>), else the shared one (errors.<code>).
export function useOsdError() {
  const { t } = useTranslation();
  const base = useErrorText();
  return (e: unknown): string => {
    if (e instanceof ApiError) {
      const own = t(`osd.errors.${e.code}`, { defaultValue: "" });
      if (own) return e.detail ? `${own} (${e.detail})` : own;
    }
    return base(e);
  };
}

const stateTone: Record<OSDState, "neutral" | "primary" | "success" | "warning" | "danger"> = {
  wizard: "warning",
  pending: "warning",
  approved: "primary",
  installing: "primary",
  rebooting: "primary",
  completed: "success",
  failed: "danger",
  rejected: "neutral",
  canceled: "neutral",
};

export function StateBadge({ state }: { state: OSDState }) {
  const { t } = useTranslation();
  const live = state === "installing" || state === "rebooting" || state === "approved";
  return (
    <Badge tone={stateTone[state] ?? "neutral"}>
      {live && <span className="mr-1.5 inline-block size-1.5 animate-pulse rounded-full bg-current" aria-hidden />}
      {t(`osd.states.${state}`, { defaultValue: state })}
    </Badge>
  );
}

/** The short code a machine shows on its screen, e.g. K7P-3QX. */
export function CodeBadge({ code, size = "md" }: { code: string; size?: "md" | "lg" }) {
  const { t } = useTranslation();
  return (
    <span
      title={t("osd.deployments.codeHint")}
      className={`inline-flex items-center rounded-md border border-primary/30 bg-primary/10 font-mono font-semibold tracking-[0.12em] text-primary ${size === "lg" ? "px-3 py-1.5 text-xl" : "px-2 py-0.5 text-sm"}`}
    >
      {code}
    </span>
  );
}

/**
 * Six steps of an installation as a segmented bar; the current step fills by
 * its percentage. Steps the client does not know (such as "plan") show as text.
 */
export function StepProgress({ step, percent, state }: { step: string; percent: number; state: OSDState }) {
  const { t } = useTranslation();
  const done = state === "completed" || state === "rebooting";
  const idx = done ? steps.length : steps.indexOf(step as (typeof steps)[number]);
  const failed = state === "failed";
  const label = done ? t(`osd.states.${state}`) : idx >= 0 ? t(`osd.steps.${step}`) : step ? step : t("osd.steps.waiting");
  const overall = done ? 100 : idx < 0 ? 0 : Math.round(((idx + Math.min(100, Math.max(0, percent)) / 100) / steps.length) * 100);
  return (
    <div className="min-w-44 space-y-1.5">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className={`font-medium ${failed ? "text-danger" : ""}`}>{label}</span>
        {!done && idx >= 0 && <span className="text-muted tabular-nums">{Math.round(percent)}%</span>}
      </div>
      <div className="flex gap-0.5" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={overall} aria-label={label}>
        {steps.map((s, i) => {
          const fill = i < idx ? 100 : i === idx ? Math.min(100, Math.max(0, percent)) : 0;
          return (
            <div key={s} className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-muted" title={t(`osd.steps.${s}`)}>
              <div className={`h-full transition-[width] duration-700 ${failed && i === idx ? "bg-danger" : done ? "bg-success" : "bg-primary"}`} style={{ width: `${fill}%` }} />
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** A thin progress bar from 0 to 1. */
export function Bar({ value, tone = "primary", label }: { value: number; tone?: "primary" | "success" | "danger"; label?: string }) {
  const cls = { primary: "bg-primary", success: "bg-success", danger: "bg-danger" }[tone];
  const pct = Math.round(Math.min(1, Math.max(0, value)) * 100);
  return (
    <div className="h-2 w-full overflow-hidden rounded-full bg-surface-muted" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={label}>
      <div className={`h-full ${cls} transition-[width] duration-300`} style={{ width: `${pct}%` }} />
    </div>
  );
}

/** Checkbox list of driver packages. */
export function DriverPicker({ drivers, value, onChange, empty }: { drivers: OSDDriver[]; value: number[]; onChange: (v: number[]) => void; empty: string }) {
  if (drivers.length === 0) return <p className="rounded-md border border-dashed border-line px-3 py-3 text-xs text-muted">{empty}</p>;
  return (
    <div className="grid max-h-44 gap-1 overflow-y-auto rounded-md border border-line p-1.5 sm:grid-cols-2">
      {drivers.map((d) => (
        <label key={d.id} className="flex cursor-pointer items-start gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-surface-muted">
          <input
            type="checkbox"
            className="mt-0.5 size-4 accent-primary"
            checked={value.includes(d.id)}
            onChange={(e) => onChange(e.target.checked ? [...value, d.id] : value.filter((x) => x !== d.id))}
          />
          <span className="min-w-0">
            <span className="block truncate">{d.name}</span>
            {(d.manufacturer || d.model) && <span className="block truncate text-xs text-muted">{[d.manufacturer, d.model].filter(Boolean).join(" · ")}</span>}
          </span>
        </label>
      ))}
    </div>
  );
}

/** Free text tags: Enter or comma adds, Backspace on an empty field removes the last. */
export function TagInput({ id, value, onChange, placeholder, suggestions }: { id?: string; value: string[]; onChange: (v: string[]) => void; placeholder?: string; suggestions?: string[] }) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const add = (raw: string) => {
    const parts = raw
      .split(/[,\s]+/)
      .map((s) => s.trim())
      .filter((s) => s && !value.some((v) => v.toLowerCase() === s.toLowerCase()));
    if (parts.length) onChange([...value, ...parts]);
    setText("");
  };
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" || e.key === ",") {
      e.preventDefault();
      add(text);
    } else if (e.key === "Backspace" && !text && value.length) {
      onChange(value.slice(0, -1));
    }
  };
  const listId = id ? `${id}-list` : undefined;
  return (
    <div className="flex min-h-9 flex-wrap items-center gap-1.5 rounded-md border border-line bg-surface px-2 py-1 focus-within:ring-2 focus-within:ring-primary focus-within:ring-offset-2 focus-within:ring-offset-surface">
      {value.map((v) => (
        <span key={v} className="inline-flex items-center gap-1 rounded-sm bg-primary/10 py-0.5 pr-0.5 pl-1.5 font-mono text-xs text-primary">
          {v}
          <button
            type="button"
            onClick={() => onChange(value.filter((x) => x !== v))}
            aria-label={t("osd.common.removeTag", { tag: v })}
            className="grid size-4 place-items-center rounded-sm hover:bg-primary/20"
          >
            <X className="size-3" />
          </button>
        </span>
      ))}
      <input
        id={id}
        list={listId}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={onKey}
        onBlur={() => text && add(text)}
        placeholder={value.length ? "" : placeholder}
        className="h-7 min-w-32 flex-1 bg-transparent text-sm outline-none placeholder:text-muted/70"
      />
      {suggestions && listId && (
        <datalist id={listId}>
          {suggestions.map((s) => (
            <option key={s} value={s} />
          ))}
        </datalist>
      )}
    </div>
  );
}

export function Empty({ icon, title, children, action }: { icon: ReactNode; title: string; children?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed border-line px-6 py-10 text-center">
      <div className="grid size-11 place-items-center rounded-full bg-primary/10 text-primary">{icon}</div>
      <p className="font-medium">{title}</p>
      {children && <p className="max-w-md text-sm text-muted">{children}</p>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  );
}

export function YesNo({ value }: { value: boolean }) {
  const { t } = useTranslation();
  return value ? (
    <span className="inline-flex items-center gap-1 text-success">
      <Check className="size-3.5" />
      {t("common.yes")}
    </span>
  ) : (
    <span className="text-muted">{t("common.no")}</span>
  );
}

/** Table header cell and table shell in the style of the other pages. */
export function Th({ children, className = "" }: { children?: ReactNode; className?: string }) {
  return <th className={`px-3 py-3 font-medium first:pl-5 last:pr-5 ${className}`}>{children}</th>;
}

export function TableShell({ head, children, minWidth = 760, flush = true }: { head: ReactNode; children: ReactNode; minWidth?: number; flush?: boolean }) {
  return (
    <div className={`-mx-5 -mb-5 overflow-x-auto ${flush ? "-mt-5" : ""}`}>
      <table className="w-full text-sm" style={{ minWidth }}>
        <thead className={`${flush ? "border-b" : "border-y"} border-line bg-surface-muted/40 text-left text-xs text-muted uppercase`}>
          <tr>{head}</tr>
        </thead>
        <tbody className="divide-y divide-line">{children}</tbody>
      </table>
    </div>
  );
}

export const td = "px-3 py-2.5 align-top first:pl-5 last:pr-5";

/** Manufacturer and model in one line, without "HP HP EliteBook". */
export function machineName(manufacturer: string, model: string): string {
  const m = manufacturer.trim();
  const short = m.split(/[\s,]+/)[0] ?? "";
  if (m && model.toLowerCase().startsWith(short.toLowerCase())) return model;
  return [m, model].filter(Boolean).join(" ");
}

/**
 * Shows a stored password (deployment admin, recreated local account). The
 * server writes every read to the audit log; only for security.keys.
 */
export function PasswordDialog({ title, hint, load, onClose }: { title: string; hint: string; load: () => Promise<{ account: string; password: string }>; onClose: () => void }) {
  const { t } = useTranslation();
  const errorText = useOsdError();
  const [value, setValue] = useState<{ account: string; password: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    load()
      .then(setValue)
      .catch((e) => setError(errorText(e)));
  }, []);
  return (
    <Modal
      open
      onClose={onClose}
      title={title}
      footer={
        <Button variant="secondary" onClick={onClose}>
          {t("common.close")}
        </Button>
      }
    >
      {error && <Alert tone="danger">{error}</Alert>}
      {!value && !error && <Spinner />}
      {value && (
        <div className="space-y-4">
          <p className="text-sm text-muted">{hint}</p>
          <div className="space-y-1.5">
            <p className="text-sm font-medium">{t("osd.password.user")}</p>
            <CopyField value={value.account} label={t("osd.password.user")} />
          </div>
          <div className="space-y-1.5">
            <p className="text-sm font-medium">{t("osd.password.password")}</p>
            <CopyField value={value.password} label={t("osd.password.password")} />
          </div>
          <p className="text-xs text-muted">{t("osd.password.audit")}</p>
        </div>
      )}
    </Modal>
  );
}
