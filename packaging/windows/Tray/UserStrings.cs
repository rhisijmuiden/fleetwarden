using System;
using System.Globalization;

namespace FleetWarden.Tray
{
    // English and Dutch texts of the progress screen, the activity
    // notifications and the restart plan (Strings.Dutch picks the language).
    public static class UText
    {
        static string T(string en, string nl) => Strings.Dutch ? nl : en;

        public static string Product(string name) => string.IsNullOrWhiteSpace(name) ? "FleetWarden" : name.Trim();
        public static string ManagedBy(string name) => T($"{Product(name)} · managed by your IT department", $"{Product(name)} · beheerd door je IT-afdeling");

        // ---- progress screen ----

        public static string ProgressHeading(ProgressState p)
        {
            if (p.Phase == ProgressState.Done) return p.FailedCount > 0 ? T("Updates installed, some failed", "Updates geïnstalleerd, een deel mislukt") : T("Updates installed", "Updates geïnstalleerd");
            if (p.Phase == ProgressState.Failed) return T("The updates could not be installed", "De updates konden niet worden geïnstalleerd");
            return T("Your computer is being updated", "Je computer wordt bijgewerkt");
        }

        public static string ProgressSub(ProgressState p)
        {
            if (p.Phase == ProgressState.Done)
                return p.RebootRequired
                    ? T("A restart is needed to finish. You choose when.", "Er is een herstart nodig om af te ronden. Jij kiest wanneer.")
                    : T("Everything is up to date. You can carry on.", "Alles is bijgewerkt. Je kunt verder.");
            if (p.Phase == ProgressState.Failed) return T("Your IT department has been informed. You can carry on working.", "Je IT-afdeling is op de hoogte. Je kunt gewoon verder werken.");
            return p.Lock
                ? T("Please wait and keep the computer on. This screen closes by itself when it is done.", "Even geduld en laat de computer aan staan. Dit scherm sluit vanzelf als het klaar is.")
                : T("Keep the computer on. You can keep working; it may be a little slower.", "Laat de computer aan staan. Je kunt doorwerken; het kan iets trager zijn.");
        }

        public static string Phase(string phase)
        {
            switch (phase)
            {
                case ProgressState.Preparing: return T("Preparing", "Voorbereiden");
                case ProgressState.Downloading: return T("Downloading", "Downloaden");
                case ProgressState.Installing: return T("Installing", "Installeren");
                case ProgressState.Drivers: return T("Drivers and firmware", "Drivers en firmware");
                case ProgressState.Done: return T("Done", "Klaar");
                case ProgressState.Failed: return T("Failed", "Mislukt");
            }
            return phase ?? "";
        }

        public static string Step(ProgressState p)
        {
            if (p.Finished)
                return p.FailedCount > 0
                    ? T($"{p.Installed} installed, {p.FailedCount} failed", $"{p.Installed} geïnstalleerd, {p.FailedCount} mislukt")
                    : (p.Installed == 1 ? T("1 update installed", "1 update geïnstalleerd") : T($"{p.Installed} updates installed", $"{p.Installed} updates geïnstalleerd"));
            var n = p.Total > 0 ? p.Total : Math.Max(p.Updates, 1);
            var counter = p.Index > 0 ? T($"Update {p.Index} of {n}", $"Update {p.Index} van {n}") : (n == 1 ? T("1 update", "1 update") : T($"{n} updates", $"{n} updates"));
            return string.IsNullOrWhiteSpace(p.Title) ? counter : counter + " · " + p.Title.Trim();
        }

        public static string Eta(ProgressState p)
        {
            if (p.Finished) return "";
            if (p.EtaSeconds <= 0) return T("Estimating time left…", "Resterende tijd berekenen…");
            var m = (int)Math.Ceiling(p.EtaSeconds / 60.0);
            if (m <= 1) return T("Less than a minute left", "Nog minder dan een minuut");
            if (m < 60) return T($"About {m} minutes left", $"Nog ongeveer {m} minuten");
            var h = m / 60; var r = m % 60;
            return r == 0 ? T($"About {h} h left", $"Nog ongeveer {h} uur") : T($"About {h} h {r} min left", $"Nog ongeveer {h} uur en {r} min");
        }

        public static string RebootNote(ProgressState p) => p.Finished ? "" : p.RebootLikely
            ? T("A restart will be needed afterwards. It will not happen without warning: you choose when.", "Daarna is een herstart nodig. Dat gebeurt niet zomaar: jij kiest wanneer.")
            : T("No restart expected.", "Er wordt geen herstart verwacht.");

        public static string Minimize => T("Continue working", "Verder werken");
        public static string Expand => T("Full screen", "Volledig scherm");
        public static string Close => T("Close", "Sluiten");
        public static string HideWindow => T("Hide", "Verbergen");
        public static string ShowProgress => T("Show update progress", "Voortgang updates tonen");
        public static string Locked => T("This screen stays until the update is done", "Dit scherm blijft staan tot de update klaar is");
        public static string Percent(double p) => Math.Floor(p).ToString("0", CultureInfo.InvariantCulture) + "%";
        public static string TrayProgress(ProgressState p) => T($"Updating: {Percent(p.Percent)}", $"Bijwerken: {Percent(p.Percent)}");

        // ---- activity notifications ----

