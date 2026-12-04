using System.Threading;
using System.Windows.Forms;

namespace ChromeTranslateRepair.Desktop;

internal static class Program
{
    private const string InstanceMutexName = @"Global\ChromeTranslateRepair.Desktop";
    private const string ActivationEventName = @"Global\ChromeTranslateRepair.DesktopActivate";
    private const string SmokeMutexName = @"Local\ChromeTranslateRepair.Desktop.Smoke";
    private const string SmokeActivationEventName = @"Local\ChromeTranslateRepair.DesktopActivate.Smoke";

    [STAThread]
    private static void Main(string[] args)
    {
        var startMinimized = StartupOptions.StartsMinimized(args);
        var smoke = Environment.GetEnvironmentVariable("CTR_UI_SMOKE") == "1";
        var mutexName = smoke ? SmokeMutexName : InstanceMutexName;
        var eventName = smoke ? SmokeActivationEventName : ActivationEventName;
        using var instanceMutex = new Mutex(initiallyOwned: true, mutexName, out var createdNew);
        if (!createdNew)
        {
            SignalExistingInstance(eventName);
            return;
        }

        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        Application.SetHighDpiMode(HighDpiMode.PerMonitorV2);

        using var activationEvent = new EventWaitHandle(initialState: false, mode: EventResetMode.AutoReset, name: eventName);
        using var form = new MainForm(activationEvent, startMinimized);
        Application.Run(form);
    }

    private static void SignalExistingInstance(string eventName)
    {
        try
        {
            using var existing = EventWaitHandle.OpenExisting(eventName);
            existing.Set();
        }
        catch (UnauthorizedAccessException)
        {
            // A second elevated launch can reach the mutex but not an event
            // created with a restrictive ACL. The first instance still owns
            // the mutex, so there is nothing else to start.
        }
        catch (WaitHandleCannotBeOpenedException)
        {
            // The first process is between creating the mutex and the event.
        }
    }
}
