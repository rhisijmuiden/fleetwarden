using System;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Globalization;
using System.IO;
using System.IO.Pipes;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using System.Windows.Threading;
using Forms = System.Windows.Forms;

namespace FleetWarden.Tray
{
    public static class Program
    {
        // FleetWardenTray.exe                 runs in the tray (started at logon and by the agent)
        // FleetWardenTray.exe --demo [install|reboot|restart|shutdown|browser|remote|banner] [--lang en|nl] [--dark] [--screenshot file.png]
        //                                     shows an example pop-up, or saves it as an image
        // FleetWardenTray.exe --demo progress|progress-full|progress-lock|progress-done|activity|activity-done|restart-ask|restart-warn|restart-final ...
        //                                     the progress screen, activity notifications and restart plan with example data
        // FleetWardenTray.exe --demo selfservice [--page software|updates|help] [--look acme] ...
        //                                     the self-service window with example data, in the house style
        //                                     or as an IT department set it up (own colours, texts and logo)
        // FleetWardenTray.exe --pipe name     uses another pipe (tests); its server need not be a service
        [STAThread]
        public static int Main(string[] args)
        {
            string demo = null, screenshot = null, pipe = null, ssPage = null, look = null;
            for (var i = 0; i < args.Length; i++)
            {
                var next = i + 1 < args.Length && !args[i + 1].StartsWith("--") ? args[i + 1] : null;
                switch (args[i])
                {
                    case "--demo": demo = next ?? Prompt.Install; if (next != null) i++; break;
                    case "--lang": Strings.Dutch = Strings.WindowsDutch = next == "nl"; if (next != null) i++; break;
                    case "--dark": Theme.ForceDark = true; break;
                    case "--light": Theme.ForceDark = false; break;
                    case "--pipe": pipe = next; if (next != null) i++; break;
                    case "--screenshot": screenshot = next; if (next != null) i++; break;
                    case "--page": ssPage = next; if (next != null) i++; break;
                    case "--look": look = next; if (next != null) i++; break;
                }
            }

            var app = new Application { ShutdownMode = ShutdownMode.OnExplicitShutdown };
            if (demo == null)
            {
                // A glitch in a pop-up must not take the tray away from the
                // user: report it and keep running.
                app.DispatcherUnhandledException += (s, e) => { Crash.Report(e.Exception, false); e.Handled = true; };
                AppDomain.CurrentDomain.UnhandledException += (s, e) => Crash.Report(e.ExceptionObject as Exception, true);
            }
            if (demo == "selfservice") return SelfServiceDemo.Run(app, ssPage, look, screenshot);
            if (demo == "chat") return ChatDemo(app, screenshot);
            if (demo != null && (demo.StartsWith("progress") || demo.StartsWith("activity") || demo.StartsWith("restart-"))) return UserScreenDemo.Run(app, demo, screenshot);
            if (demo != null) return Demo(app, demo, screenshot);

            using (var single = new Mutex(true, @"Local\FleetWarden.Tray" + (pipe == null ? "" : "." + pipe), out var first))
            {
                if (!first) return 0;
                using (var tray = new TrayController(app.Dispatcher, pipe))
                {
                    tray.Start();
                    app.Run();
                }
            }
            return 0;
        }

        static int Demo(Application app, string kind, string screenshot)
        {
            var remote = kind == Prompt.Remote || kind == "banner";
            var p = new Prompt
            {
                Id = "demo", Kind = kind == Prompt.Reboot || kind == Prompt.Browser || kind == Prompt.Restart || kind == Prompt.Shutdown || remote ? (remote ? Prompt.Remote : kind) : Prompt.Install, Updates = 4,
                CanPostpone = !remote, PostponesLeft = 2, PostponeMinutes = 60, CountdownSeconds = kind == Prompt.Browser ? 60 : remote ? 30 : 300, ProductName = "FleetWarden",
                Apps = kind == Prompt.Browser ? new[] { "Google Chrome", "Microsoft Edge" } : null,
                Operator = remote ? "Reinder" : null,
            };
            Window w;
            if (kind == "banner")
            {
                RemoteBanner b = null;
                b = new RemoteBanner("demo", p, () => { Console.WriteLine("end"); b.CloseQuietly(); });
                w = b;
            }
            else
                w = new PromptWindow(p, postpone => Console.WriteLine(postpone ? "postpone" : "now"), animate: screenshot == null);
            w.Closed += (s, e) => app.Shutdown();
            var code = 0;
            if (screenshot != null)
            {
                w.ContentRendered += (s, e) => app.Dispatcher.BeginInvoke(DispatcherPriority.ApplicationIdle, new Action(() =>
                {
                    try { Save(w, screenshot); }
                    catch (Exception ex) { Console.Error.WriteLine(ex); code = 1; }
                    if (w is PromptWindow pw) pw.CloseQuietly();
                    else ((RemoteBanner)w).CloseQuietly();
                }));
            }
            w.Show();
            app.Run();
            return code;
        }

