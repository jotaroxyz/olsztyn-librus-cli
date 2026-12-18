#ifndef AppVersion
  #error Zdefiniuj AppVersion, np. ISCC /DAppVersion=x.y.z installer\librus.iss; build.ps1 robi to automatycznie.
#endif

#ifndef SessionFileName
  #error Zdefiniuj SessionFileName, np. ISCC /DSessionFileName=session.dat installer\librus.iss; build.ps1 robi to automatycznie.
#endif

[Setup]
AppId={{6B1C2F4A-9D3E-4A7B-8C5D-1E2F3A4B5C6D}
AppName=Librus CLI
AppVersion={#AppVersion}
AppVerName=Librus CLI {#AppVersion}
AppPublisher=jotaroxyz
AppPublisherURL=https://github.com/jotaroxyz
AppSupportURL=https://github.com/jotaroxyz/olsztyn-librus-cli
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
function ExpandEnvironmentStrings(Source, Dest: string; Size: LongWord): LongWord;
  external 'ExpandEnvironmentStringsW@kernel32.dll stdcall';

function PathKey(Path: string): string;
var
  Size: LongWord;
begin
  Path := Trim(Path);
  Size := ExpandEnvironmentStrings(Path, '', 0);
  if Size > 0 then
  begin
    Result := StringOfChar(#0, Size);
    if ExpandEnvironmentStrings(Path, Result, Size) = Size then
      SetLength(Result, Size - 1)
    else
      Result := Path;
  end
  else
    Result := Path;
  Result := Trim(RemoveQuotes(Trim(Result)));
  StringChangeEx(Result, '/', '\', True);
  while Length(Result) > 3 do
  begin
    if Result[Length(Result)] <> '\' then
      Break;
    Delete(Result, Length(Result), 1);
  end;
end;

function FilterPath(Path, Entry: string; var HasPart: Boolean): string;
var
  Part, Key: string;
  I, Start: Integer;
  Quoted: Boolean;
begin
  Result := '';
  HasPart := False;
  Key := PathKey(Entry);
  I := 1;
  while I <= Length(Path) + 1 do
  begin
    Start := I;
    Quoted := False;
    while I <= Length(Path) do
    begin
      if Path[I] = '"' then
        Quoted := not Quoted
      else if (Path[I] = ';') and not Quoted then
        Break;
      I := I + 1;
    end;
    Part := Copy(Path, Start, I - Start);
    if CompareText(PathKey(Part), Key) <> 0 then
    begin
      if HasPart then
        Result := Result + ';';
      Result := Result + Part;
      HasPart := True;
    end;
    I := I + 1;
  end;
end;

function AddToUserPath(): Boolean;
var
  Path, NewPath, Entry: string;
  HasPath, HasPart: Boolean;
begin
  Result := False;
  HasPath := RegValueExists(HKCU, 'Environment', 'Path');
  if HasPath then
  begin
    if not RegQueryStringValue(HKCU, 'Environment', 'Path', Path) then
      Exit;
  end
  else
    Path := '';
  Entry := ExpandConstant('{app}');
  if Pos(';', Entry) <> 0 then
    Entry := '"' + Entry + '"';
  NewPath := Entry;
  if HasPath then
  begin
    NewPath := FilterPath(Path, Entry, HasPart);
    if HasPart then
      NewPath := Entry + ';' + NewPath
    else
      NewPath := Entry;
  end;
  Result := NewPath = Path;
  if not Result then
    Result := RegWriteExpandStringValue(HKCU, 'Environment', 'Path', NewPath);
end;

function RemoveFromUserPath(Entry: string): Boolean;
var
  Path, NewPath: string;
  HasPart: Boolean;
begin
  Result := True;
  if not RegValueExists(HKCU, 'Environment', 'Path') then
    Exit;
  Result := RegQueryStringValue(HKCU, 'Environment', 'Path', Path);
  if not Result then
    Exit;
  NewPath := FilterPath(Path, Entry, HasPart);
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
  { nazwa pliku sesji: session.FileName (internal/session/session.go), przekazywana przez build.ps1 jako /DSessionFileName }
  OldSession := AddBackslash(LegacyDir) + '{#SessionFileName}';
  NewSession := AddBackslash(NewDir) + '{#SessionFileName}';
  if DirExists(OldSession) or DirExists(NewSession) then
  begin
    Result := False;
    Exit;
  end;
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
