import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useAuth } from "../auth";
import { AuthLayout } from "../components/AuthLayout";
import { PasswordForm } from "../components/PasswordForm";
import { TotpSetup } from "../components/TotpSetup";
import { Alert, Button } from "../components/ui";
import type { Me } from "../api";

// First sign-in: a new password is required; setting up TOTP is offered after that.
export function ForcePasswordChange() {
  const { t } = useTranslation();
  const { me, setMe, logout } = useAuth();
  const [changed, setChanged] = useState<Me | null>(null);
  const [setupTotp, setSetupTotp] = useState(false);

  if (changed) {
    return (
      <AuthLayout
        title={t("firstLogin.totpTitle")}
        subtitle={t("firstLogin.totpSubtitle")}
      >
        {setupTotp ? (
          <TotpSetup onDone={setMe} />
        ) : (
          <div className="space-y-4">
            <Alert tone="warning" title={t("totpAdvice.title")}>
              {t("totpAdvice.firstLogin")}
            </Alert>
            <div className="flex flex-col gap-2">
              <Button onClick={() => setSetupTotp(true)}>
                {t("firstLogin.setupTotp")}
              </Button>
              <Button
                className="w-full"
                variant="secondary"
                onClick={() => setMe(changed)}
              >
                {t("firstLogin.skip")}
              </Button>
            </div>
            <p className="text-xs text-muted">{t("totpAdvice.later")}</p>
          </div>
        )}
      </AuthLayout>
    );
  }

  return (
    <AuthLayout
      title={t("firstLogin.title")}
      subtitle={t("firstLogin.subtitle", { user: me?.username })}
    >
      <PasswordForm
        submitLabel={t("firstLogin.submit")}
        // When 2FA is required, App shows the mandatory set-up next.
        onDone={(next) =>
          next.source === "local" && !next.totpEnabled && !next.totpRequired
            ? setChanged(next)
            : setMe(next)
        }
      />
      <button
        type="button"
        onClick={() => void logout()}
        className="mt-4 text-sm text-muted hover:text-fg"
      >
        {t("app.signOut")}
      </button>
    </AuthLayout>
  );
}
