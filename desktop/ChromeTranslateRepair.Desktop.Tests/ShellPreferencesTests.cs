using ChromeTranslateRepair.Desktop;
using Xunit;

namespace ChromeTranslateRepair.Desktop.Tests;

public sealed class ShellPreferencesTests
{
    [Fact]
    public void MissingOrCorruptFileUsesSafeDefault()
    {
        var path = Path.Combine(Path.GetTempPath(), $"ctr-preferences-{Guid.NewGuid():N}.json");
        try
        {
            Assert.False(ShellPreferences.Load(path).MinimizeToTray);
            File.WriteAllText(path, "not json");
            Assert.False(ShellPreferences.Load(path).MinimizeToTray);
        }
        finally
        {
            File.Delete(path);
        }
    }

    [Fact]
    public void SaveAndLoadRoundTrip()
    {
        var path = Path.Combine(Path.GetTempPath(), $"ctr-preferences-{Guid.NewGuid():N}.json");
        try
        {
            var preferences = new ShellPreferences();
            preferences.SetMinimizeToTray(true);
            preferences.Save(path);
            Assert.True(ShellPreferences.Load(path).MinimizeToTray);
        }
        finally
        {
            File.Delete(path);
        }
    }
}
