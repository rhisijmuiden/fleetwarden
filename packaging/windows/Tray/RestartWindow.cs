using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Threading;

namespace FleetWarden.Tray
{
    // The restart of the deadline policy at the bottom right: first a
    // question (pick a time, or restart now), a warning before the restart
    // that can be dismissed, and in the last minutes a countdown that stays
    // on screen with only "Restart now".
    public sealed class RestartWindow : Window
    {
        const string Layout = @"
<Border " + Ui.Ns + @" Width='420' Margin='16' CornerRadius='12' Background='{DynamicResource Surface}' BorderBrush='{DynamicResource Line}' BorderThickness='1'
        TextElement.FontFamily='Segoe UI Variable Text, Segoe UI' TextElement.Foreground='{DynamicResource Fg}'>
  <Border.Effect><DropShadowEffect BlurRadius='28' ShadowDepth='6' Direction='270' Opacity='0.28' Color='#000000'/></Border.Effect>
  <Border.Resources>" + Ui.Styles + @"</Border.Resources>
  <Grid>
    <Grid.RowDefinitions><RowDefinition Height='Auto'/><RowDefinition Height='Auto'/></Grid.RowDefinitions>
    <Border x:Name='Strip' Height='4' CornerRadius='11,11,0,0' Background='{DynamicResource Accent}'/>
    <StackPanel Grid.Row='1' Margin='20,14,14,18'>
      <DockPanel>
        <Button x:Name='X' DockPanel.Dock='Right' Width='26' Height='26' Cursor='Hand' Background='Transparent' BorderThickness='0' FocusVisualStyle='{x:Null}'>
          <Button.Template>
            <ControlTemplate TargetType='Button'>
              <Border x:Name='Bd' CornerRadius='6' Background='Transparent'><ContentPresenter HorizontalAlignment='Center' VerticalAlignment='Center'/></Border>
              <ControlTemplate.Triggers><Trigger Property='IsMouseOver' Value='True'><Setter TargetName='Bd' Property='Background' Value='{DynamicResource Surface2}'/></Trigger></ControlTemplate.Triggers>
            </ControlTemplate>
          </Button.Template>
          <Path Data='M0,0 L8,8 M8,0 L0,8' Stroke='{DynamicResource Muted}' StrokeThickness='1.5' StrokeStartLineCap='Round' StrokeEndLineCap='Round'/>
        </Button>
        <Viewbox Width='20' Height='20'>" + Ui.Logo + @"</Viewbox>
        <TextBlock x:Name='Product' Margin='8,0,0,0' VerticalAlignment='Center' FontSize='12' Foreground='{DynamicResource Muted}'/>
      </DockPanel>
      <StackPanel Margin='0,0,6,0'>
        <TextBlock x:Name='Heading' Margin='0,12,0,0' FontSize='16' FontWeight='SemiBold' TextWrapping='Wrap'/>
        <TextBlock x:Name='Body' Margin='0,6,0,0' FontSize='13' LineHeight='19' TextWrapping='Wrap' Foreground='{DynamicResource Muted}'/>
        <StackPanel x:Name='Timer' Margin='0,14,0,0'>
          <TextBlock x:Name='TimerLabel' FontSize='12' Foreground='{DynamicResource Muted}'/>
          <TextBlock x:Name='TimerText' FontSize='40' FontWeight='Bold' FontFamily='Segoe UI Variable Display, Segoe UI'/>
          <Grid Height='6' Margin='0,4,0,0'>
            <Border CornerRadius='3' Background='{DynamicResource Track}'/>
            <Border x:Name='TimerBar' CornerRadius='3' Background='{DynamicResource Warning}' RenderTransformOrigin='0,0.5'>
              <Border.RenderTransform><ScaleTransform ScaleX='1'/></Border.RenderTransform>
            </Border>
          </Grid>
        </StackPanel>
        <StackPanel x:Name='Pick' Margin='0,14,0,0'>
          <TextBlock x:Name='PickLabel' FontSize='12' FontWeight='SemiBold' Margin='0,0,0,8'/>
          <WrapPanel x:Name='Choices'/>
        </StackPanel>
        <WrapPanel Margin='0,12,0,0' HorizontalAlignment='Right'>
          <Button x:Name='Postpone' Style='{StaticResource Btn}' Margin='0,0,8,0' Background='{DynamicResource Surface2}' BorderBrush='{DynamicResource Line}' Foreground='{DynamicResource Fg}'/>
          <Button x:Name='Ok' Style='{StaticResource Btn}' Margin='0,0,8,0' Background='{DynamicResource Surface2}' BorderBrush='{DynamicResource Line}' Foreground='{DynamicResource Fg}'/>
          <Button x:Name='Now' Style='{StaticResource Btn}' Margin='0,0,8,0' Background='{DynamicResource Surface2}' BorderBrush='{DynamicResource Line}' Foreground='{DynamicResource Fg}'/>
          <Button x:Name='Schedule' Style='{StaticResource Btn}' Background='{DynamicResource Accent}' BorderBrush='{DynamicResource Accent}' Foreground='{DynamicResource AccentFg}'/>
        </WrapPanel>
      </StackPanel>
    </StackPanel>
  </Grid>
</Border>";

