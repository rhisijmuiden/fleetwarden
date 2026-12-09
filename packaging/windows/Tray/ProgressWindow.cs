using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Input;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Shapes;
using System.Windows.Threading;
using Forms = System.Windows.Forms;

namespace FleetWarden.Tray
{
    // The progress screen while updates install: a window at the bottom
    // right, or the full screen. Locked, the full screen covers every
    // monitor and stays on top until the job is done; otherwise the user can
    // shrink it to the window and keep working.
    public sealed class ProgressWindow : Window
    {
        const string Compact = @"
<Border " + Ui.Ns + @" Width='400' Margin='16' CornerRadius='12' Background='{DynamicResource Surface}' BorderBrush='{DynamicResource Line}' BorderThickness='1'
        TextElement.FontFamily='Segoe UI Variable Text, Segoe UI' TextElement.Foreground='{DynamicResource Fg}'>
  <Border.Effect><DropShadowEffect BlurRadius='28' ShadowDepth='6' Direction='270' Opacity='0.28' Color='#000000'/></Border.Effect>
  <Border.Resources>" + Ui.Styles + @"</Border.Resources>
  <Grid>
    <Grid.RowDefinitions><RowDefinition Height='Auto'/><RowDefinition Height='Auto'/></Grid.RowDefinitions>
    <Border Height='4' CornerRadius='11,11,0,0' Background='{DynamicResource Accent}'/>
    <StackPanel Grid.Row='1' Margin='20,14,20,18'>
      <DockPanel>
        <Viewbox Width='20' Height='20'>" + Ui.Logo + @"</Viewbox>
        <TextBlock x:Name='Product' Margin='8,0,0,0' VerticalAlignment='Center' FontSize='12' Foreground='{DynamicResource Muted}'/>
      </DockPanel>
      <TextBlock x:Name='Heading' Margin='0,12,0,0' FontSize='16' FontWeight='SemiBold' TextWrapping='Wrap'/>
      <TextBlock x:Name='Step' Margin='0,4,0,0' FontSize='12' Foreground='{DynamicResource Muted}' TextTrimming='CharacterEllipsis'/>
      <DockPanel Margin='0,14,0,0'>
        <TextBlock x:Name='Percent' DockPanel.Dock='Right' Margin='12,0,0,0' FontSize='13' FontWeight='SemiBold' VerticalAlignment='Center'/>
        <Grid Height='8' VerticalAlignment='Center'>
          <Border CornerRadius='4' Background='{DynamicResource Track}'/>
          <Border x:Name='Bar' CornerRadius='4' Background='{DynamicResource Accent}' RenderTransformOrigin='0,0.5'>
            <Border.RenderTransform><ScaleTransform ScaleX='0'/></Border.RenderTransform>
          </Border>
        </Grid>
      </DockPanel>
      <DockPanel Margin='0,8,0,0'>
        <TextBlock x:Name='PhaseText' DockPanel.Dock='Right' FontSize='12' Foreground='{DynamicResource Muted}'/>
        <TextBlock x:Name='Eta' FontSize='12' Foreground='{DynamicResource Muted}'/>
      </DockPanel>
      <TextBlock x:Name='Sub' Margin='0,12,0,0' FontSize='12' LineHeight='17' TextWrapping='Wrap' Foreground='{DynamicResource Muted}'/>
      <TextBlock x:Name='Reboot' Margin='0,8,0,0' FontSize='12' LineHeight='17' TextWrapping='Wrap' Foreground='{DynamicResource Muted}'/>
      <StackPanel Margin='0,16,0,0' Orientation='Horizontal' HorizontalAlignment='Right'>
        <Button x:Name='Hide' Style='{StaticResource Btn}' Margin='0,0,8,0' Background='{DynamicResource Surface2}' BorderBrush='{DynamicResource Line}' Foreground='{DynamicResource Fg}'/>
        <Button x:Name='Grow' Style='{StaticResource Btn}' Background='{DynamicResource Accent}' BorderBrush='{DynamicResource Accent}' Foreground='{DynamicResource AccentFg}'/>
      </StackPanel>
    </StackPanel>
  </Grid>
</Border>";

