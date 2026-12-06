using ChromeTranslateRepair.Desktop;
using Xunit;

namespace ChromeTranslateRepair.Desktop.Tests;

public sealed class MainFormContractTests
{
    [Fact]
    public void TryParseUiUrlReturnsTheValidatedUriAndToken()
    {
        const string value = "http://127.0.0.1:51234/#theme=dark&t=one_time_token";

        Assert.True(MainForm.TryParseUiUrl(value, out var uri, out var token));
        Assert.NotNull(uri);
        Assert.Equal("http://127.0.0.1:51234/", uri.GetLeftPart(UriPartial.Path));
        Assert.Equal("127.0.0.1", uri.Host);
        Assert.Equal(51234, uri.Port);
        Assert.Equal("one_time_token", token);
    }

    [Fact]
    public void GetDataDirectoryCreatesConfiguredDirectory()
    {
        var root = Path.Combine(Path.GetTempPath(), $"ctr-data-test-{Guid.NewGuid():N}");
        var configured = Path.Combine(root, "nested", "state");
        var previous = Environment.GetEnvironmentVariable("CTR_DATA_DIR");
        try
        {
            Environment.SetEnvironmentVariable("CTR_DATA_DIR", configured);
            Assert.Equal(Path.GetFullPath(configured), MainForm.GetDataDirectory());
            Assert.True(Directory.Exists(configured));
        }
        finally
        {
            Environment.SetEnvironmentVariable("CTR_DATA_DIR", previous);
            if (Directory.Exists(root)) Directory.Delete(root, recursive: true);
        }
    }

    [Fact]
    public void MatchesInstallDirectoryUsesTheRegisteredDirectoryAndTrailingSeparators()
    {
        var root = Path.Combine(Path.GetTempPath(), $"ctr-install-test-{Guid.NewGuid():N}");
        var installed = Path.Combine(root, "ChromeTranslateRepair");
        try
        {
            Assert.True(MainForm.MatchesInstallDirectory(installed, installed + Path.DirectorySeparatorChar));
            Assert.True(MainForm.MatchesInstallDirectory(installed.ToUpperInvariant(), installed));
            Assert.False(MainForm.MatchesInstallDirectory(installed, Path.Combine(root, "Other")));
            Assert.False(MainForm.MatchesInstallDirectory(null, installed));
            Assert.False(MainForm.MatchesInstallDirectory("", installed));
        }
        finally
        {
            if (Directory.Exists(root)) Directory.Delete(root, recursive: true);
        }
    }

    [Fact]
    public void QuitConfirmationTextOmitsTheServiceReminderWhenTranslationIsOff()
    {
        Assert.Equal("确定退出吗？", MainForm.QuitConfirmationText(false, false));
    }

    [Fact]
    public void QuitConfirmationTextKeepsTheServiceWarningWhenTranslationIsOn()
    {
        Assert.Contains("如需关闭翻译", MainForm.QuitConfirmationText(false, true));
    }

    [Fact]
    public void QuitConfirmationTextExplainsPortableCleanup()
    {
        Assert.Contains("便携版退出后会关闭本地翻译服务", MainForm.QuitConfirmationText(true, null));
    }

    [Theory]
    [InlineData(null)]
    [InlineData("")]
    [InlineData("not a uri")]
    [InlineData("https://127.0.0.1:51234/#t=token")]
    [InlineData("http://127.0.0.1/#t=token")]
    [InlineData("http://example.com:51234/#t=token")]
    [InlineData("http://127.0.0.1:51234/not-root#t=token")]
    [InlineData("http://127.0.0.1:51234/#theme=dark")]
    [InlineData("http://127.0.0.1:51234/#t=")]
    public void TryParseUiUrlRejectsUnsafeOrIncompleteAddresses(string? value)
    {
        Assert.False(MainForm.TryParseUiUrl(value, out var uri, out var token));
        Assert.Null(uri);
        Assert.Empty(token);
    }
}
