import { useTranslation } from "react-i18next";
import { useAuth } from "../auth";
import { AuthLayout } from "../components/AuthLayout";
import { TotpSetup } from "../components/TotpSetup";

// Shown when an administrator requires two-factor authentication and this
// local account has not set it up yet. Nothing else works until it is done.
export function ForceTotpSetup() {
  const { t } = useTranslation();
  const { setMe, logout } = useAuth();
  return (
    <AuthLayout
      title={t("totpRequired.title")}
      subtitle={t("totpRequired.subtitle")}
    >
      <TotpSetup onDone={setMe} />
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
