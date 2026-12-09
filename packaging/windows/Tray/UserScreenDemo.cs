using System;
using System.Globalization;
using System.Windows;
using System.Windows.Threading;

namespace FleetWarden.Tray
{
    // UserScreenDemo shows the progress screen, an activity notification or
    // the restart plan with example data (--demo), or saves it as an image.
    static class UserScreenDemo
    {
        public static int Run(Application app, string kind, string screenshot)
        {
            var nl = Strings.Dutch;
            var now = DateTime.UtcNow;
            string Iso(DateTime t) => t.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", CultureInfo.InvariantCulture);
            Window w;
            var margin = 32;
            switch (kind)
            {
                case "activity":
                case "activity-done":
                    w = new ActivityToast(new ActivityNote
                    {
                        Id = "demo", Kind = "software", Action = "install", Name = "Microsoft Teams", ProductName = "FleetWarden",
                        State = kind == "activity" ? ActivityNote.Running : ActivityNote.Done,
                    }, animate: screenshot == null);
                    break;
                case "restart-ask":
                case "restart-warn":
                case "restart-final":
                    var phase = kind.Substring("restart-".Length);
                    var by = now.AddHours(phase == RestartPlan.Ask ? 12 : 9);
                    var at = phase == RestartPlan.Ask ? by : phase == RestartPlan.Warn ? now.AddMinutes(30) : now.AddMinutes(4).AddSeconds(37);
                    var plan = new RestartPlan { Id = "demo", Phase = phase, At = Iso(at), By = Iso(by), WarnMinutes = 30, FinalMinutes = 5, Updates = 3, ProductName = "FleetWarden" };
                    w = new RestartWindow(plan, () => Console.WriteLine("now"), t => Console.WriteLine("at " + Iso(t)), () => Console.WriteLine("ack"), animate: screenshot == null);
                    break;
                default:
                    var p = new ProgressState
                    {
                        Id = "demo", Mode = kind == "progress" ? ProgressState.Window : ProgressState.Fullscreen, Lock = kind == "progress-lock",
                        Phase = ProgressState.Installing, Percent = 63.4, Index = 2, Total = 3, Updates = 3, EtaSeconds = 11 * 60, RebootLikely = true,
                        Title = nl ? "2026-12 Cumulatieve update voor Windows 11 versie 25H2 (KB5072033)" : "2026-12 Cumulative Update for Windows 11 Version 25H2 (KB5072033)",
                        StartedAt = Iso(now.AddMinutes(-14)), ProductName = "FleetWarden",
                    };
                    if (kind == "progress-done")
                    {
                        p.Phase = ProgressState.Done; p.Percent = 100; p.Installed = 3; p.RebootRequired = true; p.EtaSeconds = 0;
                    }
                    if (p.Mode == ProgressState.Fullscreen && screenshot != null)
                    {
                        ProgressWindow.DemoBounds = new Rect(0, 0, 1440, 900);
                        margin = 0;
                    }
                    w = new ProgressWindow(p, animate: screenshot == null);
                    break;
            }
            w.Closed += (s, e) => app.Shutdown();
            var code = 0;
            if (screenshot != null)
            {
                w.ContentRendered += (s, e) => app.Dispatcher.BeginInvoke(DispatcherPriority.ApplicationIdle, new Action(() =>
                {
                    try { Program.Save(w, screenshot, margin); }
                    catch (Exception ex) { Console.Error.WriteLine(ex); code = 1; }
                    switch (w)
                    {
                        case ProgressWindow pw: pw.CloseQuietly(); break;
                        case RestartWindow rw: rw.CloseQuietly(); break;
                        case ActivityToast at: at.CloseQuietly(); break;
                    }
                }));
            }
            w.Show();
            app.Run();
            return code;
        }
    }
}
