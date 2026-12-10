using System;
using System.Windows;
using System.Windows.Media;
using Microsoft.Win32;

namespace FleetWarden.Tray
{
    // Pulse house style (branding/pulse/tokens.json), light or dark like the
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
            return Hex(IsDark ? "#5B82FF" : "#2E5BFF");
        }

        public static void Apply(ResourceDictionary r, string accent)
        {
            var dark = IsDark;
            var a = Accent(accent);
            r["Surface"] = Brush(dark ? "#0E1424" : "#FFFFFF");
            r["Surface2"] = Brush(dark ? "#151D30" : "#EEF1F7");
            r["Line"] = Brush(dark ? "#222C43" : "#E2E7F0");
            r["Fg"] = Brush(dark ? "#E9EDF6" : "#0B1324");
            r["Muted"] = Brush(dark ? "#8B95AD" : "#5B6579");
            r["Track"] = Brush(dark ? "#222C43" : "#E2E7F0");
            r["Inner"] = Brush("#0A1122");
            r["Dots"] = Brush("#B6F23A");
            r["Accent"] = Freeze(new SolidColorBrush(a));
            r["AccentSoft"] = Freeze(new SolidColorBrush(Color.FromArgb(dark ? (byte)0x40 : (byte)0x1F, a.R, a.G, a.B)));
            r["AccentGlow"] = Freeze(new SolidColorBrush(Color.FromArgb(0x59, a.R, a.G, a.B)));
            r["Success"] = Brush(dark ? "#2BD492" : "#0F9F6E");
            r["Warning"] = Brush(dark ? "#FBB03B" : "#D97706");
            r["Danger"] = Brush(dark ? "#FF5A6E" : "#E5364B");
            r["Sidebar"] = Brush(dark ? "#050811" : "#0A1122");
            r["SidebarFg"] = Brush(dark ? "#9AA5BD" : "#AEB8CC");
            r["SidebarActive"] = Brush(dark ? "#141D33" : "#18233D");
            r["AccentFg"] = Freeze(new SolidColorBrush(Luminance(a) > 0.6 ? Hex("#0B1324") : Colors.White));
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
