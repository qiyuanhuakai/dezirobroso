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
Name: "english"; MessagesFile: "compiler:Default.isl"

[Files]
Source: "{#Payload}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{group}\Dezirobroso Workbench"; Filename: "{app}\dezirobroso-workbench.exe"; WorkingDir: "{userdocs}"
Name: "{group}\Dezirobroso CLI"; Filename: "{app}\cli.cmd"; WorkingDir: "{userdocs}"
Name: "{group}\Dezirobroso Guide"; Filename: "{app}\使用说明.txt"

[Run]
Filename: "{app}\dezirobroso-workbench.exe"; Description: "Launch Dezirobroso Workbench"; WorkingDir: "{userdocs}"; Flags: nowait postinstall skipifsilent