        const string Full = @"
<Grid " + Ui.Ns + @" TextElement.FontFamily='Segoe UI Variable Display, Segoe UI' TextElement.Foreground='#F2F5FB' ClipToBounds='True'>
  <Grid.Resources>" + Ui.Styles + @"</Grid.Resources>
  <Grid.Background>
    <LinearGradientBrush StartPoint='0,0' EndPoint='1,1'>
      <GradientStop Color='#0A1122' Offset='0'/>
      <GradientStop Color='#050811' Offset='1'/>
    </LinearGradientBrush>
  </Grid.Background>
  <Ellipse Width='900' Height='900' HorizontalAlignment='Left' VerticalAlignment='Top' Margin='-300,-420,0,0' Fill='{DynamicResource AccentGlow}'>
    <Ellipse.Effect><BlurEffect Radius='220'/></Ellipse.Effect>
  </Ellipse>
  <Ellipse Width='700' Height='700' HorizontalAlignment='Right' VerticalAlignment='Bottom' Margin='0,0,-260,-340' Fill='{DynamicResource AccentGlow}' Opacity='0.6'>
    <Ellipse.Effect><BlurEffect Radius='200'/></Ellipse.Effect>
  </Ellipse>
  <DockPanel Margin='48,36,48,36' LastChildFill='True'>
    <DockPanel DockPanel.Dock='Top'>
      <Viewbox Width='28' Height='28'>" + Ui.Logo + @"</Viewbox>
      <TextBlock x:Name='Product' Margin='12,0,0,0' VerticalAlignment='Center' FontSize='14' Foreground='#AEB8CC'/>
      <Border x:Name='LockChip' HorizontalAlignment='Right' CornerRadius='15' Padding='12,6' Background='#1AFFFFFF' BorderBrush='#33FFFFFF' BorderThickness='1'>
        <StackPanel Orientation='Horizontal'>
          <Path Width='11' Height='13' Stretch='Uniform' Fill='#F2F5FB' VerticalAlignment='Center'
                Data='M6,0 C3.8,0 2,1.8 2,4 L2,6 L1,6 C0.4,6 0,6.4 0,7 L0,15 C0,15.6 0.4,16 1,16 L11,16 C11.6,16 12,15.6 12,15 L12,7 C12,6.4 11.6,6 11,6 L10,6 L10,4 C10,1.8 8.2,0 6,0 Z M6,2 C7.1,2 8,2.9 8,4 L8,6 L4,6 L4,4 C4,2.9 4.9,2 6,2 Z'/>
          <TextBlock x:Name='LockText' Margin='8,0,0,0' FontSize='12' VerticalAlignment='Center'/>
        </StackPanel>
      </Border>
    </DockPanel>
    <Grid>
      <StackPanel MaxWidth='760' VerticalAlignment='Center' HorizontalAlignment='Stretch'>
        <TextBlock x:Name='Heading' FontSize='38' FontWeight='SemiBold' TextWrapping='Wrap'/>
        <TextBlock x:Name='Sub' Margin='0,10,0,0' FontSize='17' LineHeight='25' TextWrapping='Wrap' Foreground='#AEB8CC'/>
        <DockPanel Margin='0,44,0,0'>
          <TextBlock x:Name='PhaseText' DockPanel.Dock='Right' VerticalAlignment='Bottom' Margin='0,0,0,14' FontSize='15' Foreground='#AEB8CC'/>
          <TextBlock x:Name='Percent' FontSize='84' FontWeight='Bold' LineHeight='88' LineStackingStrategy='BlockLineHeight'/>
        </DockPanel>
        <Grid Height='12' Margin='0,12,0,0'>
          <Border CornerRadius='6' Background='#1FFFFFFF'/>
          <Border x:Name='Bar' CornerRadius='6' RenderTransformOrigin='0,0.5' Background='{DynamicResource Accent}'>
            <Border.RenderTransform><ScaleTransform ScaleX='0'/></Border.RenderTransform>
            <Border.Effect><DropShadowEffect BlurRadius='18' ShadowDepth='0' Opacity='0.7' Color='#5B82FF'/></Border.Effect>
          </Border>
        </Grid>
        <DockPanel Margin='0,14,0,0'>
          <TextBlock x:Name='Eta' DockPanel.Dock='Right' FontSize='15' Foreground='#F2F5FB'/>
          <TextBlock x:Name='Step' FontSize='15' Foreground='#AEB8CC' TextTrimming='CharacterEllipsis' Margin='0,0,24,0'/>
        </DockPanel>
        <StackPanel x:Name='Phases' Orientation='Horizontal' Margin='0,32,0,0'/>
        <Border x:Name='RebootBox' Margin='0,32,0,0' CornerRadius='10' Padding='16,12' Background='#12FFFFFF' BorderBrush='#24FFFFFF' BorderThickness='1'>
          <TextBlock x:Name='Reboot' FontSize='14' LineHeight='20' TextWrapping='Wrap' Foreground='#D5DBE8'/>
        </Border>
        <StackPanel Margin='0,32,0,0' Orientation='Horizontal'>
          <Button x:Name='Shrink' Style='{StaticResource Btn}' Height='40' Padding='20,0' FontSize='14' Background='#1FFFFFFF' BorderBrush='#33FFFFFF' Foreground='#F2F5FB'/>
          <Button x:Name='Done' Style='{StaticResource Btn}' Height='40' Padding='20,0' FontSize='14' Background='{DynamicResource Accent}' BorderBrush='{DynamicResource Accent}' Foreground='{DynamicResource AccentFg}'/>
        </StackPanel>
      </StackPanel>
    </Grid>
  </DockPanel>
</Grid>";

