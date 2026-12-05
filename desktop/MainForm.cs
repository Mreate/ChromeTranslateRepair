using System.Diagnostics;
using System.Drawing;
using System.Net.Http.Headers;
using System.Text;
using System.Text.Json;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace ChromeTranslateRepair.Desktop;

internal sealed class MainForm : Form
{
    private const string BackendFileName = "ChromeTranslateRepair.Backend.exe";
    private const string UiUrlPrefix = "CTR_UI_URL=";

    private readonly EventWaitHandle _activationEvent;
    private readonly WebView2 _webView = new() { Dock = DockStyle.Fill };
    private readonly Label _status = new()
    {
        Dock = DockStyle.Top,
        Height = 44,
        Text = "正在启动管理界面…",
        TextAlign = ContentAlignment.MiddleCenter,
        ForeColor = System.Drawing.Color.FromArgb(90, 90, 90),
    };

    private readonly string _preferencesPath = ShellPreferences.DefaultPath;
    private readonly ShellPreferences _preferences;
    private readonly NotifyIcon _trayIcon;
    private readonly ContextMenuStrip _trayMenu;
    private Process? _backend;
    private string? _uiUrl;
    private string? _token;
    private string? _allowedOrigin;
    private RegisteredWaitHandle? _activationWait;
    private FormWindowState _windowStateBeforeTray = FormWindowState.Normal;
    private bool _trayReady;
    private bool _trayBalloonShown;
    private bool _startMinimized;
    private volatile bool _allowClose;
    private volatile bool _quitStarted;

    private bool MinimizeToTray => _preferences.MinimizeToTray;

    public MainForm(EventWaitHandle activationEvent, bool startMinimized = false)
    {
        _activationEvent = activationEvent;
        _startMinimized = startMinimized;
        _preferences = ShellPreferences.Load(_preferencesPath);
        _trayMenu = new ContextMenuStrip();
        var openItem = new ToolStripMenuItem("打开主窗口");
        openItem.Click += (_, _) => RestoreFromTray();
        var exitItem = new ToolStripMenuItem("退出程序");
        exitItem.Click += (_, _) => ConfirmAndQuit();
        _trayMenu.Items.AddRange(new ToolStripItem[] { openItem, exitItem });
        var appIcon = LoadAppIcon();
        _trayIcon = new NotifyIcon
        {
            Icon = appIcon,
            Text = "Chrome 翻译修复",
            ContextMenuStrip = _trayMenu,
            Visible = false,
        };
        _trayIcon.DoubleClick += (_, _) => RestoreFromTray();

        Icon = appIcon;
        Text = "Chrome 翻译修复";
        StartPosition = FormStartPosition.CenterScreen;
        MinimumSize = new System.Drawing.Size(760, 560);
        Size = new System.Drawing.Size(1080, 760);
        BackColor = System.Drawing.Color.White;

        Controls.Add(_webView);
        Controls.Add(_status);

        if (_startMinimized)
        {
            ShowInTaskbar = false;
            WindowState = FormWindowState.Minimized;
        }

        _activationWait = ThreadPool.RegisterWaitForSingleObject(
            _activationEvent,
            static (state, timedOut) =>
            {
                if (timedOut || state is not MainForm form || form.IsDisposed)
                {
                    return;
                }

                try
                {
                    form.BeginInvoke(() =>
                    {
                        if (form.IsDisposed)
                        {
                            return;
                        }

                        form.RestoreFromTray();
                    });
                }
                catch (InvalidOperationException)
                {
                    // The window can close between the wait callback and BeginInvoke.
                }
            },
            this,
            Timeout.Infinite,
            executeOnlyOnce: false);
    }

    protected override async void OnShown(EventArgs e)
    {
        base.OnShown(e);
        try
        {
            await StartBackendAsync();
        }
        catch (Exception ex)
        {
            ShowFailure("无法启动管理界面", ex);
        }
    }

