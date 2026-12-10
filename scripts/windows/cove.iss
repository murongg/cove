; Inno Setup 6 installer script for Cove.
; Invoked by scripts/package-windows.ps1 via iscc.exe with preprocessor defines:
;   AppVersion, NumericVersion, ArchAllowed, ArchInstall64Bit,
;   ExePath, LicensePath, IconPath, OutputDir, OutputBaseFilename

#ifndef AppVersion
  #define AppVersion "dev"
#endif
#ifndef NumericVersion
  #define NumericVersion "0.0.1.0"
#endif
#ifndef ArchAllowed
  #define ArchAllowed "x64compatible"
#endif
#ifndef ArchInstall64Bit
  #define ArchInstall64Bit "x64compatible"
#endif

[Setup]
; Stable GUID identifies Cove across upgrades (do not change between releases).
AppId={{8F3B5C1E-6A42-4D9B-9E27-3C7F1A8E4B20}
AppName=Cove
AppVersion={#AppVersion}
AppVerName=Cove {#AppVersion}
AppPublisher=Cove
AppPublisherURL=https://github.com/murongg/cove
AppSupportURL=https://github.com/murongg/cove/issues
AppUpdatesURL=https://github.com/murongg/cove/releases
VersionInfoVersion={#NumericVersion}
VersionInfoProductName=Cove
VersionInfoProductVersion={#NumericVersion}
VersionInfoDescription=Cove Setup
; Per-user install under %LocalAppData%\Programs\Cove so in-app self-updates
; can replace Cove.exe without requiring UAC elevation; /ALLUSERS remains
; available for enterprise silent installs.
DefaultDirName={autopf}\Cove
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=commandline
ArchitecturesAllowed={#ArchAllowed}
ArchitecturesInstallIn64BitMode={#ArchInstall64Bit}
OutputDir={#OutputDir}
OutputBaseFilename={#OutputBaseFilename}
SetupIconFile={#IconPath}
UninstallDisplayIcon={app}\Cove.exe
UninstallDisplayName=Cove
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
RestartApplications=no

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Files]
Source: "{#ExePath}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#LicensePath}"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Cove"; Filename: "{app}\Cove.exe"; Comment: "Parallel AI coding agents in isolated Git worktrees"
Name: "{autodesktop}\Cove"; Filename: "{app}\Cove.exe"; Comment: "Parallel AI coding agents in isolated Git worktrees"; Tasks: desktopicon

[Run]
Filename: "{app}\Cove.exe"; Description: "{cm:LaunchProgram,Cove}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; Clean up the previous-binary backup left behind by Cove's in-app updater.
Type: files; Name: "{app}\Cove.exe.old"