        // ChatDemo shows the chat window with example messages.
        static int ChatDemo(Application app, string screenshot)
        {
            var nl = Strings.Dutch;
            var now = DateTime.UtcNow;
            string Iso(int minutes) => now.AddMinutes(-minutes).ToString("yyyy-MM-dd'T'HH:mm:ss'Z'");
            var c = new ChatState
            {
                Id = 1, Operator = "Reinder", Open = true, ProductName = "FleetWarden",
                Lines = new[]
                {
                    new ChatLine { Id = 1, From = "tech", Name = "Reinder", At = Iso(6), Text = nl ? "Hoi Jan, ik zag je melding over Outlook. Crasht hij direct bij het opstarten?" : "Hi Jan, I saw your request about Outlook. Does it crash right when it starts?" },
                    new ChatLine { Id = 2, From = "user", Name = "jan", At = Iso(5), Text = nl ? "Ja, het venster komt even en dan is hij weg." : "Yes, the window shows for a second and then it is gone." },
                    new ChatLine { Id = 3, From = "tech", Name = "Reinder", At = Iso(4), Text = nl ? "Duidelijk. Ik ga Office herstellen, dat duurt een paar minuten. Sla je werk in Word en Excel even op." : "Clear. I will repair Office, that takes a few minutes. Please save your work in Word and Excel." },
                    new ChatLine { Id = 4, From = "user", Name = "jan", At = Iso(3), Text = nl ? "Is opgeslagen, ga je gang!" : "Saved, go ahead!" },
                },
            };
            ChatWindow w = null;
            w = new ChatWindow(text =>
            {
                var l = new System.Collections.Generic.List<ChatLine>(c.Lines) { new ChatLine { Id = c.Lines.Length + 1, From = "user", Name = "jan", At = Iso(0), Text = text } };
                c.Lines = l.ToArray();
                return Task.FromResult(new SelfServiceReply { Catalog = new SelfServiceCatalog { Chat = c } });
            });
            w.Apply(c);
            w.IsVisibleChanged += (s, e) => { if (!w.IsVisible) app.Shutdown(); };
            w.Closed += (s, e) => app.Shutdown();
            var code = 0;
            if (screenshot != null)
            {
                w.ContentRendered += (s, e) => app.Dispatcher.BeginInvoke(DispatcherPriority.ApplicationIdle, new Action(() =>
                {
                    try { Save(w, screenshot); }
                    catch (Exception ex) { Console.Error.WriteLine(ex); code = 1; }
                    w.CloseQuietly();
                }));
            }
            w.Show();
            app.Run();
            return code;
        }

        internal static void Save(Window w, string path, int margin = 32)
        {
            const double scale = 2;
            var root = (FrameworkElement)w.Content;
            var bmp = new RenderTargetBitmap((int)Math.Ceiling(root.ActualWidth * scale) + margin * (int)scale, (int)Math.Ceiling(root.ActualHeight * scale) + margin * (int)scale, 96 * scale, 96 * scale, PixelFormats.Pbgra32);
            bmp.Render(w);
            var enc = new PngBitmapEncoder();
            enc.Frames.Add(BitmapFrame.Create(bmp));
            using (var f = File.Create(path)) enc.Save(f);
        }
    }

    // TrayController keeps the connection to the agent and shows its prompts.
    sealed class TrayController : IDisposable
    {
        const string DefaultPipe = "FleetWardenAgent.Tray";

