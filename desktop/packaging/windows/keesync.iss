; Inno Setup installer script for KeeSync (Windows 10/11)
#ifndef MyAppVersion
  #define MyAppVersion "0.2.0"
#endif

#define MyAppName "KeeSync"
#define MyAppPublisher "Francesco Guarnieri (@sisco70)"
#define MyAppURL "https://github.com/sisco70/keesync"
#define MyAppExeName "keesync-ui.exe"
#define MyDaemonExeName "keesync-daemon.exe"

[Setup]
AppId={{8E2D7A4F-6F31-4B52-9A61-3C7D5A1B9E20}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppVerName={#MyAppName} {#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}/issues
AppUpdatesURL={#MyAppURL}/releases
DefaultDirName={localappdata}\Programs\{#MyAppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=dist
OutputBaseFilename=keesync_{#MyAppVersion}_windows_amd64_setup
SetupIconFile=keesync.ico
UninstallDisplayIcon={app}\{#MyAppExeName}
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
RestartApplications=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "italian"; MessagesFile: "compiler:Languages\Italian.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked
Name: "autostart"; Description: "Start KeeSync sync daemon automatically at Windows sign-in"; GroupDescription: "Background Sync:"; Flags: checkedonce

[Files]
Source: "stage\keesync-ui.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\keesync-daemon.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\keesync.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "keesync.ico"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; IconFilename: "{app}\keesync.ico"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; IconFilename: "{app}\keesync.ico"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "KeeSync"; ValueData: """{app}\{#MyDaemonExeName}"" daemon --interval 15s"; Flags: uninsdeletevalue; Tasks: autostart

[Run]
Filename: "{app}\{#MyDaemonExeName}"; Parameters: "daemon --interval 15s"; Flags: nowait runhidden; Tasks: autostart
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(MyAppName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "taskkill.exe"; Parameters: "/IM {#MyDaemonExeName} /F"; Flags: runhidden; RunOnceId: "StopKeeSyncDaemon"
Filename: "taskkill.exe"; Parameters: "/IM {#MyAppExeName} /F"; Flags: runhidden; RunOnceId: "StopKeeSyncUI"

[Code]
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ResultCode: Integer;
begin
  Exec('taskkill.exe', '/IM {#MyDaemonExeName} /F', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec('taskkill.exe', '/IM {#MyAppExeName} /F', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Result := '';
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
  begin
    RegDeleteValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'KeeSync');
  end;
end;