        public static string ActivityTitle(ActivityNote a)
        {
            var name = string.IsNullOrWhiteSpace(a.Name) ? T("A program", "Een programma") : a.Name.Trim();
            if (a.Kind == "updates")
            {
                var n = Math.Max(a.Count, 1);
                switch (a.State)
                {
                    case ActivityNote.Running: return n == 1 ? T("Installing 1 update", "1 update wordt geïnstalleerd") : T($"Installing {n} updates", $"{n} updates worden geïnstalleerd");
                    case ActivityNote.Done: return T("Updates installed", "Updates geïnstalleerd");
                    default: return T("Updates could not be installed", "Updates konden niet worden geïnstalleerd");
                }
            }
            var remove = a.Action == "uninstall";
            switch (a.State)
            {
                case ActivityNote.Running: return remove ? T($"Removing {name}", $"{name} wordt verwijderd") : T($"Installing {name}", $"{name} wordt geïnstalleerd");
                case ActivityNote.Done: return remove ? T($"{name} removed", $"{name} verwijderd") : T($"{name} is ready", $"{name} is klaar voor gebruik");
                default: return remove ? T($"{name} could not be removed", $"{name} kon niet worden verwijderd") : T($"{name} could not be installed", $"{name} kon niet worden geïnstalleerd");
            }
        }

        public static string ActivityBody(ActivityNote a)
        {
            switch (a.State)
            {
                case ActivityNote.Running: return T("Your IT department is working on this computer. You can keep working.", "Je IT-afdeling is bezig op deze computer. Je kunt gewoon doorwerken.");
                case ActivityNote.Done: return a.Kind == "updates" ? T("This computer is up to date.", "Deze computer is weer bij.") : (a.Action == "uninstall" ? T("The program has been removed.", "Het programma is verwijderd.") : T("You can find it in the Start menu.", "Je vindt het in het Startmenu."));
                default: return T("Your IT department has been informed.", "Je IT-afdeling is op de hoogte.");
            }
        }

        // ---- restart plan ----

        public static string Clock(DateTime utc)
        {
            var local = utc.ToLocalTime();
            var time = local.ToString("HH:mm", CultureInfo.InvariantCulture);
            if (local.Date == DateTime.Now.Date) return time;
            if (local.Date == DateTime.Now.Date.AddDays(1)) return T($"tomorrow {time}", $"morgen {time}");
            return local.ToString(Strings.Dutch ? "ddd d MMM HH:mm" : "ddd d MMM HH:mm", Strings.Dutch ? new CultureInfo("nl-NL") : new CultureInfo("en-GB"));
        }

        // When reads "at 15:23", "tomorrow at 00:23" or "on Fri 11 Dec at 00:23".
        public static string When(DateTime utc)
        {
            var local = utc.ToLocalTime();
            var time = local.ToString("HH:mm", CultureInfo.InvariantCulture);
            if (local.Date == DateTime.Now.Date) return T($"at {time}", $"om {time}");
            if (local.Date == DateTime.Now.Date.AddDays(1)) return T($"tomorrow at {time}", $"morgen om {time}");
            var day = local.ToString("ddd d MMM", Strings.Dutch ? new CultureInfo("nl-NL") : new CultureInfo("en-GB"));
            return T($"on {day} at {time}", $"op {day} om {time}");
        }

        public static string In(TimeSpan d)
        {
            var m = (int)Math.Round(Math.Max(d.TotalMinutes, 0));
            if (m < 60) return T($"{m} min", $"{m} min");
            var h = m / 60; var r = m % 60;
            if (r == 0) return T(h == 1 ? "1 hour" : $"{h} hours", $"{h} uur");
            return T($"{h} h {r} min", $"{h} uur {r} min");
        }

        public static string AskTitle => T("Restart needed to finish the updates", "Herstart nodig om de updates af te ronden");
        public static string AskBody(RestartPlan p) => T(
            $"Choose when it suits you. Your computer restarts {When(p.ByTime)} at the latest.",
            $"Kies een moment dat jou uitkomt. Uiterlijk {When(p.ByTime)} wordt je computer opnieuw opgestart.");
        public static string Pick => T("Restart at", "Herstarten om");
        public static string Choice(DateTime at, bool latest) => latest
            ? T($"At the latest ({Clock(at)})", $"Zo laat mogelijk ({Clock(at)})")
            : T($"In {In(at - DateTime.UtcNow)} ({Clock(at)})", $"Over {In(at - DateTime.UtcNow)} ({Clock(at)})");
        public static string Schedule => T("Schedule", "Inplannen");
        public static string RestartNow => T("Restart now", "Nu herstarten");
        public static string Later => T("Later", "Later");
        public static string Dismiss => T("OK", "OK");
        public static string WarnTitle(RestartPlan p) => T($"Your computer restarts {When(p.AtTime)}", $"Je computer herstart {When(p.AtTime)}");
        public static string WarnBody(RestartPlan p) => T(
            $"That is in {In(p.AtTime - DateTime.UtcNow)}. Save your work and close your programs in time.",
            $"Dat is over {In(p.AtTime - DateTime.UtcNow)}. Sla je werk op en sluit op tijd je programma's.");
        public static string FinalTitle => T("Attention: your computer restarts soon", "Let op: je computer herstart zo");
        public static string FinalBody => T("Save your work now. The restart can no longer be postponed.", "Sla je werk nu op. De herstart kan niet meer worden uitgesteld.");
        public static string Countdown => T("Restarting in", "Herstart over");
        public static string Postpone => T("Postpone", "Uitstellen");
        public static string TrayPlanned(RestartPlan p) => T($"Restart planned {When(p.AtTime)}", $"Herstart gepland {When(p.AtTime)}");
        public static string TrayRestartNow => T("Restart now to finish updates", "Nu herstarten om updates af te ronden");
        public static string TrayChange => T("Change restart time…", "Herstarttijd wijzigen…");
    }
}
