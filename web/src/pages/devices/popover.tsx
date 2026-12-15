// Small popover and menu for the device list: column chooser, more filters and
// the commands of the bulk bar. Keyboard: Escape closes and returns focus to the
// trigger; a menu moves with the arrow keys, Home and End.
import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode, type RefObject } from "react";

const focusRing = "outline-none focus-visible:ring-2 focus-visible:ring-primary focus-visible:ring-offset-2 focus-visible:ring-offset-surface";

type TriggerProps = {
  open: boolean;
  id: string;
  toggle: () => void;
  ref: RefObject<HTMLButtonElement | null>;
};

function usePopover() {
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (wrap.current && !wrap.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [open]);
  const close = (refocus = true) => {
    setOpen(false);
    if (refocus) trigger.current?.focus();
  };
  return { open, setOpen, wrap, trigger, close };
}

/** A non-modal panel next to its trigger (dialog semantics). */
export function Popover({
  trigger,
  label,
  children,
  align = "start",
  side = "bottom",
  className = "",
}: {
  trigger: (p: TriggerProps) => ReactNode;
  label: string;
  children: (close: () => void) => ReactNode;
  align?: "start" | "end";
  side?: "bottom" | "top";
  className?: string;
}) {
  const id = useId();
  const p = usePopover();
  return (
    <div
      ref={p.wrap}
      className="relative"
      onKeyDown={(e) => {
        if (e.key === "Escape" && p.open) {
          e.stopPropagation();
          p.close();
        }
      }}
    >
      {trigger({ open: p.open, id, toggle: () => p.setOpen(!p.open), ref: p.trigger })}
      {p.open && (
        <div
          id={id}
          role="dialog"
          aria-label={label}
          className={`absolute z-40 rounded-lg border border-line bg-surface text-fg shadow-pop ${side === "top" ? "bottom-full mb-2" : "top-full mt-2"} ${align === "end" ? "right-0" : "left-0"} ${className}`}
        >
          {children(() => p.close())}
        </div>
      )}
    </div>
  );
}

export type MenuItem =
  | {
      key: string;
      label: string;
      icon?: ReactNode;
      hint?: string;
      danger?: boolean;
      onSelect: () => void;
    }
  | { key: string; separator: true; label?: string };

/** A button with a list of actions (menu button pattern). */
export function MenuButton({
  label,
  icon,
  items,
  side = "bottom",
  align = "start",
  buttonClassName,
  iconOnlyBelow,
}: {
  label: string;
  icon?: ReactNode;
  items: MenuItem[];
  side?: "bottom" | "top";
  align?: "start" | "end";
  buttonClassName: string;
  /** Hide the label text below this breakpoint (the button keeps its accessible name). */
  iconOnlyBelow?: "sm" | "md";
}) {
  const id = useId();
  const p = usePopover();
  const list = useRef<HTMLDivElement>(null);
  const focusItem = (i: number) => {
    const els = list.current?.querySelectorAll<HTMLButtonElement>("[role=menuitem]");
    if (!els || els.length === 0) return;
    els[(i + els.length) % els.length].focus();
  };
  useEffect(() => {
    if (p.open) requestAnimationFrame(() => focusItem(0));
  }, [p.open]);
  const onKey = (e: KeyboardEvent) => {
    const els = [...(list.current?.querySelectorAll<HTMLButtonElement>("[role=menuitem]") ?? [])];
    const at = els.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === "ArrowDown") focusItem(at + 1);
    else if (e.key === "ArrowUp") focusItem(at - 1);
    else if (e.key === "Home") focusItem(0);
    else if (e.key === "End") focusItem(els.length - 1);
    else if (e.key === "Escape") p.close();
    else if (e.key === "Tab") p.close(false);
    else return;
    e.preventDefault();
    e.stopPropagation();
  };
  const hide = iconOnlyBelow === "md" ? "hidden md:inline" : iconOnlyBelow === "sm" ? "hidden sm:inline" : "";
  return (
    <div ref={p.wrap} className="relative">
      <button
        ref={p.trigger}
        type="button"
        aria-haspopup="menu"
        aria-expanded={p.open}
        aria-controls={p.open ? id : undefined}
        aria-label={iconOnlyBelow ? label : undefined}
        onClick={() => p.setOpen(!p.open)}
        onKeyDown={(e) => {
          if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            p.setOpen(true);
          }
        }}
        className={buttonClassName}
      >
        {icon}
        <span className={hide}>{label}</span>
      </button>
      {p.open && (
        <div
          ref={list}
          id={id}
          role="menu"
          aria-label={label}
          onKeyDown={onKey}
          className={`absolute z-40 min-w-72 rounded-lg border border-line bg-surface p-1 text-fg shadow-pop ${side === "top" ? "bottom-full mb-2" : "top-full mt-2"} ${align === "end" ? "right-0" : "left-0"}`}
        >
          {items.map((it) =>
            "separator" in it ? (
              <div key={it.key} role="separator" className="my-1 border-t border-line pt-1">
                {it.label && <div className="px-2.5 pt-1 pb-0.5 text-xs font-medium text-muted">{it.label}</div>}
              </div>
            ) : (
              <button
                key={it.key}
                type="button"
                role="menuitem"
                tabIndex={-1}
                onClick={() => {
                  p.close();
                  it.onSelect();
                }}
                className={`flex w-full items-start gap-2.5 rounded-md px-2.5 py-2 text-left text-sm hover:bg-surface-muted focus:bg-surface-muted ${focusRing} ${it.danger ? "text-danger" : ""}`}
              >
                {it.icon && <span className={`mt-0.5 shrink-0 ${it.danger ? "" : "text-muted"}`}>{it.icon}</span>}
                <span className="min-w-0">
                  <span className="block font-medium">{it.label}</span>
                  {it.hint && <span className="block text-xs text-muted">{it.hint}</span>}
                </span>
              </button>
            ),
          )}
        </div>
      )}
    </div>
  );
}