        public ProgressState State { get; private set; }
        public bool IsFull { get; private set; }
        readonly bool animate;
        readonly DispatcherTimer guard;
        readonly List<Window> covers = new List<Window>();
        FrameworkElement root;
        ScaleTransform bar;
        bool closing, userShrunk;
        DispatcherTimer autoClose;

        public ProgressWindow(ProgressState p, bool animate = true)
        {
            this.animate = animate;
            Title = UText.Product(p.ProductName);
            WindowStyle = WindowStyle.None;
            AllowsTransparency = true;
            Background = Brushes.Transparent;
            ResizeMode = ResizeMode.NoResize;
            Topmost = true;
            ShowInTaskbar = false;
            ShowActivated = false;
            Theme.Apply(Resources, p.AccentColor);
            guard = new DispatcherTimer { Interval = TimeSpan.FromSeconds(1.5) };
            guard.Tick += (s, e) => KeepOnTop();
            Deactivated += (s, e) => { if (Locked) Dispatcher.BeginInvoke(DispatcherPriority.Background, new Action(KeepOnTop)); };
            PreviewKeyDown += (s, e) => { if (Locked && e.Key == Key.System && e.SystemKey == Key.F4) e.Handled = true; };
            Apply(p);
        }

        bool Locked => State != null && State.Lock && !State.Finished && IsFull;

        // Apply shows a new state; the layout follows the mode unless the
        // user shrank the full screen.
        public void Apply(ProgressState p)
        {
            var wasFinished = State?.Finished ?? false;
            State = p;
            var full = p.Mode == ProgressState.Fullscreen && !(userShrunk && !p.Lock) && !(p.Finished && !IsFull);
            if (root == null || full != IsFull) Build(full);
            Fill();
            if (p.Finished && !wasFinished) StartAutoClose();
        }

        void Build(bool full)
        {
            IsFull = full;
            root = Ui.Parse(full ? Full : Compact);
            Content = root;
            bar = (ScaleTransform)Ui.Find<Border>(root, "Bar").RenderTransform;
            if (full)
            {
                SizeToContent = SizeToContent.Manual;
                var area = PrimaryBounds();
                Left = area.Left; Top = area.Top; Width = area.Width; Height = area.Height;
                ShowActivated = true;
                Ui.Find<Button>(root, "Shrink").Click += (s, e) => { userShrunk = true; Apply(State); };
                Ui.Find<Button>(root, "Done").Click += (s, e) => CloseQuietly();
                guard.Start();
                if (IsLoaded) { Activate(); ShowCovers(); }
            }
            else
            {
                guard.Stop();
                HideCovers();
                Width = double.NaN; Height = double.NaN;
                SizeToContent = SizeToContent.WidthAndHeight;
                ShowActivated = false;
                Ui.Find<Button>(root, "Hide").Click += (s, e) => Hide();
                Ui.Find<Button>(root, "Grow").Click += (s, e) =>
                {
                    if (State.Finished) { CloseQuietly(); return; }
                    userShrunk = false;
                    State.Mode = ProgressState.Fullscreen;
                    Apply(State);
                };
                BottomStack.Add(this);
                if (IsLoaded) BottomStack.Layout();
            }
        }

