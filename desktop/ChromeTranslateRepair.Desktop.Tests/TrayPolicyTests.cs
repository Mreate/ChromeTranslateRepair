using System.Windows.Forms;
using ChromeTranslateRepair.Desktop;
using Xunit;

namespace ChromeTranslateRepair.Desktop.Tests;

public sealed class TrayPolicyTests
{
    [Fact]
    public void OnlyReadyUserCloseCanHideWhenEnabled()
    {
        Assert.True(TrayPolicy.ShouldHideToTray(CloseReason.UserClosing, false, false, true, true));
        Assert.False(TrayPolicy.ShouldHideToTray(CloseReason.UserClosing, false, false, true, false));
        Assert.False(TrayPolicy.ShouldHideToTray(CloseReason.UserClosing, false, false, false, true));
    }

    [Theory]
    [InlineData(CloseReason.WindowsShutDown)]
    [InlineData(CloseReason.TaskManagerClosing)]
    [InlineData(CloseReason.ApplicationExitCall)]
    [InlineData(CloseReason.FormOwnerClosing)]
    public void NonUserCloseNeverHides(CloseReason reason)
    {
        Assert.False(TrayPolicy.ShouldHideToTray(reason, false, false, true, true));
    }

    [Fact]
    public void ExitInProgressNeverHides()
    {
        Assert.False(TrayPolicy.ShouldHideToTray(CloseReason.UserClosing, false, true, true, true));
        Assert.False(TrayPolicy.ShouldHideToTray(CloseReason.UserClosing, true, false, true, true));
    }
}
