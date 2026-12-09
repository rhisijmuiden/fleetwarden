// The start page of a module area: what the module does, the process step
// by step with a link to each step, and the pages of the module.
import { Link, Navigate, useParams } from "react-router";
import { useTranslation } from "react-i18next";
import { ArrowRight, ChevronRight } from "lucide-react";
import { useAuth } from "../auth";
import { useModules } from "../modules";
import { useVisibleAreas } from "../components/ModuleBar";
import type { AreaLink } from "../moduleNav";

export function ModuleHome() {
  const { id } = useParams();
  const { t } = useTranslation();
  const { can } = useAuth();
  const { on } = useModules();
  const area = useVisibleAreas().find((a) => a.id === id);
  if (!area) return <Navigate to="/" replace />;
  const tint = `var(--fw-module-${area.tint}, var(--fw-primary))`;
  const visible = (p: AreaLink) => (!p.perm || can(p.perm)) && (!p.module || on(p.module));
  const steps = area.steps.filter((s) => !s.module || on(s.module));
  const Icon = area.icon;

  return (
    <div className="space-y-8">
      <section
        className="relative overflow-hidden rounded-xl border border-line bg-surface p-6 shadow-card sm:p-8"
        style={{ backgroundImage: `radial-gradient(120% 140% at 100% 0%, color-mix(in oklab, ${tint} 16%, transparent) 0%, transparent 60%)` }}
      >
        <div className="flex flex-wrap items-start gap-5">
          <span className="grid size-14 shrink-0 place-items-center rounded-2xl text-white shadow-lg" style={{ background: tint }}>
            <Icon className="size-7" strokeWidth={1.8} />
          </span>
          <div className="min-w-0 flex-1">
            <p className="text-xs font-semibold tracking-wider text-muted uppercase">{t("areas.module")}</p>
            <h1 className="mt-1 text-2xl font-semibold tracking-tight sm:text-3xl">{t(`areas.${area.id}.title`)}</h1>
            <p className="mt-2 max-w-3xl text-sm text-muted">{t(`areas.${area.id}.intro`)}</p>
          </div>
        </div>
      </section>

      <section>
        <h2 className="mb-1 text-lg font-semibold">{t("areas.howItWorks")}</h2>
        <p className="mb-5 text-sm text-muted">{t("areas.howItWorksHint")}</p>
        <ol className={`grid gap-4 md:grid-cols-2 ${steps.length >= 5 ? "xl:grid-cols-5" : steps.length === 4 ? "xl:grid-cols-4" : "xl:grid-cols-3"}`}>
          {steps.map((s, i) => {
            const allowed = visible(s);
            return (
              <li key={s.id} className="relative flex flex-col rounded-lg border border-line bg-surface p-4 shadow-card">
                {i < steps.length - 1 && (
                  <span aria-hidden className="absolute top-8 -right-4 z-10 hidden h-0.5 w-4 xl:block" style={{ background: `color-mix(in oklab, ${tint} 45%, transparent)` }} />
                )}
                <span
                  className="grid size-8 place-items-center rounded-full text-sm font-semibold text-white"
                  style={{ background: tint }}
                >
                  {i + 1}
                </span>
                <h3 className="mt-3 text-sm font-semibold">{t(`areas.${area.id}.steps.${s.id}.title`)}</h3>
                <p className="mt-1 flex-1 text-xs text-muted">{t(`areas.${area.id}.steps.${s.id}.text`)}</p>
                {allowed ? (
                  <Link to={s.to} className="mt-3 inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline">
                    {t(`areas.${area.id}.steps.${s.id}.action`)} <ArrowRight className="size-3.5" />
                  </Link>
                ) : (
                  <span className="mt-3 text-xs text-muted">{t("areas.askAdmin")}</span>
                )}
              </li>
            );
          })}
        </ol>
      </section>

      <section>
        <h2 className="mb-4 text-lg font-semibold">{t("areas.pages")}</h2>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          {area.pages.filter(visible).map((p) => (
            <Link
              key={p.to}
              to={p.to}
              className="group flex items-center justify-between rounded-lg border border-line bg-surface px-4 py-3 text-sm font-medium shadow-card hover:border-primary/40"
            >
              {t(p.label)}
              <ChevronRight className="size-4 text-muted transition-transform group-hover:translate-x-0.5 group-hover:text-primary" />
            </Link>
          ))}
        </div>
      </section>
    </div>
  );
}
