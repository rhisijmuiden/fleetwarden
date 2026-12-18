using System;
using System.IO;
using System.Runtime.Serialization.Json;
using System.Windows.Media.Imaging;

namespace FleetWarden.Tray
{
    // Looks keeps the self-service look the IT department set up: the tray
    // remembers it per user (%LOCALAPPDATA%\FleetWarden\look.json and the
    // logo next to it), so the language, colours and logo are right from the
    // start, before the server answered.
    public static class Looks
    {
        public static SelfServiceLook Current;
        static BitmapSource logo;
        static string logoRev;

        static string Dir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "FleetWarden");
        static string LookFile => Path.Combine(Dir, "look.json");
        static string LogoFile => Path.Combine(Dir, "look-logo.bin");

        // LogoRev is the revision of the logo the tray has, for the request.
        public static string LogoRev => logo != null ? logoRev : null;

        public static BitmapSource Logo => logo;

        // Load reads the saved look; a missing or broken file is no look.
        public static void Load()
        {
            try
            {
                if (!File.Exists(LookFile)) return;
                using (var f = File.OpenRead(LookFile))
                    Current = (SelfServiceLook)new DataContractJsonSerializer(typeof(SelfServiceLook)).ReadObject(f);
                ApplyLanguage(Current);
                if (!string.IsNullOrEmpty(Current?.LogoRev) && File.Exists(LogoFile))
                    SetLogo(File.ReadAllBytes(LogoFile), Current.LogoRev);
            }
            catch (Exception) { Current = null; }
        }

        // Update takes the look of a catalog. It reports whether the language
        // changed, so open windows can be rebuilt in the new language.
        public static bool Update(SelfServiceCatalog c, bool save = true)
        {
            var look = c?.Look;
            if (look == null) return false; // a server without looks: keep what we know
            look.AccentColor = c.AccentColor;
            if (string.IsNullOrEmpty(look.LogoRev))
            {
                logo = null;
                logoRev = null;
            }
            else if (!string.IsNullOrEmpty(look.Logo))
            {
                try { SetLogo(Convert.FromBase64String(look.Logo), look.LogoRev); if (save) Write(LogoFile, Convert.FromBase64String(look.Logo)); }
                catch (Exception) { logo = null; }
            }
            look.Logo = null; // kept as a file, not in look.json
            var was = Strings.Dutch;
            Current = look;
            ApplyLanguage(look);
            if (save)
            {
                try
                {
                    using (var ms = new MemoryStream())
                    {
                        new DataContractJsonSerializer(typeof(SelfServiceLook)).WriteObject(ms, look);
                        Write(LookFile, ms.ToArray());
                    }
                }
                catch (Exception) { }
            }
            return was != Strings.Dutch;
        }

        static void ApplyLanguage(SelfServiceLook l)
        {
            if (l?.Language == "nl") Strings.Dutch = true;
            else if (l?.Language == "en") Strings.Dutch = false;
            else Strings.Dutch = Strings.WindowsDutch;
        }

        static void SetLogo(byte[] data, string rev)
        {
            var img = new BitmapImage();
            using (var ms = new MemoryStream(data))
            {
                img.BeginInit();
                img.CacheOption = BitmapCacheOption.OnLoad;
                img.StreamSource = ms;
                img.EndInit();
            }
            img.Freeze();
            logo = img;
            logoRev = rev;
        }

        static void Write(string path, byte[] data)
        {
            Directory.CreateDirectory(Dir);
            var tmp = path + ".tmp";
            File.WriteAllBytes(tmp, data);
            if (File.Exists(path)) File.Delete(path);
            File.Move(tmp, path);
        }

        // SafeLink is the contact link if the shell may open it: web pages,
        // e-mail and phone only, never a file or program.
        public static Uri SafeLink(string v)
        {
            if (string.IsNullOrWhiteSpace(v) || !Uri.TryCreate(v.Trim(), UriKind.Absolute, out var u)) return null;
            switch (u.Scheme)
            {
                case "https":
                case "http":
                    return string.IsNullOrEmpty(u.Host) ? null : u;
                case "mailto":
                case "tel":
                    return u;
                default:
                    return null;
            }
        }
    }
}