        readonly Dispatcher ui;
        readonly string pipeName;
        readonly bool anyServer;
        readonly Forms.NotifyIcon icon;
        readonly Forms.ToolStripMenuItem status, show, selfService, chatItem;
        readonly object writeLock = new object();
        readonly AppCloser closer = new AppCloser();
        StreamWriter writer;
        PromptWindow window;
        SelfServiceWindow ssWindow;
        ChatWindow chat;
        int ssSeq;
        readonly System.Collections.Generic.Dictionary<string, TaskCompletionSource<SelfServiceReply>> ssPending =
            new System.Collections.Generic.Dictionary<string, TaskCompletionSource<SelfServiceReply>>();
        readonly System.Collections.Generic.Dictionary<string, RemoteBanner> banners = new System.Collections.Generic.Dictionary<string, RemoteBanner>();
        string product = "FleetWarden", accent;
        bool connected;
        // Progress screen, activity notifications and the restart plan.
        ProgressWindow progressWin;
        readonly System.Collections.Generic.Dictionary<string, ActivityToast> toasts = new System.Collections.Generic.Dictionary<string, ActivityToast>();
        RestartWindow restartWin;
        RestartPlan plan;
        string dismissed; // phase and time of a warning the user closed
        readonly Forms.ToolStripMenuItem progressItem, restartInfo, restartNow, restartChange;

        public TrayController(Dispatcher dispatcher, string pipe)
        {
            ui = dispatcher;
            Looks.Load(); // the language and colours the IT department chose, before anything shows
            pipeName = string.IsNullOrEmpty(pipe) ? DefaultPipe : pipe;
            anyServer = pipeName != DefaultPipe;
            status = new Forms.ToolStripMenuItem(Strings.TrayDisconnected) { Enabled = false };
            show = new Forms.ToolStripMenuItem(Strings.ShowPrompt) { Visible = false };
            show.Click += (s, e) => window?.Flash();
            selfService = new Forms.ToolStripMenuItem(SsText.MenuOpen) { Font = new Font(Forms.Control.DefaultFont, System.Drawing.FontStyle.Bold) };
            selfService.Click += (s, e) => OpenSelfService();
            chatItem = new Forms.ToolStripMenuItem(SsText.MenuChat) { Visible = false };
            chatItem.Click += (s, e) => chat?.Bring();
            progressItem = new Forms.ToolStripMenuItem(UText.ShowProgress) { Visible = false };
            progressItem.Click += (s, e) => progressWin?.Bring();
            restartInfo = new Forms.ToolStripMenuItem("") { Visible = false, Enabled = false };
            restartNow = new Forms.ToolStripMenuItem(UText.TrayRestartNow) { Visible = false };
            restartNow.Click += (s, e) => { if (plan != null) SendRestart(plan.Id, "now", null); };
            restartChange = new Forms.ToolStripMenuItem(UText.TrayChange) { Visible = false };
            restartChange.Click += (s, e) => { if (plan != null) ShowRestartWindow(plan, RestartPlan.Ask, true); };
            var menu = new Forms.ContextMenuStrip();
            menu.Items.Add(selfService);
            menu.Items.Add(chatItem);
            menu.Items.Add(progressItem);
            menu.Items.Add(restartInfo);
            menu.Items.Add(restartNow);
            menu.Items.Add(restartChange);
            menu.Items.Add(new Forms.ToolStripSeparator());
            menu.Items.Add(status);
            menu.Items.Add(show);
            icon = new Forms.NotifyIcon { Icon = TrayIcon.Create(null), ContextMenuStrip = menu, Visible = true };
            icon.MouseClick += (s, e) =>
            {
                if (e.Button != Forms.MouseButtons.Left) return;
                if (window != null) window.Flash();
                else OpenSelfService();
            };
            UpdateStatus();
        }

        public void Start() => new Thread(Loop) { IsBackground = true, Name = "agent pipe" }.Start();

