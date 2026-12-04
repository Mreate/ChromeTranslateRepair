namespace ChromeTranslateRepair.Desktop;

internal static class StartupOptions
{
    // The logon task created by the backend passes --minimized so the app opens
    // directly in the notification area instead of showing the main window.
    public static bool StartsMinimized(string[] args)
    {
        foreach (var arg in args)
        {
            if (string.Equals(arg, "--minimized", StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
        }

        return false;
    }
}
