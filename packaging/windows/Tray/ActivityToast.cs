using System;
using System.ComponentModel;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Media;
using System.Windows.Media.Animation;
using System.Windows.Shapes;
using System.Windows.Threading;

namespace FleetWarden.Tray
{
    // A short notification at the bottom right about what FleetWarden does
    // (a program is installed or removed, updates install). It closes by
    // itself a few seconds after the work is done.
    public sealed class ActivityToast : Window
    {
        const string Layout = @"
<Border " + Ui.Ns + @" Width='360' Margin='16' CornerRadius='12' Background='{DynamicResource Surface}' BorderBrush='{DynamicResource Line}' BorderThickness='1'
        TextElement.FontFamily='Segoe UI Variable Text, Segoe UI' TextElement.Foreground='{DynamicResource Fg}'>
  <Border.Effect><DropShadowEffect BlurRadius='24' ShadowDepth='5' Direction='270' Opacity='0.24' Color='#000000'/></Border.Effect>
  <Grid Margin='16,14,10,14'>
    <Grid.ColumnDefinitions><ColumnDefinition Width='Auto'/><ColumnDefinition Width='*'/><ColumnDefinition Width='Auto'/></Grid.ColumnDefinitions>
    <Grid x:Name='Icon' Width='32' Height='32' VerticalAlignment='Top' Margin='0,2,12,0'/>
    <StackPanel Grid.Column='1'>
      <TextBlock x:Name='Product' FontSize='11' Foreground='{DynamicResource Muted}'/>
      <TextBlock x:Name='Heading' Margin='0,3,0,0' FontSize='14' FontWeight='SemiBold' TextWrapping='Wrap'/>
      <TextBlock x:Name='Body' Margin='0,3,0,0' FontSize='12' LineHeight='17' TextWrapping='Wrap' Foreground='{DynamicResource Muted}'/>
    </StackPanel>
    <Button x:Name='X' Grid.Column='2' Width='26' Height='26' VerticalAlignment='Top' Cursor='Hand' Background='Transparent' BorderThickness='0' Foreground='{DynamicResource Muted}' FocusVisualStyle='{x:Null}'>
      <Button.Template>
        <ControlTemplate TargetType='Button'>
          <Border x:Name='Bd' CornerRadius='6' Background='Transparent'><ContentPresenter HorizontalAlignment='Center' VerticalAlignment='Center'/></Border>
          <ControlTemplate.Triggers><Trigger Property='IsMouseOver' Value='True'><Setter TargetName='Bd' Property='Background' Value='{DynamicResource Surface2}'/></Trigger></ControlTemplate.Triggers>
        </ControlTemplate>
      </Button.Template>
      <Path Data='M0,0 L8,8 M8,0 L0,8' Stroke='{DynamicResource Muted}' StrokeThickness='1.5' StrokeStartLineCap='Round' StrokeEndLineCap='Round'/>
    </Button>
  </Grid>
</Border>";

        public ActivityNote Note { get; private set; }
        readonly FrameworkElement root;
        readonly DispatcherTimer timer = new DispatcherTimer();
        readonly bool animate;

        public ActivityToast(ActivityNote a, bool animate = true)
        {
            this.animate = animate;
            Title = UText.Product(a.ProductName);
            WindowStyle = WindowStyle.None;
            AllowsTransparency = true;
            Background = Brushes.Transparent;
            ResizeMode = ResizeMode.NoResize;
            Topmost = true;
            ShowInTaskbar = false;
            ShowActivated = false;
            SizeToContent = SizeToContent.WidthAndHeight;
            Theme.Apply(Resources, a.AccentColor);
            root = Ui.Parse(Layout);
            Content = root;
            Ui.Find<Button>(root, "X").Click += (s, e) => Close();
            timer.Tick += (s, e) => { timer.Stop(); Close(); };
            Apply(a);
            Loaded += (s, e) => BottomStack.Add(this);
            if (animate)
            {
                Opacity = 0;
                Loaded += (s, e) => BeginAnimation(OpacityProperty, new DoubleAnimation(1, TimeSpan.FromMilliseconds(220)));
            }
        }

        public void Apply(ActivityNote a)
        {
            Note = a;
            Ui.Text(root, "Product", UText.ManagedBy(a.ProductName));
            Ui.Text(root, "Heading", UText.ActivityTitle(a));
            Ui.Text(root, "Body", UText.ActivityBody(a));
            var icon = Ui.Find<Grid>(root, "Icon");
            icon.Children.Clear();
            var key = a.State == ActivityNote.Done ? "Success" : a.State == ActivityNote.Failed ? "Danger" : "Accent";
            var c = ((SolidColorBrush)Resources[key]).Color;
            icon.Children.Add(new Ellipse { Fill = new SolidColorBrush(Color.FromArgb(0x26, c.R, c.G, c.B)) });
            if (a.State == ActivityNote.Running)
            {
                // A turning arc.
                var arc = new Path
                {
                    Data = Geometry.Parse("M16,6 A10,10 0 0 1 26,16"), Stroke = (Brush)Resources["Accent"], StrokeThickness = 2.5,
                    StrokeStartLineCap = PenLineCap.Round, StrokeEndLineCap = PenLineCap.Round, RenderTransformOrigin = new Point(0.5, 0.5),
                    RenderTransform = new RotateTransform(), Width = 32, Height = 32,
                };
                icon.Children.Add(arc);
                if (animate) arc.RenderTransform.BeginAnimation(RotateTransform.AngleProperty, new DoubleAnimation(0, 360, TimeSpan.FromSeconds(1)) { RepeatBehavior = RepeatBehavior.Forever });
                timer.Interval = TimeSpan.FromMinutes(15); // a job that never reports back
            }
            else
            {
                icon.Children.Add(new Path
                {
                    Data = Geometry.Parse(a.State == ActivityNote.Done ? "M10,16.5 L14.5,21 L22.5,12" : "M11.5,11.5 L20.5,20.5 M20.5,11.5 L11.5,20.5"),
                    Stroke = (Brush)Resources[key], StrokeThickness = 2.5, StrokeStartLineCap = PenLineCap.Round, StrokeEndLineCap = PenLineCap.Round,
                    StrokeLineJoin = PenLineJoin.Round, Width = 32, Height = 32,
                });
                timer.Interval = TimeSpan.FromSeconds(a.State == ActivityNote.Failed ? 15 : 8);
            }
            timer.Stop();
            timer.Start();
        }

        public void CloseQuietly()
        {
            timer.Stop();
            Close();
        }

        protected override void OnClosing(CancelEventArgs e)
        {
            timer.Stop();
            base.OnClosing(e);
        }
    }
}
