using System;
using System.Windows;
using System.Windows.Media;
using Microsoft.Win32;

namespace FleetWarden.Tray
{
    // Kudde house style (branding/kudde/tokens.json), light or dark like the
    // user's Windows apps. The accent follows the server's branding colour.
    public static class Theme
    {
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

        public static bool? ForceDark;

        static bool IsDark => ForceDark ?? Dark;

        public static Color Accent(string configured)
        {
            if (!string.IsNullOrWhiteSpace(configured))
            {
                try
                {
                    var c = (Color)ColorConverter.ConvertFromString(configured.Trim());
                    c.A = 255;
                    return c;
                }
                catch (FormatException) { }
            }
            return Hex(IsDark ? "#A28FFF" : "#6D4AFF");
        }

        public static void Apply(ResourceDictionary r, string accent)
        {
            var dark = IsDark;
            var a = Accent(accent);
            r["Surface"] = Brush(dark ? "#17181D" : "#FFFFFF");
            r["Surface2"] = Brush(dark ? "#1E1F26" : "#F0F2F7");
            r["Line"] = Brush(dark ? "#2A2B34" : "#E4E7EF");
            r["Fg"] = Brush(dark ? "#ECEDF3" : "#0B1020");
            r["Muted"] = Brush(dark ? "#9A9FB2" : "#5A6178");
            r["Track"] = Brush(dark ? "#2A2B34" : "#E4E7EF");
            r["Inner"] = Brush("#0B1020");
            r["Dots"] = Brush("#2EE6A8");
            r["Accent"] = Freeze(new SolidColorBrush(a));
            r["AccentSoft"] = Freeze(new SolidColorBrush(Color.FromArgb(dark ? (byte)0x40 : (byte)0x1F, a.R, a.G, a.B)));
            r["AccentGlow"] = Freeze(new SolidColorBrush(Color.FromArgb(0x59, a.R, a.G, a.B)));
            r["Success"] = Brush(dark ? "#2EE6A8" : "#08805C");
            r["Warning"] = Brush(dark ? "#F5B14C" : "#A15A00");
            r["Danger"] = Brush(dark ? "#FF7A57" : "#C93A14");
            // The tray keeps an ink menu (white product name on it); Kudde ink and graphite.
            r["Sidebar"] = Brush(dark ? "#101115" : "#0B1020");
            r["SidebarFg"] = Brush("#B4B8C7");
            r["SidebarActive"] = Brush(dark ? "#1E1F26" : "#1B2033");
            r["AccentFg"] = Freeze(new SolidColorBrush(Luminance(a) > 0.6 ? Hex("#0B1020") : Colors.White));
        }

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