        void Loop()
        {
            while (true)
            {
                try
                {
                    using (var pipe = new NamedPipeClientStream(".", pipeName, PipeDirection.InOut, PipeOptions.Asynchronous))
                    {
                        pipe.Connect(5000);
                        if (!anyServer && !FromService(pipe))
                        {
                            Thread.Sleep(TimeSpan.FromSeconds(30)); // not the agent service: do not trust it
                            continue;
                        }
                        var reader = new StreamReader(pipe, new UTF8Encoding(false));
                        lock (writeLock) writer = new StreamWriter(pipe, new UTF8Encoding(false)) { AutoFlush = true, NewLine = "\n" };
                        Send(new TrayMessage { Type = "hello", Lang = CultureInfo.CurrentUICulture.Name });
                        ui.BeginInvoke(new Action(() => { connected = true; UpdateStatus(); }));
                        LearnLook();
                        string line;
                        while ((line = reader.ReadLine()) != null) Handle(line);
                    }
                }
                catch (TimeoutException) { }
                catch (IOException) { }
                catch (Exception ex) { System.Diagnostics.Trace.WriteLine(ex); }
                lock (writeLock) writer = null;
                FailSelfService();
                ui.BeginInvoke(new Action(() =>
                {
                    connected = false;
                    window?.CloseQuietly();
                    window = null;
                    foreach (var b in banners.Values) b.CloseQuietly();
                    banners.Clear();
                    chat?.CloseQuietly();
                    chat = null;
                    chatItem.Visible = false;
                    ClearUserScreens();
                    UpdateStatus();
                }));
                Thread.Sleep(TimeSpan.FromSeconds(5));
            }
        }

        // FromService reports whether the pipe was created by the agent: its
        // server runs in session 0, where services run and users cannot start
        // programs, and the pipe is owned by LocalSystem or Administrators.
        // Session 0 alone is not enough: low-privileged services (LocalService,
        // NetworkService, app pools) run there too and could set up the pipe
        // while the agent restarts. They cannot make SYSTEM or Administrators
        // the owner of an object they create.
        static bool FromService(NamedPipeClientStream pipe)
        {
            var handle = pipe.SafePipeHandle.DangerousGetHandle();
            if (!GetNamedPipeServerSessionId(handle, out var session) || session != 0) return false;
            IntPtr sd = IntPtr.Zero;
            try
            {
                if (GetSecurityInfo(handle, SeKernelObject, OwnerSecurityInformation, out var owner, IntPtr.Zero, IntPtr.Zero, IntPtr.Zero, out sd) != 0 || owner == IntPtr.Zero)
                    return false;
                var sid = new System.Security.Principal.SecurityIdentifier(owner);
                return sid.IsWellKnown(System.Security.Principal.WellKnownSidType.LocalSystemSid) ||
                       sid.IsWellKnown(System.Security.Principal.WellKnownSidType.BuiltinAdministratorsSid);
            }
            catch (Exception) { return false; }
            finally { if (sd != IntPtr.Zero) LocalFree(sd); }
        }

        const int SeKernelObject = 6;
        const uint OwnerSecurityInformation = 0x1;

        [DllImport("kernel32.dll", SetLastError = true)]
        static extern bool GetNamedPipeServerSessionId(IntPtr pipe, out uint serverSessionId);

        [DllImport("advapi32.dll")]
        static extern uint GetSecurityInfo(IntPtr handle, int objectType, uint securityInfo, out IntPtr owner,
            IntPtr group, IntPtr dacl, IntPtr sacl, out IntPtr securityDescriptor);

        [DllImport("kernel32.dll")]
        static extern IntPtr LocalFree(IntPtr mem);

