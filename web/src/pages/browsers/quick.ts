import { Blocks, Cookie, Home, LayoutGrid, Lock, Search, Star, type LucideIcon } from "lucide-react";
import type { ManagedBrowser, BrowserPolicyValue } from "../../api";

// The quick setup groups the policies most profiles need. Each section
// lists policy names per browser; names that are missing from the catalog
// are skipped.
export type QuickSection = { key: string; icon: LucideIcon; policies: Record<ManagedBrowser, string[]> };

export const quickSections: QuickSection[] = [
  {
    key: "startup",
    icon: Home,
    policies: {
      edge: ["RestoreOnStartup", "RestoreOnStartupURLs", "HomepageLocation", "HomepageIsNewTabPage", "ShowHomeButton", "NewTabPageLocation"],
      chrome: ["RestoreOnStartup", "RestoreOnStartupURLs", "HomepageLocation", "HomepageIsNewTabPage", "ShowHomeButton", "NewTabPageLocation"],
    },
  },
  {
    key: "favorites",
    icon: Star,
    policies: {
      edge: ["FavoritesBarEnabled", "ManagedFavorites"],
      chrome: ["BookmarkBarEnabled", "ManagedBookmarks"],
    },
  },
  {
    key: "quicklinks",
    icon: LayoutGrid,
    policies: {
      edge: ["NewTabPageManagedQuickLinks", "NewTabPageQuickLinksEnabled", "NewTabPageContentEnabled"],
      chrome: ["NTPShortcuts"],
    },
  },
  {
    key: "cookies",
    icon: Cookie,
    policies: {
      edge: ["BlockThirdPartyCookies", "DefaultCookiesSetting", "CookiesAllowedForUrls", "CookiesBlockedForUrls", "CookiesSessionOnlyForUrls", "TrackingPrevention", "ClearBrowsingDataOnExit"],
      chrome: ["BlockThirdPartyCookies", "DefaultCookiesSetting", "CookiesAllowedForUrls", "CookiesBlockedForUrls", "CookiesSessionOnlyForUrls"],
    },
  },
  {
    key: "extensions",
    icon: Blocks,
    policies: {
      edge: ["ExtensionInstallForcelist", "ExtensionInstallBlocklist", "ExtensionInstallAllowlist"],
      chrome: ["ExtensionInstallForcelist", "ExtensionInstallBlocklist", "ExtensionInstallAllowlist"],
    },
  },
  {
    key: "search",
    icon: Search,
    policies: {
      edge: ["DefaultSearchProviderEnabled", "DefaultSearchProviderName", "DefaultSearchProviderSearchURL"],
      chrome: ["DefaultSearchProviderEnabled", "DefaultSearchProviderName", "DefaultSearchProviderSearchURL"],
    },
  },
  {
    key: "security",
    icon: Lock,
    policies: {
      edge: ["SmartScreenEnabled", "PasswordManagerEnabled", "BrowserSignin", "SyncDisabled", "InPrivateModeAvailability", "DeveloperToolsAvailability", "URLBlocklist", "HideFirstRunExperience"],
      chrome: ["SafeBrowsingProtectionLevel", "PasswordManagerEnabled", "BrowserSignin", "SyncDisabled", "IncognitoModeAvailability", "DeveloperToolsAvailability", "URLBlocklist", "PromotionsEnabled"],
    },
  },
];

// Policies that get a link editor instead of raw JSON.
export const linkPolicies: Record<string, "bookmarks" | "edgeQuickLinks" | "chromeShortcuts"> = {
  ManagedFavorites: "bookmarks",
  ManagedBookmarks: "bookmarks",
  NewTabPageManagedQuickLinks: "edgeQuickLinks",
  NTPShortcuts: "chromeShortcuts",
};

const m = (value: unknown): BrowserPolicyValue => ({ value, level: "mandatory" });
const r = (value: unknown): BrowserPolicyValue => ({ value, level: "recommended" });

// Starting points for a new profile.
export const templates: Record<"empty" | "business", Record<ManagedBrowser, Record<string, BrowserPolicyValue>>> = {
  empty: { edge: {}, chrome: {} },
  business: {
    edge: {
      BlockThirdPartyCookies: m(true),
      SmartScreenEnabled: m(true),
      HideFirstRunExperience: m(true),
      FavoritesBarEnabled: r(true),
      ShowHomeButton: r(true),
      PasswordManagerEnabled: r(false),
      TrackingPrevention: m(2),
    },
    chrome: {
      BlockThirdPartyCookies: m(true),
      SafeBrowsingProtectionLevel: m(1),
      PromotionsEnabled: m(false),
      BookmarkBarEnabled: r(true),
      ShowHomeButton: r(true),
      PasswordManagerEnabled: r(false),
    },
  },
};

// The vendor's documentation of a policy.
export function docsURL(browser: ManagedBrowser, name: string): string {
  return browser === "edge"
    ? `https://learn.microsoft.com/deployedge/microsoft-edge-browser-policies/${name.toLowerCase()}`
    : `https://chromeenterprise.google/policies/#${name}`;
}