        public RestartPlan Plan { get; private set; }
        public string ShownPhase { get; private set; }
        // Local: opened from the tray menu, not by the agent.
        public bool Local { get; set; }
        readonly Action onNow, onAck;
        readonly Action<DateTime> onAt;
        readonly bool animate;
        readonly FrameworkElement root;
        readonly DispatcherTimer tick = new DispatcherTimer { Interval = TimeSpan.FromMilliseconds(250) };
        readonly List<RadioButton> chips = new List<RadioButton>();
        bool closing, picking;

        public RestartWindow(RestartPlan plan, Action onNow, Action<DateTime> onAt, Action onAck, bool animate = true)
        {
            this.onNow = onNow;
            this.onAt = onAt;
            this.onAck = onAck;
            this.animate = animate;
            Title = UText.Product(plan.ProductName);
            WindowStyle = WindowStyle.None;
            AllowsTransparency = true;
            Background = Brushes.Transparent;
            ResizeMode = ResizeMode.NoResize;
            Topmost = true;
            ShowInTaskbar = false;
            ShowActivated = false;
            SizeToContent = SizeToContent.WidthAndHeight;
            Theme.Apply(Resources, plan.AccentColor);
            root = Ui.Parse(Layout);
            Content = root;
            Ui.Find<Button>(root, "X").Click += (s, e) => Dismiss();
            Ui.Find<Button>(root, "Ok").Click += (s, e) => Dismiss();
            Ui.Find<Button>(root, "Now").Click += (s, e) => { onNow?.Invoke(); CloseQuietly(); };
            Ui.Find<Button>(root, "Schedule").Click += (s, e) =>
            {
                if (Plan.Phase == RestartPlan.Final) { onNow?.Invoke(); CloseQuietly(); return; }
                foreach (var c in chips)
                    if (c.IsChecked == true && c.Tag is DateTime at) { onAt?.Invoke(at); break; }
                CloseQuietly();
            };
            Ui.Find<Button>(root, "Postpone").Click += (s, e) => { picking = true; Fill(); };
            tick.Tick += (s, e) => Tick();
            Loaded += (s, e) => BottomStack.Add(this);
            if (animate)
            {
                Opacity = 0;
                Loaded += (s, e) => BeginAnimation(OpacityProperty, new DoubleAnimation(1, TimeSpan.FromMilliseconds(220)));
            }
            Apply(plan, plan.Phase);
        }

        // Apply shows the plan in the given phase (ask, warn or final).
        public void Apply(RestartPlan plan, string phase)
        {
            Plan = plan;
            if (phase != ShownPhase) picking = phase == RestartPlan.Ask;
            ShownPhase = phase;
            Fill();
            tick.Start();
        }

