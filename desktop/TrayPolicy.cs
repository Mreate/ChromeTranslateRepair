namespace ChromeTranslateRepair.Desktop;

internal static class TrayPolicy
{
    public static bool ShouldHideToTray(
        CloseReason reason,
        bool allowClose,
        bool quitStarted,
        bool trayReady,
        bool minimizeToTray)
    {
        return reason == CloseReason.UserClosing &&
               !allowClose &&
               !quitStarted &&
               trayReady &&
               minimizeToTray;
    }
}
