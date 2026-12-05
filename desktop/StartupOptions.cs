namespace ChromeTranslateRepair.Desktop;

internal static class StartupOptions
{
    // Allows launching the management shell directly in the notification area
    // instead of showing the main window.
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