        void Handle(string line)
        {
            TrayMessage m;
            try { m = TrayMessage.FromJson(line); }
            catch (Exception) { return; }
            switch (m.Type)
            {
                case "prompt" when m.Prompt != null && !string.IsNullOrEmpty(m.Prompt.Id):
                    ui.BeginInvoke(new Action(() => ShowPrompt(m.Prompt)));
                    break;
                case "close-apps":
                    Task.Run(() =>
                    {
                        var keys = closer.Close(m.Id, m.Apps, m.TimeoutSeconds);
                        Send(new TrayMessage { Type = "apps-closed", Id = m.Id, Closed = keys });
                    });
                    break;
                case "remote-active" when m.Prompt != null && !string.IsNullOrEmpty(m.Id):
                    ui.BeginInvoke(new Action(() => ShowBanner(m.Id, m.Prompt)));
                    break;
                case "remote-ended":
                    ui.BeginInvoke(new Action(() =>
                    {
                        if (banners.TryGetValue(m.Id ?? "", out var b))
                        {
                            banners.Remove(m.Id);
                            b.CloseQuietly();
                            UpdateStatus();
                        }
                    }));
                    break;
                case "ss-reply":
                    TaskCompletionSource<SelfServiceReply> tcs;
                    lock (ssPending)
                    {
                        if (!ssPending.TryGetValue(m.Id ?? "", out tcs)) break;
                        ssPending.Remove(m.Id);
                    }
                    tcs.TrySetResult(m.Reply ?? new SelfServiceReply { Error = "internal" });
                    break;
                case "chat" when m.Chat != null:
                    ui.BeginInvoke(new Action(() => ShowChat(m.Chat)));
                    break;
                case "progress" when m.Progress != null && !string.IsNullOrEmpty(m.Progress.Id):
                    ui.BeginInvoke(new Action(() => ShowProgress(m.Progress)));
                    break;
                case "progress-end":
                    ui.BeginInvoke(new Action(() =>
                    {
                        if (progressWin != null && progressWin.State.Id == m.Id) { progressWin.CloseQuietly(); progressWin = null; }
                        UpdateStatus();
                    }));
                    break;
                case "activity" when m.Activity != null && !string.IsNullOrEmpty(m.Activity.Id):
                    ui.BeginInvoke(new Action(() => ShowActivity(m.Activity)));
                    break;
                case "restart-plan" when m.Restart != null && !string.IsNullOrEmpty(m.Restart.Id):
                    ui.BeginInvoke(new Action(() => ShowRestart(m.Restart)));
                    break;
                case "restart-plan-end":
                    ui.BeginInvoke(new Action(() =>
                    {
                        if (plan == null || plan.Id != m.Id) return;
                        plan = null;
                        restartWin?.CloseQuietly();
                        restartWin = null;
                        UpdateStatus();
                    }));
                    break;
                case "launch-apps":
                    Task.Run(() => closer.Launch(m.Id));
                    break;
                case "close":
                    ui.BeginInvoke(new Action(() =>
                    {
                        if (window != null && window.Prompt.Id == m.Id)
                        {
                            window.CloseQuietly();
                            window = null;
                            UpdateStatus();
                        }
                    }));
                    break;
            }
        }

        void ShowPrompt(Prompt p)
        {
            if (window != null && window.Prompt.Id == p.Id) return;
            window?.CloseQuietly();
            product = Strings.Product(p);
            if (p.AccentColor != accent)
            {
                accent = p.AccentColor;
                var old = icon.Icon;
                icon.Icon = TrayIcon.Create(accent);
                old?.Dispose();
            }
            PromptWindow w = null;
            w = new PromptWindow(p, postpone =>
            {
                // A remote prompt: "postpone" is the Deny button.
                var answer = p.Kind == Prompt.Remote
                    ? new TrayMessage { Type = "answer", Id = p.Id, Allow = !postpone }
                    : new TrayMessage { Type = "answer", Id = p.Id, Postpone = postpone };
                Task.Run(() => Send(answer));
                if (window == w) window = null;
                UpdateStatus();
            });
            w.Closed += (s, e) =>
            {
                if (window != w) return;
                window = null;
                UpdateStatus();
            };
            window = w;
            w.Show();
            UpdateStatus();
        }

        void ShowProgress(ProgressState p)
        {
            if (progressWin != null && progressWin.State.Id == p.Id)
            {
                var hidden = !progressWin.IsVisible;
                var wasMode = progressWin.State.Mode;
                if (wasMode == ProgressState.Fullscreen && p.Mode == ProgressState.Fullscreen && progressWin.IsFull == false && !p.Lock)
                    p.Mode = ProgressState.Window; // the user shrank it
                progressWin.Apply(p);
                if (hidden && (p.Lock || p.Finished)) progressWin.Bring();
            }
            else
            {
                progressWin?.CloseQuietly();
                var w = new ProgressWindow(p);
                w.Closed += (s, e) => { if (progressWin == w) { progressWin = null; UpdateStatus(); } };
                progressWin = w;
                w.Show();
            }
            UpdateStatus();
        }

