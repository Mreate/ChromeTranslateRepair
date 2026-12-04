using System.Text.Json;

namespace ChromeTranslateRepair.Desktop;

internal sealed class ShellPreferences
{
    public bool MinimizeToTray { get; private set; }

    public void SetMinimizeToTray(bool value) => MinimizeToTray = value;

    public static string DefaultPath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
        "ChromeTranslateRepair",
        "shell-settings.json");

    public static ShellPreferences Load(string path)
    {
        try
        {
            if (!File.Exists(path)) return new ShellPreferences();
            using var document = JsonDocument.Parse(File.ReadAllText(path));
            if (document.RootElement.ValueKind == JsonValueKind.Object &&
                document.RootElement.TryGetProperty("minimizeToTray", out var value) &&
                value.ValueKind is JsonValueKind.True or JsonValueKind.False)
            {
                return new ShellPreferences { MinimizeToTray = value.GetBoolean() };
            }
        }
        catch (Exception)
        {
            // A corrupt or inaccessible preference file must not prevent startup.
        }
        return new ShellPreferences();
    }

    public void Save(string path)
    {
        Directory.CreateDirectory(Path.GetDirectoryName(path)!);
        var temporary = path + ".tmp";
        var json = JsonSerializer.Serialize(new { minimizeToTray = MinimizeToTray });
        File.WriteAllText(temporary, json);
        File.Move(temporary, path, overwrite: true);
    }
}