    private async Task StartBackendAsync()
    {
        var backendPath = Path.Combine(AppContext.BaseDirectory, BackendFileName);
        if (!File.Exists(backendPath))
        {
            throw new FileNotFoundException("找不到翻译后端程序。", backendPath);
        }

        var startInfo = new ProcessStartInfo(backendPath)
        {
            UseShellExecute = false,
            CreateNoWindow = true,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        startInfo.ArgumentList.Add("--desktop-backend");
        startInfo.ArgumentList.Add("--user");
        startInfo.ArgumentList.Add($@"{Environment.UserDomainName}\{Environment.UserName}");
        startInfo.ArgumentList.Add("--data-dir");
        startInfo.ArgumentList.Add(GetDataDirectory());
        using (var shellProcess = Process.GetCurrentProcess())
        {
            startInfo.ArgumentList.Add("--parent-pid");
            startInfo.ArgumentList.Add(Environment.ProcessId.ToString());
            startInfo.ArgumentList.Add("--parent-created");
            startInfo.ArgumentList.Add(shellProcess.StartTime.ToFileTimeUtc().ToString(System.Globalization.CultureInfo.InvariantCulture));
        }

        var backend = new Process
        {
            StartInfo = startInfo,
            EnableRaisingEvents = true,
        };
        var standardError = new StringBuilder();
        backend.ErrorDataReceived += (_, args) =>
        {
            if (!string.IsNullOrEmpty(args.Data))
            {
                standardError.AppendLine(args.Data);
            }
        };
        backend.Exited += BackendExited;

        if (!backend.Start())
        {
            backend.Dispose();
            throw new InvalidOperationException("翻译后端进程启动失败。");
        }

        _backend = backend;
        // ReadLineAsync below owns stdout. BeginOutputReadLine would mix the
        // synchronous StandardOutput API with asynchronous stream reads.
        backend.BeginErrorReadLine();

        using var timeout = new CancellationTokenSource(TimeSpan.FromSeconds(30));
        string? uiUrl = null;
        while (!backend.HasExited)
        {
            var line = await backend.StandardOutput.ReadLineAsync(timeout.Token);
            if (line is null)
            {
                break;
            }
            if (line.StartsWith(UiUrlPrefix, StringComparison.Ordinal))
            {
                uiUrl = line[UiUrlPrefix.Length..].Trim();
                break;
            }
        }

        if (backend.HasExited)
        {
            throw new InvalidOperationException($"翻译后端提前退出（{backend.ExitCode}）。\n{standardError}");
        }
        if (!TryParseUiUrl(uiUrl, out var parsedUri, out var token))
        {
            throw new InvalidOperationException("翻译后端返回了无效的管理地址。");
        }

        _uiUrl = parsedUri.AbsoluteUri;
        _token = token;
        _allowedOrigin = parsedUri.GetLeftPart(UriPartial.Authority);
        await InitializeWebViewAsync(parsedUri);
    }

    private async Task InitializeWebViewAsync(Uri parsedUri)
    {
        _status.Text = "正在加载管理界面…";
        _status.Visible = true;
        var userDataDirectory = Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
            "ChromeTranslateRepair",
            "webview2");
        Directory.CreateDirectory(userDataDirectory);

        var environment = await CoreWebView2Environment.CreateAsync(
            browserExecutableFolder: null,
            userDataFolder: userDataDirectory);
        await _webView.EnsureCoreWebView2Async(environment);
        ConfigureWebView();
        _status.Visible = false;
        _webView.Source = parsedUri;
    }

    internal static string GetDataDirectory()
    {
        var configured = Environment.GetEnvironmentVariable("CTR_DATA_DIR");
        if (!string.IsNullOrWhiteSpace(configured))
        {
            var configuredPath = Path.GetFullPath(configured);
            Directory.CreateDirectory(configuredPath);
            return configuredPath;
        }

        // An installed copy lives under Program Files, where per-user UI state
        // must not be written. A portable/debug copy keeps its data beside the
        // executable when that directory is writable.
        var baseDir = AppContext.BaseDirectory;
        if (!IsUnderDirectory(baseDir, Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles)) &&
            !IsUnderDirectory(baseDir, Environment.GetFolderPath(Environment.SpecialFolder.ProgramFilesX86)))
        {
            var portable = Path.Combine(baseDir, "data");
            try
            {
                Directory.CreateDirectory(portable);
                var probe = Path.Combine(portable, $".ctr-shell-write-{Guid.NewGuid():N}");
                File.WriteAllText(probe, string.Empty);
                File.Delete(probe);
                return portable;
            }
            catch (Exception)
            {
                // Fall through to the per-user location below.
            }
        }

