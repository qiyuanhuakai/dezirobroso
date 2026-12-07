#ifndef PetRoot
  #error Specify the staged Dezirobroso-Pets folder via /DPetRoot
#endif

[Setup]
AppId=Dezirobroso.DesktopPets
AppName=Dezirobroso Pets
AppVersion=0.1.0
DefaultDirName={localappdata}\Programs\Dezirobroso Pets
DefaultGroupName=Dezirobroso Pets
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
Compression=lzma2
SolidCompression=yes
OutputBaseFilename=Dezirobroso-Pets-Setup-x64
WizardStyle=modern
DisableProgramGroupPage=yes
UninstallDisplayIcon={app}\dezirobroso-pet.exe
#ifdef SmokeTest
Uninstallable=no
UsePreviousAppDir=no
#endif

[Languages]
Name: "zhcn"; MessagesFile: "ChineseSimplified.isl"

[Files]
Source: "{#PetRoot}\dezirobroso-pet.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PetRoot}\dezirobroso-inochi.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#PetRoot}\licenses\*"; DestDir: "{app}\licenses"; Flags: ignoreversion recursesubdirs
Source: "pets-help.txt"; DestDir: "{app}"; DestName: "使用说明.txt"; Flags: ignoreversion
Source: "{#PetRoot}\shell-notes\shell-notes.dzpet"; DestDir: "{app}\shell-notes"; Flags: ignoreversion
Source: "{#PetRoot}\tide-light\tide-light.dzpet"; DestDir: "{app}\tide-light"; Flags: ignoreversion

#ifndef SmokeTest
[Icons]
Name: "{group}\拾贝手记"; Filename: "{app}\dezirobroso-pet.exe"; Parameters: """{app}\shell-notes\shell-notes.dzpet"""
Name: "{group}\潮汐灯"; Filename: "{app}\dezirobroso-pet.exe"; Parameters: """{app}\tide-light\tide-light.dzpet"""
Name: "{group}\使用说明"; Filename: "{app}\使用说明.txt"
Name: "{group}\打开桌宠"; Filename: "{app}\dezirobroso-pet.exe"
#endif