        void Fill()
        {
            var p = Plan;
            var phase = ShownPhase;
            Ui.Text(root, "Product", UText.ManagedBy(p.ProductName));
            var final = phase == RestartPlan.Final;
            Ui.Find<Border>(root, "Strip").Background = (Brush)Resources[final ? "Warning" : "Accent"];
            Ui.Show(root, "X", !final);
            Ui.Show(root, "Timer", final);
            Ui.Text(root, "TimerLabel", UText.Countdown);
            var canPostpone = p.ByTime > p.AtTime.AddMinutes(1) || phase == RestartPlan.Ask;
            switch (phase)
            {
                case RestartPlan.Ask:
                    Ui.Text(root, "Heading", UText.AskTitle);
                    Ui.Text(root, "Body", UText.AskBody(p));
                    break;
                case RestartPlan.Warn:
                    Ui.Text(root, "Heading", UText.WarnTitle(p));
                    Ui.Text(root, "Body", UText.WarnBody(p));
                    break;
                default:
                    Ui.Text(root, "Heading", UText.FinalTitle);
                    Ui.Text(root, "Body", UText.FinalBody);
                    picking = false;
                    break;
            }
            Ui.Show(root, "Pick", picking && canPostpone);
            Ui.Text(root, "PickLabel", UText.Pick);
            if (picking) FillChoices(p);
            var now = Ui.Find<Button>(root, "Now");
            var schedule = Ui.Find<Button>(root, "Schedule");
            var ok = Ui.Find<Button>(root, "Ok");
            var postpone = Ui.Find<Button>(root, "Postpone");
            now.Content = UText.RestartNow;
            ok.Content = UText.Dismiss;
            postpone.Content = UText.Postpone;
            if (final)
            {
                // Only "Restart now", as the main button.
                now.Visibility = ok.Visibility = postpone.Visibility = Visibility.Collapsed;
                schedule.Visibility = Visibility.Visible;
                schedule.Content = UText.RestartNow;
            }
            else if (picking)
            {
                ok.Visibility = postpone.Visibility = Visibility.Collapsed;
                now.Visibility = Visibility.Visible;
                schedule.Visibility = canPostpone ? Visibility.Visible : Visibility.Collapsed;
                schedule.Content = UText.Schedule;
            }
            else
            {
                schedule.Visibility = Visibility.Collapsed;
                now.Visibility = ok.Visibility = Visibility.Visible;
                postpone.Visibility = canPostpone ? Visibility.Visible : Visibility.Collapsed;
            }
            Tick();
        }

        // FillChoices offers restart times: in 1, 2, 4 and 8 hours while
        // before the deadline, and the deadline itself.
        void FillChoices(RestartPlan p)
        {
            var panel = Ui.Find<WrapPanel>(root, "Choices");
            panel.Children.Clear();
            chips.Clear();
            var by = p.ByTime;
            var now = DateTime.UtcNow;
            var times = new List<(DateTime at, bool latest)>();
            foreach (var h in new[] { 1, 2, 4, 8 })
            {
                var t = now.AddHours(h);
                if (t < by.AddMinutes(-10)) times.Add((RoundTo5(t), false));
            }
            times.Add((by, true));
            foreach (var (at, latest) in times)
            {
                var chip = new RadioButton { Content = UText.Choice(at, latest), Tag = at, GroupName = "restart", Style = (Style)root.FindResource("Chip") };
                chip.IsChecked = Math.Abs((at - p.AtTime).TotalMinutes) < 1 || (latest && !chips.Exists(c => c.IsChecked == true));
                chips.Add(chip);
                panel.Children.Add(chip);
            }
        }

        static DateTime RoundTo5(DateTime t)
        {
            var m = (t.Minute + 4) / 5 * 5;
            return new DateTime(t.Year, t.Month, t.Day, t.Hour, 0, 0, DateTimeKind.Utc).AddMinutes(m);
        }

        void Tick()
        {
            if (ShownPhase != RestartPlan.Final) return;
            var left = Plan.AtTime - DateTime.UtcNow;
            if (left < TimeSpan.Zero) left = TimeSpan.Zero;
            Ui.Find<TextBlock>(root, "TimerText").Text = left.TotalHours >= 1 ? left.ToString(@"h\:mm\:ss") : left.ToString(@"m\:ss");
            var total = TimeSpan.FromMinutes(Math.Max(Plan.FinalMinutes, 1));
            ((ScaleTransform)Ui.Find<Border>(root, "TimerBar").RenderTransform).ScaleX = Math.Max(0, Math.Min(1, left.TotalSeconds / total.TotalSeconds));
        }

        // Dismiss closes the question or warning; the planned time stays.
        void Dismiss()
        {
            if (ShownPhase == RestartPlan.Final) return;
            if (ShownPhase == RestartPlan.Ask) onAck?.Invoke();
            CloseQuietly();
        }

        public void CloseQuietly()
        {
            closing = true;
            tick.Stop();
            Close();
        }

        protected override void OnClosing(CancelEventArgs e)
        {
            if (!closing) e.Cancel = true; // Alt+F4 is no choice
            base.OnClosing(e);
        }
    }
}
