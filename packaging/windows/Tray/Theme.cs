using System;
using System.Windows;
using System.Windows.Media;
using Microsoft.Win32;

namespace FleetWarden.Tray
{
    // Kudde house style for every tray window: light and calm, violet accent
    // with mint for live state. Light or dark like the user's Windows apps,
    // unless the IT department chose one (Looks.Current.Theme). The accent
    // follows the server's branding colour or the self-service look; the
    // self-service menu takes the look's sidebar colour.
    public static class Theme
    {
        public const string DefaultAccent = "#6D4AFF", DefaultAccentDark = "#8B72FF";

        public static bool Dark
        {
            get
            {
                try
                {
                    using (var k = Registry.CurrentUser.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize"))
                        return k?.GetValue("AppsUseLightTheme") is int v && v == 0;
                }
                catch { return false; }
            }
        }

        // ForceDark is set by --dark and --light (demos and screenshots).
        public static bool? ForceDark;

        public static bool IsDark
        {
            get
            {
                if (ForceDark.HasValue) return ForceDark.Value;
                var t = Looks.Current?.Theme;
                if (t == "dark") return true;
                if (t == "light") return false;
                return Dark;
            }
        }

        public static Color Accent(string configured)
        {
            // The self-service look's colour wins for every tray window.
            if (TryColor(Looks.Current?.AccentColor, out var c)) return c;
            if (TryColor(configured, out c)) return c;
            return Hex(IsDark ? DefaultAccentDark : DefaultAccent);
        }

        public static void Apply(ResourceDictionary r, string accent)
        {
            var dark = IsDark;
            var a = Accent(accent);
            r["Surface"] = Brush(dark ? "#0E1222" : "#FFFFFF");
            r["Surface2"] = Brush(dark ? "#161B2E" : "#F3F4F8");
            r["Line"] = Brush(dark ? "#252B42" : "#E4E7EF");
            r["Fg"] = Brush(dark ? "#ECEEF6" : "#0B1020");
            r["Muted"] = Brush(dark ? "#9097B0" : "#5A6178");
            r["Track"] = Brush(dark ? "#252B42" : "#E4E7EF");
            r["Inner"] = Brush("#0B1020");
            r["Dots"] = Brush("#2EE6A8");
            r["Accent"] = Freeze(new SolidColorBrush(a));
            r["AccentSoft"] = Freeze(new SolidColorBrush(Color.FromArgb(dark ? (byte)0x40 : (byte)0x1F, a.R, a.G, a.B)));
            r["AccentGlow"] = Freeze(new SolidColorBrush(Color.FromArgb(0x59, a.R, a.G, a.B)));
            r["Success"] = Brush(dark ? "#2EE6A8" : "#0E9F74");
            r["Warning"] = Brush(dark ? "#FBB03B" : "#B86E00");
            r["Danger"] = Brush(dark ? "#FF5A6E" : "#E0314B");
            r["AccentFg"] = Freeze(new SolidColorBrush(Luminance(a) > 0.6 ? Hex("#0B1020") : Colors.White));
            ApplySidebar(r, Looks.Current?.SidebarColor, dark, a);
        }

        // ApplySidebar colours the self-service menu: the house style (a
        // light menu, or a deep one in dark mode), or the IT department's
        // colour with readable text on it.
        static void ApplySidebar(ResourceDictionary r, string configured, bool dark, Color accent)
        {
            Color bg;
            if (!TryColor(configured, out bg)) bg = Hex(dark ? "#090C18" : "#F7F8FB");
            var light = Luminance(bg) > 0.55;
            r["Sidebar"] = Freeze(new SolidColorBrush(bg));
            r["SidebarLine"] = Freeze(new SolidColorBrush(light ? Hex("#E4E7EF") : Mix(bg, Colors.White, 0.10)));
            r["SidebarStrong"] = Freeze(new SolidColorBrush(light ? Hex("#0B1020") : Colors.White));
            r["SidebarFg"] = Freeze(new SolidColorBrush(light ? Hex("#3A4157") : Mix(bg, Colors.White, 0.72)));
            r["SidebarActive"] = Freeze(new SolidColorBrush(light ? Mix(bg, accent, 0.12) : Mix(bg, Colors.White, 0.12)));
        }

        public static bool TryColor(string v, out Color c)
        {
            c = default(Color);
            if (string.IsNullOrWhiteSpace(v)) return false;
            try
            {
                c = (Color)ColorConverter.ConvertFromString(v.Trim());
                c.A = 255;
                return true;
            }
            catch (FormatException) { return false; }
        }

        static Color Mix(Color a, Color b, double t) => Color.FromRgb((byte)(a.R + (b.R - a.R) * t), (byte)(a.G + (b.G - a.G) * t), (byte)(a.B + (b.B - a.B) * t));

        static double Luminance(Color c) => (0.2126 * c.R + 0.7152 * c.G + 0.0722 * c.B) / 255.0;

        static Color Hex(string s) => (Color)ColorConverter.ConvertFromString(s);

        static SolidColorBrush Brush(string hex) => Freeze(new SolidColorBrush(Hex(hex)));

        static SolidColorBrush Freeze(SolidColorBrush b)
        {
            b.Freeze();
            return b;
        }
    }
}