        void ShowActivity(ActivityNote a)
        {
            if (toasts.TryGetValue(a.Id, out var t))
            {
                if (a.State == ActivityNote.Skipped) { t.CloseQuietly(); return; }
                t.Apply(a);
                return;
            }
            if (a.State == ActivityNote.Skipped) return;
            var w = new ActivityToast(a);
            w.Closed += (s, e) => { if (toasts.TryGetValue(a.Id, out var cur) && cur == w) toasts.Remove(a.Id); };
            toasts[a.Id] = w;
            w.Show();
        }

        // ShowRestart follows the agent's restart plan: a question, nothing
        // (planned), a warning the user may close, and the final countdown.
        void ShowRestart(RestartPlan p)
        {
            plan = p;
            var quiet = p.Phase == RestartPlan.Planned || (p.Phase == RestartPlan.Warn && dismissed == p.Phase + "@" + p.At);
            if (!quiet) ShowRestartWindow(p, p.Phase, false);
            else if (restartWin != null && !restartWin.Local)
            {
                restartWin.CloseQuietly();
                restartWin = null;
            }
            UpdateStatus();
        }

        // ShowRestartWindow shows the plan in a phase; local is the question
        // opened again from the tray menu to pick another time.
        void ShowRestartWindow(RestartPlan p, string phase, bool local)
        {
            if (restartWin != null)
            {
                restartWin.Local = local && restartWin.Local;
                restartWin.Apply(p, phase);
                return;
            }
            RestartWindow w = null;
            w = new RestartWindow(p,
                () => SendRestart(p.Id, "now", null),
                at => SendRestart(p.Id, "at", at),
                () => { if (!w.Local && w.Plan.Phase == RestartPlan.Ask) SendRestart(w.Plan.Id, "ack", null); }) { Local = local };
            w.Closed += (s, e) =>
            {
                if (restartWin != w) return;
                restartWin = null;
                if (plan != null && plan.Phase == RestartPlan.Warn) dismissed = plan.Phase + "@" + plan.At;
                UpdateStatus();
            };
            restartWin = w;
            w.Show();
        }

        void SendRestart(string id, string op, DateTime? at)
        {
            var m = new TrayMessage { Type = "restart", Id = id, Op = op };
            if (at.HasValue) m.At = at.Value.ToUniversalTime().ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", CultureInfo.InvariantCulture);
            Task.Run(() => Send(m));
        }

        void ClearUserScreens()
        {
            progressWin?.CloseQuietly();
            progressWin = null;
            foreach (var t in new System.Collections.Generic.List<ActivityToast>(toasts.Values)) t.CloseQuietly();
            toasts.Clear();
            restartWin?.CloseQuietly();
            restartWin = null;
            plan = null;
        }

        void ShowBanner(string id, Prompt p)
        {
            if (banners.ContainsKey(id)) return;
            var b = new RemoteBanner(id, p, () => Task.Run(() => Send(new TrayMessage { Type = "remote-stop", Id = id })));
            banners[id] = b;
            b.Show();
            UpdateStatus();
        }

        // ShowChat shows a chat with the IT department, or updates it. A new
        // message of the technician brings the window back; an ended chat
        // stays visible until the user closes it.
        void ShowChat(ChatState c)
        {
            if (chat == null)
            {
                if (!c.Open) return; // ended before this tray saw it
                chat = new ChatWindow(text => SelfServiceRequest(new TrayMessage { Type = "ss", Op = "chat", Text = text }));
                try { chat.Icon = System.Windows.Interop.Imaging.CreateBitmapSourceFromHIcon(icon.Icon.Handle, Int32Rect.Empty, BitmapSizeOptions.FromEmptyOptions()); }
                catch (Exception) { }
            }
            else if (chat.State != null && chat.State.Id != c.Id && !c.Open)
            {
                return; // an old chat ended; keep the one on screen
            }
            if (chat.Apply(c)) chat.Bring();
            chatItem.Visible = c.Open;
        }

        // OpenSelfService shows the self-service window (one per tray).
        void OpenSelfService()
        {
            var start = StartTab();
            if (ssWindow != null)
            {
                ssWindow.Activate(start);
                return;
            }
            ShowSelfService(start);
        }

