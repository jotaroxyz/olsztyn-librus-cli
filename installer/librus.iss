#ifndef AppVersion
  #error Zdefiniuj AppVersion, np. ISCC /DAppVersion=x.y.z installer\librus.iss; build.ps1 robi to automatycznie.
#endif

[Setup]
AppId={{6B1C2F4A-9D3E-4A7B-8C5D-1E2F3A4B5C6D}
AppName=Librus CLI
AppVersion={#AppVersion}
AppVerName=Librus CLI {#AppVersion}
AppPublisher=librus-cli (nieoficjalne)
DefaultDirName={localappdata}\librus-cli
DefaultGroupName=Librus CLI
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=lowest
OutputDir=..\dist
OutputBaseFilename=librus-setup
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
ChangesEnvironment=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
UninstallDisplayIcon={app}\librus.exe
VersionInfoVersion={#AppVersion}.0

[Files]
Source: "..\dist\librus.exe"; DestDir: "{app}"; Flags: ignoreversion

[Run]
Filename: "{cmd}"; Parameters: "/k ""{app}\librus.exe"" --help"; Description: "Uruchom librus-cli w nowym terminalu"; Flags: postinstall nowait skipifsilent

[Code]
function NeedsAddPath(Entry: string): Boolean;
var
  Path: string;
begin
  if not RegQueryStringValue(HKCU, 'Environment', 'Path', Path) then
  begin
    Result := True;
    Exit;
  end;
  Result := Pos(';' + Uppercase(Entry) + ';', ';' + Uppercase(Path) + ';') = 0;
end;

procedure AddToUserPath();
var
  Path, Entry: string;
begin
  Entry := ExpandConstant('{app}');
  if not NeedsAddPath(Entry) then
    Exit;
  if RegQueryStringValue(HKCU, 'Environment', 'Path', Path) and (Path <> '') then
  begin
    if Path[Length(Path)] <> ';' then
      Path := Path + ';';
    Path := Path + Entry;
  end
  else
    Path := Entry;
  RegWriteExpandStringValue(HKCU, 'Environment', 'Path', Path);
end;

procedure RemoveFromUserPath();
var
  Path, Entry, NewPath, Part: string;
  I: Integer;
begin
  Entry := ExpandConstant('{app}');
  if not RegQueryStringValue(HKCU, 'Environment', 'Path', Path) then
    Exit;
  NewPath := '';
  I := 1;
  while I <= Length(Path) do
  begin
    Part := '';
    while (I <= Length(Path)) and (Path[I] <> ';') do
    begin
      Part := Part + Path[I];
      I := I + 1;
    end;
    if (Part <> '') and (CompareText(Part, Entry) <> 0) then
    begin
      if NewPath <> '' then
        NewPath := NewPath + ';';
      NewPath := NewPath + Part;
    end;
    I := I + 1;
  end;
  if NewPath <> Path then
  begin
    if NewPath = '' then
      RegDeleteValue(HKCU, 'Environment', 'Path')
    else
      RegWriteExpandStringValue(HKCU, 'Environment', 'Path', NewPath);
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    AddToUserPath();
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    RemoveFromUserPath();
end;
