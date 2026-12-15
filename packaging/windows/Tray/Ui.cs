using System;
using System.Collections.Generic;
using System.Windows;
using System.Windows.Controls;
using System.Windows.Markup;
using System.Windows.Media;

namespace FleetWarden.Tray
{
    // Shared pieces of the pop-ups: XAML for buttons, choice chips and the
    // logo, and the stack of pop-ups at the bottom right of the screen.
    public static class Ui
    {
        public const string Ns = "xmlns='http://schemas.microsoft.com/winfx/2006/xaml/presentation' xmlns:x='http://schemas.microsoft.com/winfx/2006/xaml'";

        // Styles: Btn (rounded button), Chip (a radio button that looks like a pill).
        public const string Styles = @"
    <Style x:Key='Btn' TargetType='Button'>
      <Setter Property='Cursor' Value='Hand'/>
      <Setter Property='Height' Value='34'/>
      <Setter Property='Padding' Value='14,0'/>
      <Setter Property='FontSize' Value='13'/>
      <Setter Property='FontWeight' Value='SemiBold'/>
      <Setter Property='BorderThickness' Value='1'/>
      <Setter Property='FocusVisualStyle' Value='{x:Null}'/>
      <Setter Property='Template'>
        <Setter.Value>
          <ControlTemplate TargetType='Button'>
            <Border x:Name='Bd' CornerRadius='8' Background='{TemplateBinding Background}' BorderBrush='{TemplateBinding BorderBrush}'
                    BorderThickness='{TemplateBinding BorderThickness}' Padding='{TemplateBinding Padding}'>
              <ContentPresenter HorizontalAlignment='Center' VerticalAlignment='Center'/>
            </Border>
            <ControlTemplate.Triggers>
              <Trigger Property='IsMouseOver' Value='True'><Setter TargetName='Bd' Property='Opacity' Value='0.88'/></Trigger>
              <Trigger Property='IsPressed' Value='True'><Setter TargetName='Bd' Property='Opacity' Value='0.75'/></Trigger>
              <Trigger Property='IsKeyboardFocused' Value='True'><Setter TargetName='Bd' Property='BorderBrush' Value='{DynamicResource Fg}'/></Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>
    <Style x:Key='Chip' TargetType='RadioButton'>
      <Setter Property='Cursor' Value='Hand'/>
      <Setter Property='Margin' Value='0,0,6,6'/>
      <Setter Property='FontSize' Value='12'/>
      <Setter Property='FocusVisualStyle' Value='{x:Null}'/>
      <Setter Property='Foreground' Value='{DynamicResource Fg}'/>
      <Setter Property='Template'>
        <Setter.Value>
          <ControlTemplate TargetType='RadioButton'>
            <Border x:Name='Bd' CornerRadius='15' Padding='11,6' Background='{DynamicResource Surface2}' BorderBrush='{DynamicResource Line}' BorderThickness='1'>
              <ContentPresenter VerticalAlignment='Center'/>
            </Border>
            <ControlTemplate.Triggers>
              <Trigger Property='IsMouseOver' Value='True'><Setter TargetName='Bd' Property='BorderBrush' Value='{DynamicResource Muted}'/></Trigger>
              <Trigger Property='IsChecked' Value='True'>
                <Setter TargetName='Bd' Property='Background' Value='{DynamicResource AccentSoft}'/>
                <Setter TargetName='Bd' Property='BorderBrush' Value='{DynamicResource Accent}'/>
              </Trigger>
              <Trigger Property='IsKeyboardFocused' Value='True'><Setter TargetName='Bd' Property='BorderBrush' Value='{DynamicResource Fg}'/></Trigger>
            </ControlTemplate.Triggers>
          </ControlTemplate>
        </Setter.Value>
      </Setter>
    </Style>";

        // The FleetWarden shield (branding/fleetwarden/logo.svg).
        public const string Logo = @"
          <Canvas Width='64' Height='64'>
            <Path Fill='{DynamicResource Accent}' Data='M32,4 L8,13 L8,30 C8,45.5 18.2,56.6 32,60 C45.8,56.6 56,45.5 56,30 L56,13 Z'/>
            <Path Fill='{DynamicResource Inner}' Data='M32,10.5 L14,17.3 L14,30 C14,42 21.6,50.9 32,53.9 C42.4,50.9 50,42 50,30 L50,17.3 Z'/>
            <Path Stroke='{DynamicResource Dots}' StrokeThickness='2.2' StrokeStartLineCap='Round' StrokeEndLineCap='Round'
                  Data='M32,28.5 L32,33.5 M29,27 L24,34.5 M35,27 L40,34.5'/>
            <Ellipse Canvas.Left='27.5' Canvas.Top='19.5' Width='9' Height='9' Fill='#FFFFFF'/>
            <Ellipse Canvas.Left='18' Canvas.Top='34' Width='8' Height='8' Fill='{DynamicResource Dots}'/>
            <Ellipse Canvas.Left='38' Canvas.Top='34' Width='8' Height='8' Fill='{DynamicResource Dots}'/>
          </Canvas>";

        public static FrameworkElement Parse(string xaml) => (FrameworkElement)XamlReader.Parse(xaml);

        public static T Find<T>(FrameworkElement root, string name) where T : class => root.FindName(name) as T;

        public static void Text(FrameworkElement root, string name, string text)
        {
            if (root.FindName(name) is TextBlock t)
            {
                t.Text = text ?? "";
                t.Visibility = string.IsNullOrEmpty(text) ? Visibility.Collapsed : Visibility.Visible;
            }
        }

        public static void Show(FrameworkElement root, string name, bool visible)
        {
            if (root.FindName(name) is UIElement e) e.Visibility = visible ? Visibility.Visible : Visibility.Collapsed;
        }
    }

    // BottomStack places the pop-ups at the bottom right above each other, in
    // the order they appeared, so a notification never hides a question.
    public static class BottomStack
    {
        static readonly List<Window> windows = new List<Window>();

        public static void Add(Window w)
        {
            if (windows.Contains(w)) return;
            windows.Add(w);
            w.Closed += (s, e) => { windows.Remove(w); Layout(); };
            w.SizeChanged += (s, e) => Layout();
            w.IsVisibleChanged += (s, e) => Layout();
            Layout();
        }

        static bool laying;

        public static void Layout()
        {
            // Moving a window raises SizeChanged/IsVisibleChanged (and can close
            // one), which calls back into Layout and changes the list: work on a
            // copy and ignore re-entrant calls.
            if (laying) return;
            laying = true;
            try
            {
                var area = SystemParameters.WorkArea;
                var bottom = area.Bottom;
                foreach (var w in windows.ToArray())
                {
                    if (!w.IsVisible || w.ActualHeight <= 0) continue;
                    w.Left = area.Right - w.ActualWidth;
                    w.Top = bottom - w.ActualHeight;
                    bottom = w.Top + 16; // the shadow margins overlap
                }
            }
            finally
            {
                laying = false;
            }
        }
    }
}