        void Fill()
        {
            var p = State;
            Ui.Text(root, "Product", UText.ManagedBy(p.ProductName));
            Ui.Text(root, "Heading", UText.ProgressHeading(p));
            Ui.Text(root, "Sub", UText.ProgressSub(p));
            Ui.Text(root, "Step", UText.Step(p));
            Ui.Text(root, "Eta", UText.Eta(p));
            Ui.Text(root, "Reboot", UText.RebootNote(p));
            Ui.Text(root, "PhaseText", UText.Phase(p.Phase));
            Ui.Text(root, "Percent", UText.Percent(p.Percent));
            SetBar(Math.Max(0, Math.Min(1, p.Percent / 100)));
            if (p.Phase == ProgressState.Failed) Ui.Find<Border>(root, "Bar").Background = (Brush)Resources["Danger"];
            else if (p.Phase == ProgressState.Done) Ui.Find<Border>(root, "Bar").Background = (Brush)Resources["Success"];
            if (IsFull)
            {
                Ui.Show(root, "RebootBox", !p.Finished || p.RebootRequired);
                if (p.Finished) Ui.Text(root, "Reboot", p.RebootRequired ? UText.ProgressSub(p) : "");
                Ui.Show(root, "RebootBox", !string.IsNullOrEmpty(Ui.Find<TextBlock>(root, "Reboot").Text));
                Ui.Show(root, "LockChip", p.Lock && !p.Finished);
                Ui.Text(root, "LockText", UText.Locked);
                var shrink = Ui.Find<Button>(root, "Shrink");
                shrink.Content = UText.Minimize;
                shrink.Visibility = p.Lock || p.Finished ? Visibility.Collapsed : Visibility.Visible;
                var done = Ui.Find<Button>(root, "Done");
                done.Content = UText.Close;
                done.Visibility = p.Finished ? Visibility.Visible : Visibility.Collapsed;
                FillPhases(p);
            }
            else
            {
                var hide = Ui.Find<Button>(root, "Hide");
                hide.Content = UText.HideWindow;
                hide.Visibility = p.Finished ? Visibility.Collapsed : Visibility.Visible;
                var grow = Ui.Find<Button>(root, "Grow");
                grow.Content = p.Finished ? UText.Close : UText.Expand;
            }
        }

        // FillPhases draws the steps of the job as pills: done, current, to come.
        void FillPhases(ProgressState p)
        {
            var panel = Ui.Find<StackPanel>(root, "Phases");
            panel.Children.Clear();
            var steps = new[] { ProgressState.Preparing, ProgressState.Downloading, ProgressState.Installing, ProgressState.Done };
            var current = p.Phase == ProgressState.Drivers ? 2 : p.Phase == ProgressState.Failed ? 3 : Array.IndexOf(steps, p.Phase);
            if (current < 0) current = 0;
            for (var i = 0; i < steps.Length; i++)
            {
                var state = i < current || p.Phase == ProgressState.Done ? 2 : i == current ? 1 : 0;
                var label = i == 3 && p.Phase == ProgressState.Failed ? UText.Phase(ProgressState.Failed) : UText.Phase(steps[i]);
                var dot = new Ellipse
                {
                    Width = 8, Height = 8, Margin = new Thickness(0, 0, 8, 0), VerticalAlignment = VerticalAlignment.Center,
                    Fill = state == 0 ? new SolidColorBrush(Color.FromArgb(0x55, 255, 255, 255)) : (Brush)Resources[state == 2 ? "Success" : "Accent"],
                };
                var pill = new Border
                {
                    CornerRadius = new CornerRadius(16), Padding = new Thickness(12, 6, 14, 6), Margin = new Thickness(0, 0, 10, 0),
                    Background = new SolidColorBrush(Color.FromArgb(state == 1 ? (byte)0x26 : (byte)0x10, 255, 255, 255)),
                    BorderBrush = new SolidColorBrush(Color.FromArgb(state == 1 ? (byte)0x4D : (byte)0x1F, 255, 255, 255)), BorderThickness = new Thickness(1),
                    Child = new StackPanel
                    {
                        Orientation = Orientation.Horizontal,
                        Children = { dot, new TextBlock { Text = label, FontSize = 13, Foreground = new SolidColorBrush(state == 0 ? Color.FromRgb(0x8B, 0x95, 0xAD) : Color.FromRgb(0xF2, 0xF5, 0xFB)) } },
                    },
                };
                panel.Children.Add(pill);
            }
        }

