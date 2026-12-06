#define AppName "Chrome 翻译修复"
#define AppPublisher "Mreate"
#ifndef AppVersion
  #define AppVersion "1.0.0"
#endif

[Setup]
AppId={{5646D858-62C3-4372-A10A-EB665DBC40A9}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher={#AppPublisher}
DefaultDirName={autopf}\ChromeTranslateRepair
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
DisableDirPage=auto
DirExistsWarning=no
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
WizardStyle=modern
ShowLanguageDialog=no
LicenseFile=..\LICENSE
OutputDir=..\release
OutputBaseFilename=ChromeTranslateRepair-Setup
SetupIconFile=..\assets\branding\app.ico
UninstallDisplayIcon={app}\ChromeTranslateRepair.Desktop.exe
UninstallDisplayName={#AppName}
Compression=lzma2/ultra64
SolidCompression=yes
CloseApplications=no
RestartApplications=no
UsePreviousAppDir=yes
UsePreviousTasks=yes
SetupLogging=yes
VersionInfoCompany={#AppPublisher}
VersionInfoDescription={#AppName}
VersionInfoProductName={#AppName}
VersionInfoProductVersion={#AppVersion}
VersionInfoVersion={#AppVersion}.0

[Languages]
Name: "chinesesimplified"; MessagesFile: "Languages\ChineseSimplified.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "附加任务："; Flags: unchecked

[Dirs]
Name: "{app}\data"

[Registry]
Root: HKLM; Subkey: "SOFTWARE\ChromeTranslateRepair"; ValueType: string; ValueName: "InstallDir"; ValueData: "{app}"; Flags: uninsdeletekey

[InstallDelete]
Type: files; Name: "{app}\ChromeTranslateRepair.dll"
Type: files; Name: "{app}\ChromeTranslateRepair.deps.json"
Type: files; Name: "{app}\ChromeTranslateRepair.runtimeconfig.json"
Type: files; Name: "{app}\Microsoft.Web.WebView2.Wpf.dll"
Type: files; Name: "{app}\TRANSLATION_PROTOCOLS.md"
Type: files; Name: "{app}\ChromeTranslateRepair.zip"
Type: files; Name: "{app}\ChromeTranslateRepair-Portable.zip"
Type: files; Name: "{app}\ChromeTranslateRepair-Setup.wixpdb"
Type: files; Name: "{app}\ChromeTranslateRepair-Setup.msi"

[Files]
Source: "..\build\package-install\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\{#AppName}"; Filename: "{app}\ChromeTranslateRepair.exe"; IconFilename: "{app}\ChromeTranslateRepair.Desktop.exe"
Name: "{autoprograms}\卸载 {#AppName}"; Filename: "{uninstallexe}"; IconFilename: "{app}\ChromeTranslateRepair.Desktop.exe"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\ChromeTranslateRepair.exe"; IconFilename: "{app}\ChromeTranslateRepair.Desktop.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\ChromeTranslateRepair.CLI.exe"; Parameters: "service install"; Flags: runhidden waituntilterminated; StatusMsg: "正在注册翻译服务..."
Filename: "{app}\ChromeTranslateRepair.exe"; Description: "启动 {#AppName}"; Flags: nowait postinstall skipifsilent runascurrentuser

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/F /T /IM ChromeTranslateRepair.Desktop.exe"; Flags: runhidden waituntilterminated; RunOnceId: "CloseDesktopUI"
Filename: "{sys}\taskkill.exe"; Parameters: "/F /T /IM ChromeTranslateRepair.exe"; Flags: runhidden waituntilterminated; RunOnceId: "CloseOldDesktopShell"
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM ChromeTranslateRepair.Backend.exe"; Flags: runhidden waituntilterminated; RunOnceId: "CloseDesktopBackend"
Filename: "{app}\ChromeTranslateRepair.CLI.exe"; Parameters: "service stop"; Flags: runhidden waituntilterminated; RunOnceId: "StopTranslationService"
Filename: "{app}\ChromeTranslateRepair.CLI.exe"; Parameters: "stop --service-data"; Flags: runhidden waituntilterminated; RunOnceId: "CleanTranslationResidual"
Filename: "{app}\ChromeTranslateRepair.CLI.exe"; Parameters: "service uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "RemoveTranslationService"

[UninstallDelete]
Type: filesandordirs; Name: "{app}\data"

[Code]
function UninstallEntryHasOldMsi(RootKey: Integer; const BaseKey: String): Boolean;
var
  Names: TArrayOfString;
  I: Integer;
  Key: String;
  DisplayName: String;
  IsMsi: Cardinal;
begin
  Result := False;
  if not RegGetSubkeyNames(RootKey, BaseKey, Names) then
    Exit;
  for I := 0 to GetArrayLength(Names) - 1 do
  begin
    Key := BaseKey + '\' + Names[I];
    if RegQueryStringValue(RootKey, Key, 'DisplayName', DisplayName) and
       (Pos('Chrome 翻译修复', DisplayName) > 0) and
       RegQueryDWordValue(RootKey, Key, 'WindowsInstaller', IsMsi) and
       (IsMsi = 1) then
    begin
      Result := True;
      Exit;
    end;
  end;
end;

function OldMsiInstalled: Boolean;
begin
  Result :=
    UninstallEntryHasOldMsi(HKLM, 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall') or
    UninstallEntryHasOldMsi(HKLM64, 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall') or
    UninstallEntryHasOldMsi(HKCU, 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall');
end;

function InitializeSetup: Boolean;
begin
  Result := True;
  if OldMsiInstalled then
  begin
    MsgBox('检测到旧版 MSI 安装。请先在“设置 → 应用 → 已安装的应用”中卸载旧版 Chrome 翻译修复，再运行本安装程序。', mbError, MB_OK);
    Result := False;
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ResultCode: Integer;
  CliPath: String;
begin
  Result := '';

  // Close the desktop shell and its UI backend before replacing files. The
  // ChromeTranslateRepair.exe kill also covers the old .NET shell layout used
  // before the native launcher was introduced.
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /T /IM ChromeTranslateRepair.Desktop.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /T /IM ChromeTranslateRepair.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec(ExpandConstant('{sys}\taskkill.exe'), '/F /IM ChromeTranslateRepair.Backend.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);

  // Remove the logon task created by the old portable build.
  Exec(ExpandConstant('{sys}\schtasks.exe'), '/Delete /TN ChromeTranslateRepair /F', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);

  // Stop an existing service before its host executable is replaced. The
  // sc.exe fallback also covers a service left by an older data-directory
  // layout whose CLI no longer starts.
  CliPath := ExpandConstant('{app}\ChromeTranslateRepair.CLI.exe');
  if FileExists(CliPath) then
    Exec(CliPath, 'service stop', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec(ExpandConstant('{sys}\sc.exe'), 'stop ChromeTranslateRepair', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  ResultCode: Integer;
begin
  if CurStep = ssDone then
  begin
    if (not Exec(ExpandConstant('{sys}\sc.exe'), 'query ChromeTranslateRepair', '', SW_HIDE, ewWaitUntilTerminated, ResultCode)) or (ResultCode <> 0) then
      MsgBox('翻译服务注册失败。请以管理员身份重新运行安装程序，或查看安装日志。', mbError, MB_OK);
  end;
end;
