#ifndef AppVersion
  #error AppVersion is required
#endif
#ifndef Payload
  #error Payload is required
#endif

[Setup]
AppId=Dezirobroso.Workbench
AppName=Dezirobroso
AppVersion={#AppVersion}
AppPublisher=Dezirobroso
AppPublisherURL=https://github.com/qiyuanhuakai/dezirobroso
DefaultDirName={localappdata}\Programs\Dezirobroso
DefaultGroupName=Dezirobroso
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
UninstallDisplayIcon={app}\dezirobroso-workbench.exe
OutputBaseFilename=dezirobroso-{#AppVersion}-windows-x64-setup
SetupIconFile=..\assets\dezirobroso.ico
Compression=lzma2
SolidCompression=yes
WizardStyle=modern

[Languages]
Name: "chinesesimplified"; MessagesFile: "ChineseSimplified.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[Files]
Source: "{#Payload}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{group}\{cm:WorkbenchName}"; Filename: "{app}\dezirobroso-workbench.exe"; WorkingDir: "{userdocs}"
Name: "{group}\Dezirobroso CLI"; Filename: "{app}\cli.cmd"; WorkingDir: "{userdocs}"
Name: "{group}\{cm:GuideName}"; Filename: "{app}\使用说明.txt"

[Run]
Filename: "{app}\dezirobroso-workbench.exe"; Description: "{cm:LaunchWorkbench}"; WorkingDir: "{userdocs}"; Flags: nowait postinstall skipifsilent
Filename: "{app}\dezirobroso-workbench.exe"; WorkingDir: "{userdocs}"; Flags: nowait skipifnotsilent; Check: RestartWorkbench

[CustomMessages]
english.WorkbenchName=Dezirobroso Workbench
english.GuideName=Dezirobroso Guide
english.LaunchWorkbench=Launch Dezirobroso Workbench
english.WaitForWorkbench=Please close Dezirobroso and try again.
chinesesimplified.WorkbenchName=Dezirobroso 绘画工作台
chinesesimplified.GuideName=Dezirobroso 使用说明
chinesesimplified.LaunchWorkbench=打开 Dezirobroso 绘画工作台
chinesesimplified.WaitForWorkbench=请关闭 Dezirobroso 工作台后重试。

[Code]
function OpenProcess(Access: LongWord; InheritHandle: Boolean; ProcessId: LongWord): THandle;
  external 'OpenProcess@kernel32.dll stdcall';
function WaitForSingleObject(Handle: THandle; TimeoutMs: LongWord): LongWord;
  external 'WaitForSingleObject@kernel32.dll stdcall';
function CloseHandle(Handle: THandle): Boolean;
  external 'CloseHandle@kernel32.dll stdcall';

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  ProcessId: Integer;
  Workbench: THandle;
begin
  Result := '';
  ProcessId := StrToIntDef(ExpandConstant('{param:DEZIROWAITPID|0}'), 0);
  if ProcessId <= 0 then Exit;
  Workbench := OpenProcess($00100000, False, ProcessId);
  if Workbench = 0 then Exit;
  try
    if WaitForSingleObject(Workbench, 12000) <> 0 then
      Result := CustomMessage('WaitForWorkbench');
  finally
    CloseHandle(Workbench);
  end;
end;

function RestartWorkbench: Boolean;
begin
  Result := ExpandConstant('{param:DEZIRORESTART|0}') = '1';
end;