        static SelfServiceWindow.Tab StartTab()
        {
            switch (Looks.Current?.StartTab)
            {
                case "updates": return SelfServiceWindow.Tab.Updates;
                case "help": return SelfServiceWindow.Tab.Help;
                default: return SelfServiceWindow.Tab.Software;
            }
        }

        // ShowSelfService opens the window; when the IT department changed
        // the language it opens again in the new one, on the same page.
        void ShowSelfService(SelfServiceWindow.Tab start)
        {
            ssWindow = new SelfServiceWindow(SelfServiceRequest, accent, start);
            ssWindow.LanguageChanged += t => ui.BeginInvoke(new Action(() =>
            {
                Relabel();
                var old = ssWindow;
                ssWindow = null;
                old?.Close();
                ShowSelfService(t);
            }));
            try { ssWindow.Icon = System.Windows.Interop.Imaging.CreateBitmapSourceFromHIcon(icon.Icon.Handle, Int32Rect.Empty, BitmapSizeOptions.FromEmptyOptions()); }
            catch (Exception) { }
            ssWindow.Closed += (s, e) => { if (ReferenceEquals(ssWindow, s)) ssWindow = null; };
            ssWindow.Show();
            ssWindow.Activate();
        }

        // SelfServiceRequest sends a request over the pipe and waits for the
        // agent's reply.
        Task<SelfServiceReply> SelfServiceRequest(TrayMessage m)
        {
            var tcs = new TaskCompletionSource<SelfServiceReply>(TaskCreationOptions.RunContinuationsAsynchronously);
            bool online;
            lock (writeLock) online = writer != null;
            if (!online)
            {
                tcs.SetResult(new SelfServiceReply { Error = "offline" });
                return tcs.Task;
            }
            var id = "ss" + Interlocked.Increment(ref ssSeq);
            m.Id = id;
            lock (ssPending) ssPending[id] = tcs;
            Task.Run(() => Send(m));
            Task.Delay(TimeSpan.FromSeconds(45)).ContinueWith(_ =>
            {
                lock (ssPending) ssPending.Remove(id);
                tcs.TrySetResult(new SelfServiceReply { Error = "offline" });
            });
            return tcs.Task;
        }

        void FailSelfService()
        {
            TaskCompletionSource<SelfServiceReply>[] all;
            lock (ssPending)
            {
                all = new TaskCompletionSource<SelfServiceReply>[ssPending.Count];
                ssPending.Values.CopyTo(all, 0);
                ssPending.Clear();
            }
            foreach (var t in all) t.TrySetResult(new SelfServiceReply { Error = "offline" });
        }

        void Send(TrayMessage m)
        {
            lock (writeLock)
            {
                try { writer?.WriteLine(m.ToJson()); }
                catch (IOException) { }
                catch (ObjectDisposedException) { }
            }
        }

        // LearnLook asks the catalog once a connection is up, a little later
        // and at a random moment so not every tray asks at once, to learn the
        // look (language, colours) before the user opens the window.
        void LearnLook()
        {
            var wait = TimeSpan.FromSeconds(5 + new Random().Next(55));
            _ = Task.Delay(wait).ContinueWith(async _ =>
            {
                var r = await SelfServiceRequest(new TrayMessage { Type = "ss", Op = "catalog", LogoRev = Looks.LogoRev });
                if (r?.Catalog == null) return;
                _ = ui.BeginInvoke(new Action(() =>
                {
                    if (ssWindow != null) return; // the window applies it itself
                    if (Looks.Update(r.Catalog)) Relabel();
                }));
            });
        }

        // Relabel puts the tray menu in the language the look chose.
        void Relabel()
        {
            selfService.Text = SsText.MenuOpen;
            chatItem.Text = SsText.MenuChat;
            progressItem.Text = UText.ShowProgress;
            show.Text = Strings.ShowPrompt;
            restartNow.Text = UText.TrayRestartNow;
            restartChange.Text = UText.TrayChange;
            UpdateStatus();
        }

