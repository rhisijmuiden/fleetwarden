import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { get, type Branding } from "./api";
import { defaultStyle, houseStyle } from "./houseStyles";

type BrandingState = {
  branding: Branding;
  logoUrl: string;
  reload: () => void;
};

const fallback: Branding = {
  productName: "FleetWarden",
  primaryColor: "",
  primaryColorDark: "",
  sidebarColor: "",
  style: defaultStyle,
  hasLogo: false,
  hasFavicon: false,
  revision: 0,
};

const BrandingContext = createContext<BrandingState>({ branding: fallback, logoUrl: houseStyle(defaultStyle).logo, reload: () => {} });

// Mixes a hex colour with black (amount > 0) or white (amount < 0).
export function shade(hex: string, amount: number): string {
  const n = parseInt(hex.slice(1), 16);
  const target = amount > 0 ? 0 : 255;
  const a = Math.abs(amount);
  const ch = (v: number) => Math.round(v + (target - v) * a);
  const r = ch((n >> 16) & 255);
  const g = ch((n >> 8) & 255);
  const b = ch(n & 255);
  return `#${((1 << 24) | (r << 16) | (g << 8) | b).toString(16).slice(1)}`;
}

// Picks black or white text for a background colour (WCAG relative luminance).
export function contrastText(hex: string): string {
  const n = parseInt(hex.slice(1), 16);
  const lin = (c: number) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  const l = 0.2126 * lin((n >> 16) & 255) + 0.7152 * lin((n >> 8) & 255) + 0.0722 * lin(n & 255);
  return l > 0.4 ? "#0f1729" : "#ffffff";
}

function applyBranding(b: Branding) {
  const hs = houseStyle(b.style);
  document.documentElement.dataset.style = hs.key;
  // White-label colours override the tokens of the chosen house style (branding/<style>/theme.css).
  // The [data-style] selectors make them at least as specific as the style's own rules; this
  // <style> element comes last in <head>, so it wins.
  let css = "";
  if (b.primaryColor) {
    css += `:root[data-style]{--fw-primary:${b.primaryColor};--fw-primary-hover:${shade(b.primaryColor, 0.15)};--fw-primary-contrast:${contrastText(b.primaryColor)}}`;
  }
  const dark = b.primaryColorDark || b.primaryColor;
  if (dark) {
    css += `:root[data-style][data-theme="dark"]{--fw-primary:${dark};--fw-primary-hover:${shade(dark, -0.15)};--fw-primary-contrast:${contrastText(dark)}}`;
  }
  if (b.sidebarColor) {
    // The menu text follows the colour: light text on a dark menu, ink on a light one.
    const fg = contrastText(b.sidebarColor);
    const darkMenu = fg === "#ffffff";
    css += `:root[data-style],:root[data-style][data-theme="dark"]{--fw-sidebar:${b.sidebarColor};--fw-sidebar-active:${shade(b.sidebarColor, darkMenu ? -0.12 : 0.06)};--fw-sidebar-text:${darkMenu ? "#d5d9e3" : "#3d4459"};--fw-sidebar-active-text:${fg}}`;
  }
  let style = document.getElementById("fw-branding") as HTMLStyleElement | null;
  if (!style) {
    style = document.createElement("style");
    style.id = "fw-branding";
    document.head.appendChild(style);
  }
  style.textContent = css;
  document.title = b.productName;
  const icon = b.hasFavicon ? `/api/v1/branding/favicon?v=${b.revision}` : b.hasLogo ? `/api/v1/branding/logo?v=${b.revision}` : hs.favicon;
  document.querySelector<HTMLLinkElement>("#favicon")?.setAttribute("href", icon);
}

export function BrandingProvider({ children }: { children: ReactNode }) {
  const [branding, setBranding] = useState<Branding>(fallback);
  const reload = useCallback(() => {
    get<Branding>("/branding")
      .then((b) => {
        setBranding(b);
        applyBranding(b);
      })
      .catch(() => applyBranding(fallback));
  }, []);
  useEffect(reload, [reload]);
  const value = useMemo(() => ({ branding, reload, logoUrl: branding.hasLogo ? `/api/v1/branding/logo?v=${branding.revision}` : houseStyle(branding.style).logo }), [branding, reload]);
  return <BrandingContext.Provider value={value}>{children}</BrandingContext.Provider>;
}

export const useBranding = () => useContext(BrandingContext);