        // The UI backend is a per-user process; keep its URL, logs and error
        // reports out of the machine-wide install directory.
        var uiData = Path.Combine(
            Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
            "ChromeTranslateRepair",
            "ui");
        Directory.CreateDirectory(uiData);
        return uiData;
    }

    private static Icon LoadAppIcon()
    {
        try
        {
            var executable = Environment.ProcessPath ?? Application.ExecutablePath;
            return Icon.ExtractAssociatedIcon(executable) ?? SystemIcons.Application;
        }
        catch (Exception)
        {
            return SystemIcons.Application;
        }
    }

    private static bool IsUnderDirectory(string path, string root)
    {
        if (string.IsNullOrWhiteSpace(path) || string.IsNullOrWhiteSpace(root))
        {
            return false;
        }

        var fullPath = Path.GetFullPath(path);
        var fullRoot = Path.GetFullPath(root).TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar)
            + Path.DirectorySeparatorChar;
        return fullPath.StartsWith(fullRoot, StringComparison.OrdinalIgnoreCase) ||
               string.Equals(fullPath.TrimEnd(Path.DirectorySeparatorChar), fullRoot.TrimEnd(Path.DirectorySeparatorChar),
                   StringComparison.OrdinalIgnoreCase);
    }

    internal static bool TryParseUiUrl(string? value, out Uri uri, out string token)
    {
        uri = null!;
        token = string.Empty;
        if (!Uri.TryCreate(value, UriKind.Absolute, out var candidate) ||
            candidate.Scheme != Uri.UriSchemeHttp ||
            !string.Equals(candidate.Host, "127.0.0.1", StringComparison.Ordinal) ||
            candidate.IsDefaultPort ||
            candidate.AbsolutePath != "/")
        {
            return false;
        }

        var fragment = candidate.Fragment.TrimStart('#');
        foreach (var part in fragment.Split('&', StringSplitOptions.RemoveEmptyEntries))
        {
            var separator = part.IndexOf('=');
            if (separator <= 0)
            {
                continue;
            }
            if (part[..separator] == "t")
            {
                token = Uri.UnescapeDataString(part[(separator + 1)..]);
                if (token.Length > 0)
                {
                    uri = candidate;
                    return true;
                }
                return false;
            }
        }

        return false;
    }

    private void ConfigureWebView()
    {
        var core = _webView.CoreWebView2;
        core.Settings.AreDefaultContextMenusEnabled = false;
        core.Settings.AreDevToolsEnabled = false;
        core.Settings.IsStatusBarEnabled = false;
        core.Settings.IsBuiltInErrorPageEnabled = false;
        core.Settings.IsWebMessageEnabled = true;
        core.WebMessageReceived += (_, args) =>
        {
            if (!Uri.TryCreate(args.Source, UriKind.Absolute, out var sourceUri) ||
                !string.Equals(sourceUri.GetLeftPart(UriPartial.Authority), _allowedOrigin, StringComparison.Ordinal))
            {
                return;
            }
            var message = args.TryGetWebMessageAsString();
            if (!string.IsNullOrEmpty(message)) HandleWebMessage(message);
        };
        core.NewWindowRequested += (_, args) => args.Handled = true;
        core.WindowCloseRequested += (_, _) =>
        {
            // The trusted page calls window.close() after POSTing /api/quit.
            // Keep the shell alive until the backend confirms cleanup; a
            // failed cleanup must leave the recovery UI available.
            if (!IsDisposed && !_quitStarted)
            {
                _ = QuitBackendAsync();
            }
        };
        core.NavigationStarting += (_, args) =>
        {
            if (!Uri.TryCreate(args.Uri, UriKind.Absolute, out var navigationUri) ||
                !string.Equals(navigationUri.GetLeftPart(UriPartial.Authority), _allowedOrigin, StringComparison.Ordinal))
            {
                args.Cancel = true;
            }
        };
        core.NavigationCompleted += (_, args) =>
        {
            if (IsDisposed)
            {
                return;
            }

            if (args.IsSuccess)
            {
                _trayReady = true;
                _status.Visible = false;
                UpdateTrayVisibility();
                PostTrayPreference();
                if (_startMinimized)
                {
                    _startMinimized = false;
                    HideToTray(force: true);
                }
                return;
            }

            if (_startMinimized)
            {
                _startMinimized = false;
                RestoreFromTray();
            }
            _status.Text = $"管理界面加载失败：{args.WebErrorStatus}";
            _status.Visible = true;
        };
        core.ProcessFailed += (_, args) =>
        {
            if (!IsDisposed)
            {
                ShowFailure("内嵌界面进程异常", new InvalidOperationException(args.ProcessFailedKind.ToString()));
            }
        };
    }

    private void HandleWebMessage(string message)
    {
        try
        {
            using var document = JsonDocument.Parse(message);
            var root = document.RootElement;
            if (root.ValueKind != JsonValueKind.Object ||
                !root.TryGetProperty("type", out var typeValue) ||
                typeValue.ValueKind != JsonValueKind.String)
            {
                return;
            }

            switch (typeValue.GetString())
            {
                case "setTrayPreference" when root.TryGetProperty("value", out var value) && value.ValueKind is JsonValueKind.True or JsonValueKind.False:
                    SetMinimizeToTray(value.GetBoolean());
                    break;
                case "exit":
                    if (!_quitStarted) _ = QuitBackendAsync();
                    break;
            }
        }
        catch (JsonException)
        {
            // Ignore malformed or unknown messages from the page.
        }
    }

    private void SetMinimizeToTray(bool value)
    {
        var previous = MinimizeToTray;
        _preferences.SetMinimizeToTray(value);
        try
        {
            _preferences.Save(_preferencesPath);
        }
        catch (Exception)
        {
            _preferences.SetMinimizeToTray(previous);
            PostWebMessage(JsonSerializer.Serialize(new { type = "trayPreferenceError", value = previous }));
            return;
        }

        UpdateTrayVisibility();
        if (!value && !Visible) RestoreFromTray();
        PostTrayPreference();
    }

    private void PostTrayPreference()
    {
        PostWebMessage(JsonSerializer.Serialize(new { type = "trayPreference", value = MinimizeToTray }));
    }

    private void PostWebMessage(string json)
    {
        if (!IsDisposed && _webView.CoreWebView2 is not null)
        {
            _webView.CoreWebView2.PostWebMessageAsString(json);
        }
    }

    private void UpdateTrayVisibility()
    {
        _trayIcon.Visible = _trayReady && (MinimizeToTray || !Visible);
    }

    private void HideToTray(bool force = false)
    {
        if (!_trayReady || (!force && !MinimizeToTray)) return;
        _windowStateBeforeTray = WindowState;
        ShowInTaskbar = false;
        Hide();
        _trayIcon.Visible = true;
        if (!_trayBalloonShown)
        {
            _trayBalloonShown = true;
            _trayIcon.ShowBalloonTip(2500, "Chrome 翻译修复", "程序仍在运行。双击图标恢复，右键可退出。", ToolTipIcon.Info);
        }
    }

    internal void RestoreFromTray()
    {
        _startMinimized = false;
        if (IsDisposed) return;
        ShowInTaskbar = true;
        if (!Visible)
        {
            Show();
            WindowState = _windowStateBeforeTray == FormWindowState.Minimized ? FormWindowState.Normal : _windowStateBeforeTray;
        }
        else if (WindowState == FormWindowState.Minimized)
        {
            WindowState = FormWindowState.Normal;
        }
        Activate();
        UpdateTrayVisibility();
    }

    private void ConfirmAndQuit()
    {
        if (_allowClose || _quitStarted) return;
        var answer = MessageBox.Show(
            this,
            "确定退出吗？退出管理界面不会停止 Windows 服务；如需关闭翻译，请先在界面中关闭翻译。",
            "退出 Chrome 翻译修复",
            MessageBoxButtons.YesNo,
            MessageBoxIcon.Question,
            MessageBoxDefaultButton.Button2);
        if (answer == DialogResult.Yes && !_quitStarted)
        {
            _ = QuitBackendAsync();
        }
    }

    private void BackendExited(object? sender, EventArgs e)
    {
        if (IsDisposed)
        {
            return;
        }

        try
        {
            BeginInvoke(() =>
            {
                if (IsDisposed)
                {
                    return;
                }

                var backend = _backend;
                var exitCode = backend?.ExitCode ?? -1;
                if (!_allowClose && backend is not null && exitCode != 0)
                {
                    ShowFailure("本地管理服务已退出", new InvalidOperationException($"退出码：{exitCode}"));
                }
                _allowClose = true;
                Close();
            });
        }
        catch (InvalidOperationException)
        {
            // The form is already closing.
        }
    }

    protected override void OnFormClosing(FormClosingEventArgs e)
    {
        base.OnFormClosing(e);
        if (_allowClose)
        {
            return;
        }
        if (e.CloseReason == CloseReason.WindowsShutDown)
        {
            // The Go backend has its own WM_QUERYENDSESSION/WM_ENDSESSION
            // cleanup. Never block shutdown with a modal confirmation.
            return;
        }
        if (e.CloseReason is CloseReason.TaskManagerClosing or CloseReason.ApplicationExitCall)
        {
            e.Cancel = true;
            if (!_quitStarted)
            {
                _ = QuitBackendAsync();
            }
            return;
        }
        if (TrayPolicy.ShouldHideToTray(e.CloseReason, _allowClose, _quitStarted, _trayReady, MinimizeToTray))
        {
            e.Cancel = true;
            HideToTray();
            return;
        }
        if (_uiUrl is null && (_backend is null || _backend.HasExited))
        {
            return;
        }
        if (_quitStarted)
        {
            e.Cancel = true;
            return;
        }

        e.Cancel = true;
        ConfirmAndQuit();
    }

    private async Task QuitBackendAsync()
    {
        if (_quitStarted)
        {
            return;
        }
        _quitStarted = true;

        try
        {
            if (_uiUrl is null || _token is null)
            {
                // Startup failed before the authenticated UI handshake. This
                // process cannot have enabled translation, so do not leave a
                // duplicate hidden backend behind.
                if (_backend is { HasExited: false })
                {
                    _backend.Kill(entireProcessTree: true);
                }
                _allowClose = true;
                if (!IsDisposed)
                {
                    BeginInvoke(Close);
                }
                return;
            }

            var uri = new Uri(_uiUrl);
            using var client = new HttpClient { Timeout = TimeSpan.FromSeconds(15) };
            using (var request = new HttpRequestMessage(HttpMethod.Post, new Uri(uri, "/api/quit")))
            {
                request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", _token);
                using var response = await client.SendAsync(request);
                response.EnsureSuccessStatusCode();
            }

            var deadline = DateTime.UtcNow.AddSeconds(35);
            while (_backend is { HasExited: false })
            {
                try
                {
                    using var statusRequest = new HttpRequestMessage(HttpMethod.Get, new Uri(uri, "/api/status"));
                    statusRequest.Headers.Authorization = new AuthenticationHeaderValue("Bearer", _token);
                    using var statusResponse = await client.SendAsync(statusRequest);
                    statusResponse.EnsureSuccessStatusCode();
                    using var statusJson = JsonDocument.Parse(await statusResponse.Content.ReadAsStringAsync());
                    var status = statusJson.RootElement;
                    var cleanupError = status.TryGetProperty("cleanup_error", out var cleanupValue) ? cleanupValue.GetString() : null;
                    if (!string.IsNullOrWhiteSpace(cleanupError))
                    {
                        throw new InvalidOperationException("系统清理未完成：" + cleanupError);
                    }
                }
                catch (HttpRequestException) when (_backend is { HasExited: false })
                {
                    // The listener can disappear just before the process exits.
                }

                if (DateTime.UtcNow >= deadline)
                {
                    throw new TimeoutException("等待本地服务完成清理超时。请查看页面中的清理错误后重试。");
                }
                await Task.Delay(200);
            }

            if (_backend is not null && _backend.ExitCode != 0)
            {
                throw new InvalidOperationException($"本地服务退出码异常：{_backend.ExitCode}");
            }

            _allowClose = true;
            if (!IsDisposed)
            {
                BeginInvoke(Close);
            }
        }
        catch (Exception ex)
        {
            _quitStarted = false;
            if (!IsDisposed)
            {
                BeginInvoke(() => ShowFailure("无法安全退出", ex));
            }
        }
    }

    private void ShowFailure(string title, Exception exception)
    {
        if (!Visible) RestoreFromTray();
        _status.Text = $"{title}：{exception.Message}";
        _status.Visible = true;
        try
        {
            File.AppendAllText(Path.Combine(GetDataDirectory(), "desktop-error.log"), exception + Environment.NewLine);
        }
        catch (Exception)
        {
            // Diagnostics must never hide the original startup failure.
        }
        MessageBox.Show(this, exception.Message, title, MessageBoxButtons.OK, MessageBoxIcon.Error);
    }

    protected override void OnFormClosed(FormClosedEventArgs e)
    {
        _activationWait?.Unregister(null);
        _trayIcon.Visible = false;
        _trayIcon.Dispose();
        _trayMenu.Dispose();
        _backend?.Dispose();
        base.OnFormClosed(e);
    }
}
