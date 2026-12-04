using ChromeTranslateRepair.Desktop;
using Xunit;

namespace ChromeTranslateRepair.Desktop.Tests;

public sealed class StartupOptionsTests
{
    [Theory]
    [InlineData("--minimized")]
    [InlineData("--MINIMIZED")]
    [InlineData("--other", "--minimized")]
    public void DetectStartMinimizedFlag(params string[] args)
    {
        Assert.True(StartupOptions.StartsMinimized(args));
    }

    [Fact]
    public void NoArgumentsDoNotStartMinimized()
    {
        Assert.False(StartupOptions.StartsMinimized(Array.Empty<string>()));
    }

    [Theory]
    [InlineData("--elevated")]
    [InlineData("minimized")]
    public void IgnoreUnrelatedArguments(string arg)
    {
        Assert.False(StartupOptions.StartsMinimized(new[] { arg }));
    }
}