        void UpdateStatus()
        {
            RemoteBanner banner = null;
            foreach (var b in banners.Values) { banner = b; break; }
            var text = !connected ? Strings.TrayDisconnected : window != null ? Strings.TrayWaiting(window.Prompt)
                : banner != null ? Strings.TrayRemote(banner.Prompt)
                : progressWin != null && !progressWin.State.Finished ? UText.TrayProgress(progressWin.State)
                : plan != null ? UText.TrayPlanned(plan) : Strings.TrayConnected;
            status.Text = text;
            show.Visible = window != null;
            progressItem.Visible = progressWin != null;
            restartInfo.Visible = restartNow.Visible = plan != null;
            restartChange.Visible = plan != null && plan.Phase != RestartPlan.Final && plan.ByTime > DateTime.UtcNow.AddMinutes(15);
            if (plan != null) restartInfo.Text = UText.TrayPlanned(plan);
            var tip = product + " – " + text;
            icon.Text = tip.Length > 63 ? tip.Substring(0, 63) : tip; // NotifyIcon's limit
        }

        public void Dispose()
        {
            icon.Visible = false;
            icon.Dispose();
        }
    }

    // Crash writes unexpected errors to stderr (read by the agent's tests)
    // and to %LOCALAPPDATA%\FleetWarden\tray-errors.log for support.
    static class Crash
    {
        public static void Report(Exception e, bool fatal)
        {
            var line = DateTime.UtcNow.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", CultureInfo.InvariantCulture) + (fatal ? " fatal " : " unhandled ") + e;
            try { Console.Error.WriteLine("FleetWardenTray " + line); Console.Error.Flush(); } catch (Exception) { }
            try
            {
                var dir = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "FleetWarden");
                Directory.CreateDirectory(dir);
                var file = Path.Combine(dir, "tray-errors.log");
                if (File.Exists(file) && new FileInfo(file).Length > 256 * 1024) File.Delete(file);
                File.AppendAllText(file, line + Environment.NewLine);
            }
            catch (Exception) { }
        }
    }

    // TrayIcon draws the FleetWarden shield in the accent colour.
    static class TrayIcon
    {
        [DllImport("user32.dll")]
        static extern bool DestroyIcon(IntPtr icon);

        public static Icon Create(string accent)
        {
            var c = Theme.Accent(accent);
            const int size = 32;
            using (var bmp = new Bitmap(size, size))
            using (var g = Graphics.FromImage(bmp))
            {
                g.SmoothingMode = SmoothingMode.AntiAlias;
                g.ScaleTransform(size / 64f, size / 64f);
                using (var outer = Shield(32, 4, 8, 13, 30, 45.5f, 18.2f, 60, 56))
                using (var inner = Shield(32, 10.5f, 14, 17.3f, 30, 42, 21.6f, 53.9f, 50))
                using (var accentBrush = new SolidBrush(System.Drawing.Color.FromArgb(c.R, c.G, c.B)))
                using (var innerBrush = new SolidBrush(System.Drawing.Color.FromArgb(0x0A, 0x11, 0x22)))
                using (var dots = new SolidBrush(System.Drawing.Color.FromArgb(0xB6, 0xF2, 0x3A)))
                {
                    g.FillPath(accentBrush, outer);
                    g.FillPath(innerBrush, inner);
                    g.FillEllipse(System.Drawing.Brushes.White, 26, 18, 12, 12);
                    g.FillEllipse(dots, 17, 33, 10, 10);
                    g.FillEllipse(dots, 37, 33, 10, 10);
                }
                var h = bmp.GetHicon();
                try { return (Icon)Icon.FromHandle(h).Clone(); }
                finally { DestroyIcon(h); }
            }
        }

        // Shield is the logo's shield outline (branding/fleetwarden/logo.svg), in the colours of the active house style.
        static GraphicsPath Shield(float cx, float top, float left, float shoulder, float waist, float c1, float c2, float bottom, float right)
        {
            var p = new GraphicsPath();
            p.AddLine(cx, top, left, shoulder);
            p.AddLine(left, shoulder, left, waist);
            p.AddBezier(left, waist, left, c1, c2, bottom - 3.4f, cx, bottom);
            p.AddBezier(cx, bottom, 2 * cx - c2, bottom - 3.4f, right, c1, right, waist);
            p.AddLine(right, waist, right, shoulder);
            p.CloseFigure();
            return p;
        }
    }
}
