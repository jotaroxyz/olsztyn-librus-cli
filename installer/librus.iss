#ifndef AppVersion
  #error Zdefiniuj AppVersion, np. ISCC /DAppVersion=x.y.z installer\librus.iss; build.ps1 robi to automatycznie.
#endif

[Setup]
AppId={{6B1C2F4A-9D3E-4A7B-8C5D-1E2F3A4B5C6D}
AppName=Librus CLI
AppVersion={#AppVersion}
AppVerName=Librus CLI {#AppVersion}
AppPublisher=librus-cli (nieoficjalne)
DefaultDirName={localappdata}\jotaroxyz\librus-cli
UsePreviousAppDir=no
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

[Code]
function AddToUserPath(): Boolean;
var
  Path, Entry: string;
begin
  Result := False;
  if RegValueExists(HKCU, 'Environment', 'Path') then
  begin
    if not RegQueryStringValue(HKCU, 'Environment', 'Path', Path) then
      Exit;
  end
  else
    Path := '';
  Entry := ExpandConstant('{app}');
  if Pos(';' + Uppercase(Entry) + ';', ';' + Uppercase(Path) + ';') <> 0 then
  begin
    Result := True;
    Exit;
  end;
  if Path <> '' then
    Path := Entry + ';' + Path
  else
    Path := Entry;
  Result := RegWriteExpandStringValue(HKCU, 'Environment', 'Path', Path);
end;

function RemoveFromUserPath(Entry: string): Boolean;
var
  Path, NewPath, Part: string;
  I, Start: Integer;
  HasPart: Boolean;
begin
  Result := True;
  if not RegValueExists(HKCU, 'Environment', 'Path') then
    Exit;
  Result := RegQueryStringValue(HKCU, 'Environment', 'Path', Path);
  if not Result then
    Exit;
  NewPath := '';
  HasPart := False;
  I := 1;
  while I <= Length(Path) + 1 do
  begin
    Start := I;
    while I <= Length(Path) do
    begin
      if Path[I] = ';' then
        Break;
      I := I + 1;
    end;
    Part := Copy(Path, Start, I - Start);
    if CompareText(Part, Entry) <> 0 then
    begin
      if HasPart then
        NewPath := NewPath + ';';
      NewPath := NewPath + Part;
      HasPart := True;
    end;
    I := I + 1;
  end;
  if NewPath <> Path then
  begin
    if not HasPart then
      Result := RegDeleteValue(HKCU, 'Environment', 'Path')
    else
      Result := RegWriteExpandStringValue(HKCU, 'Environment', 'Path', NewPath);
  end;
end;

function MigrateLegacySession(LegacyDir, NewDir: string): Boolean;
var
  OldSession, NewSession: string;
begin
  OldSession := AddBackslash(LegacyDir) + 'session.dat';
  NewSession := AddBackslash(NewDir) + 'session.dat';
  Result := not FileExists(OldSession) or FileExists(NewSession) or
    FileCopy(OldSession, NewSession, False);
end;

procedure CleanupLegacyInstall();
var
  LegacyDir, Problems: string;
  CanDelete: Boolean;
begin
  LegacyDir := ExpandConstant('{localappdata}\librus-cli');
  if Pos(Uppercase(AddBackslash(ExpandFileName(LegacyDir))),
    Uppercase(AddBackslash(ExpandFileName(ExpandConstant('{app}'))))) = 1 then
  begin
    Problems := 'Nie można usunąć starego katalogu, ponieważ zawiera bieżącą instalację: ' + LegacyDir + '.';
  end
  else
  begin
    Problems := '';
    CanDelete := MigrateLegacySession(LegacyDir, ExpandConstant('{app}'));
    if not CanDelete then
      Problems := 'Nie można przenieść zapisanej sesji do nowej instalacji.' + #13#10;
    if CanDelete and DirExists(LegacyDir) then
    begin
      if not DelTree(LegacyDir, True, True, True) then
        Problems := Problems + 'Nie można usunąć starego katalogu: ' + LegacyDir + '.' + #13#10;
    end;
    if not RemoveFromUserPath(LegacyDir) then
      Problems := Problems + 'Nie można usunąć starego wpisu z PATH użytkownika: ' + LegacyDir + '.';
  end;
  if Problems <> '' then
  begin
    Log(Problems);
    MsgBox('Zainstalowano program, ale nie ukończono porządkowania poprzedniej instalacji.' + #13#10 +
      Problems, mbError, MB_OK);
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
    if AddToUserPath() then
      CleanupLegacyInstall()
    else
      MsgBox('Zainstalowano program, ale nie można dodać nowego katalogu do PATH użytkownika. ' +
        'Nie usunięto poprzedniej instalacji.', mbError, MB_OK);
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
  begin
    if not RemoveFromUserPath(ExpandConstant('{app}')) then
      MsgBox('Nie można usunąć katalogu programu z PATH użytkownika.', mbError, MB_OK);
  end;
end;
