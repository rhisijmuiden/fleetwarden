import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ShieldAlert } from "lucide-react";
import { useAuth } from "../auth";
import { TotpSetup } from "./TotpSetup";
import { Button, Modal } from "./ui";

const snoozeKey = (id: number) => `fw.totpBanner.snoozed.${id}`;

// A prominent, recurring recommendation for local accounts without two-factor
// authentication. "Remind me later" hides it for this browser session only, so
// it is back at the next sign-in until 2FA is on.
export function TotpBanner() {
  const { t } = useTranslation();
  const { me, setMe } = useAuth();
  const [snoozed, setSnoozed] = useState(() =>
    me ? sessionStorage.getItem(snoozeKey(me.id)) === "1" : false,
  );
  const [open, setOpen] = useState(false);
  if (!me || me.source !== "local" || me.totpEnabled || snoozed) return null;

  return (
    <>
      <section
        aria-labelledby="totp-banner-title"
        className="relative mb-6 overflow-hidden rounded-lg border border-warning/50 bg-gradient-to-r from-warning/15 via-warning/5 to-transparent p-5 shadow-sm"
      >
        <span
          aria-hidden
          className="absolute inset-y-0 left-0 w-1 bg-warning"
        />
        <div className="flex flex-col gap-4 sm:flex-row sm:items-center">
          <span className="grid size-11 shrink-0 place-items-center rounded-full bg-warning/20 text-warning">
            <ShieldAlert className="size-6" />
          </span>
          <div className="min-w-0 flex-1">
            <h2 id="totp-banner-title" className="font-semibold tracking-tight">
              {t("totpAdvice.title")}
            </h2>
            <p className="mt-1 text-sm text-fg/80">
              {me.role === "administrator"
                ? t("totpAdvice.bannerAdmin")
                : t("totpAdvice.banner")}
            </p>
          </div>
          <div className="flex shrink-0 flex-wrap gap-2">
            <Button onClick={() => setOpen(true)}>
              {t("totpAdvice.setUpNow")}
            </Button>
            <Button
              variant="ghost"
              onClick={() => {
                sessionStorage.setItem(snoozeKey(me.id), "1");
                setSnoozed(true);
              }}
            >
              {t("totpAdvice.remindLater")}
            </Button>
          </div>
        </div>
      </section>
      <Modal
        open={open}
        onClose={() => setOpen(false)}
        title={t("profile.totpSetup")}
      >
        {open && (
          <TotpSetup
            onDone={(next) => {
              setMe(next);
              setOpen(false);
            }}
          />
        )}
      </Modal>
    </>
  );
}