        void SetBar(double to)
        {
            if (!animate)
            {
                bar.ScaleX = to;
                return;
            }
            bar.BeginAnimation(ScaleTransform.ScaleXProperty, new DoubleAnimation(to, TimeSpan.FromMilliseconds(900)) { EasingFunction = new CubicEase { EasingMode = EasingMode.EaseOut } });
        }

        void StartAutoClose()
        {
            autoClose?.Stop();
            autoClose = new DispatcherTimer { Interval = TimeSpan.FromSeconds(IsFull ? 20 : 12) };
            autoClose.Tick += (s, e) => { autoClose.Stop(); CloseQuietly(); };
            autoClose.Start();
        }

        protected override void OnContentRendered(EventArgs e)
        {
            base.OnContentRendered(e);
            if (IsFull)
            {
                Activate();
                ShowCovers();
            }
        }

        // KeepOnTop brings a locked screen back when something else came in front.
        void KeepOnTop()
        {
            if (!IsFull) return;
            Topmost = false;
            Topmost = true;
            if (Locked)
            {
                Activate();
                foreach (var c in covers) { c.Topmost = false; c.Topmost = true; }
            }
        }

        // ShowCovers darkens the other monitors while the full screen shows.
        void ShowCovers()
        {
            if (covers.Count > 0 || !IsFull || DemoBounds != null) return;
            try
            {
                var source = PresentationSource.FromVisual(this);
                var m = source?.CompositionTarget?.TransformFromDevice ?? Matrix.Identity;
                foreach (var s in Forms.Screen.AllScreens)
                {
                    if (s.Primary) continue;
                    var tl = m.Transform(new Point(s.Bounds.Left, s.Bounds.Top));
                    var br = m.Transform(new Point(s.Bounds.Right, s.Bounds.Bottom));
                    var c = new Window
                    {
                        WindowStyle = WindowStyle.None, ResizeMode = ResizeMode.NoResize, Topmost = true, ShowInTaskbar = false, ShowActivated = false,
                        Left = tl.X, Top = tl.Y, Width = br.X - tl.X, Height = br.Y - tl.Y, Background = new SolidColorBrush(Color.FromRgb(0x05, 0x08, 0x11)),
                    };
                    c.Closing += (o, e) => { if (!closing && Locked) e.Cancel = true; };
                    c.Show();
                    covers.Add(c);
                }
            }
            catch (Exception) { }
        }

        void HideCovers()
        {
            var keep = closing;
            closing = true;
            foreach (var c in covers) c.Close();
            covers.Clear();
            closing = keep;
        }

        // DemoBounds replaces the screen for example images (--demo).
        public static Rect? DemoBounds;

        static Rect PrimaryBounds()
        {
            return DemoBounds ?? new Rect(0, 0, SystemParameters.PrimaryScreenWidth, SystemParameters.PrimaryScreenHeight);
        }

        public void CloseQuietly()
        {
            closing = true;
            guard.Stop();
            autoClose?.Stop();
            HideCovers();
            Close();
        }

        public void Bring()
        {
            if (!IsVisible) Show();
            Activate();
        }

        protected override void OnClosing(CancelEventArgs e)
        {
            if (!closing && (Locked || !(State?.Finished ?? false))) e.Cancel = true;
            base.OnClosing(e);
        }
    }
}
