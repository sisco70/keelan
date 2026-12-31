; Inno Setup installer script for KeeLan (Windows 10/11)
#ifndef MyAppVersion
  #define MyAppVersion "0.3.2"
#endif

#define MyAppName "KeeLan"
#define MyAppPublisher "Francesco Guarnieri (@sisco70)"
#define MyAppURL "https://github.com/sisco70/keelan"
#define MyAppExeName "keelan-ui.exe"
#define MyDaemonExeName "keelan-daemon.exe"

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
OutputBaseFilename=keelan_{#MyAppVersion}_windows_amd64_setup
SetupIconFile=keelan.ico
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
Name: "autostart"; Description: "Start KeeLan sync daemon automatically at Windows sign-in"; GroupDescription: "Background Sync:"; Flags: checkedonce

[Files]
Source: "stage\keelan-ui.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\keelan-daemon.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "stage\keelan.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "keelan.ico"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; IconFilename: "{app}\keelan.ico"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; IconFilename: "{app}\keelan.ico"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "KeeLan"; ValueData: """{app}\{#MyDaemonExeName}"" daemon --interval 15s"; Flags: uninsdeletevalue; Tasks: autostart

[Run]
Filename: "{app}\{#MyDaemonExeName}"; Parameters: "daemon --interval 15s"; Flags: nowait runhidden; Tasks: autostart
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(MyAppName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "taskkill.exe"; Parameters: "/IM {#MyDaemonExeName} /F"; Flags: runhidden; RunOnceId: "StopKeeLanDaemon"
Filename: "taskkill.exe"; Parameters: "/IM {#MyAppExeName} /F"; Flags: runhidden; RunOnceId: "StopKeeLanUI"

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
    RegDeleteValue(HKEY_CURRENT_USER, 'Software\Microsoft\Windows\CurrentVersion\Run', 'KeeLan');
  end;
end;
