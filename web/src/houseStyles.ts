// The house styles that ship with FleetWarden (folders in branding/). Kudde is the
// default; an administrator picks another one under Administration > House style.
// Every style defines the same --fw-* tokens, scoped by <html data-style="...">.
import kuddeLogo from "../../branding/kudde/logo.svg";
import kuddeFavicon from "../../branding/kudde/favicon.svg";
import kuddeTokens from "../../branding/kudde/tokens.json";
import pulseLogo from "../../branding/pulse/logo.svg";
import pulseTokens from "../../branding/pulse/tokens.json";
import classicLogo from "../../branding/classic/logo.svg";
import classicTokens from "../../branding/classic/tokens.json";

export type HouseStyleKey = "kudde" | "pulse" | "classic";

type Colors = { primary: string; sidebar: string; background: string; surface: string; accent?: string; border?: string; ink?: string };

export type HouseStyle = {
  key: HouseStyleKey;
  name: string;
  logo: string;
  favicon: string;
  light: Colors;
  dark: Colors;
};

// The default style comes first: the style picker lists them in this order.
export const houseStyles: HouseStyle[] = [
  { key: "kudde", name: kuddeTokens.name, logo: kuddeLogo, favicon: kuddeFavicon, light: kuddeTokens.color.light, dark: kuddeTokens.color.dark },
  { key: "pulse", name: pulseTokens.name, logo: pulseLogo, favicon: pulseLogo, light: pulseTokens.color.light, dark: pulseTokens.color.dark },
  { key: "classic", name: "Classic", logo: classicLogo, favicon: classicLogo, light: classicTokens.color.light, dark: classicTokens.color.dark },
];

export const defaultStyle: HouseStyleKey = "kudde";

export function houseStyle(key: string | undefined): HouseStyle {
  return houseStyles.find((s) => s.key === key) ?? houseStyles[0];
}
