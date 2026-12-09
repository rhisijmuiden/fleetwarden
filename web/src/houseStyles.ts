// The house styles that ship with FleetWarden (folders in branding/). Pulse is the
// default; an administrator picks another one under Administration > House style.
// Every style defines the same --fw-* tokens, scoped by <html data-style="...">.
import pulseLogo from "../../branding/pulse/logo.svg";
import pulseTokens from "../../branding/pulse/tokens.json";
import ijmondLogo from "../../branding/ijmond360/logo.svg";
import ijmondTokens from "../../branding/ijmond360/tokens.json";
import classicLogo from "../../branding/classic/logo.svg";
import classicTokens from "../../branding/classic/tokens.json";

export type HouseStyleKey = "pulse" | "ijmond360" | "classic";

type Colors = { primary: string; sidebar: string; background: string; surface: string; accent?: string };

export type HouseStyle = {
  key: HouseStyleKey;
  name: string;
  logo: string;
  light: Colors;
  dark: Colors;
};

export const houseStyles: HouseStyle[] = [
  { key: "pulse", name: pulseTokens.name, logo: pulseLogo, light: pulseTokens.color.light, dark: pulseTokens.color.dark },
  { key: "ijmond360", name: ijmondTokens.name, logo: ijmondLogo, light: ijmondTokens.color.light, dark: ijmondTokens.color.dark },
  { key: "classic", name: "Classic", logo: classicLogo, light: classicTokens.color.light, dark: classicTokens.color.dark },
];

export const defaultStyle: HouseStyleKey = "pulse";

export function houseStyle(key: string | undefined): HouseStyle {
  return houseStyles.find((s) => s.key === key) ?? houseStyles[0];
}
