//go:build windows

package update

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// handoffFixtureEnv marks a copy of this executable as the fake installer or
// the parent it waits for. TestMain checks it before running any test.
const handoffFixtureEnv = "LIBRUS_UPDATE_TEST_FIXTURE"

type handoffFixture struct {
	PID  int
	Args []string
}

// TestMain lets a copy of this executable act as a harmless installer: it
// reports its arguments into the parent of its staging directory and exits once
// that directory holds "release".
func TestMain(m *testing.M) {
	if os.Getenv(handoffFixtureEnv) == "" {
		os.Exit(m.Run())
	}
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	if os.Args[1] == "parent" {
		for {
			time.Sleep(time.Minute)
		}
	}
	report := filepath.Dir(filepath.Dir(os.Args[0]))
	data, _ := json.Marshal(handoffFixture{PID: os.Getpid(), Args: os.Args[1:]})
	if err := os.WriteFile(filepath.Join(report, "started.tmp"), data, 0o600); err != nil {
		os.Exit(3)
	}
	if err := os.Rename(filepath.Join(report, "started.tmp"), filepath.Join(report, "started")); err != nil {
		os.Exit(3)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(report, "release")); err == nil {
			os.Exit(0)
		}
		time.Sleep(20 * time.Millisecond)
	}
	os.Exit(4)
}

func TestInstallerCommandExecutes(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"LOCALAPPDATA", "TMP", "TEMP"} {
		t.Setenv(key, root)
	}
	t.Setenv(handoffFixtureEnv, "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	installer, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}

	for _, run := range []struct {
		name              string
		parentAlreadyGone bool
	}{
		{name: "waits for a live parent"},
		{name: "parent already gone", parentAlreadyGone: true},
	} {
		t.Run(run.name, func(t *testing.T) {
			// A handoff is dominated by the time Windows PowerShell needs to
			// start and finish, so the two runs share that wait.
			t.Parallel()
			root := t.TempDir()
			dir := filepath.Join(root, "Zażółć ' $x; & [abc]")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			setup := filepath.Join(dir, "librus-setup.exe")
			if err := os.WriteFile(setup, installer, 0o700); err != nil {
				t.Fatal(err)
			}
			started := filepath.Join(root, "started")
			release := filepath.Join(root, "release")
			parent := exec.Command(exe, "parent")
			parentDone := startHandoffTestProcess(t, parent, systemDir)
			stopParent := func() {
				t.Helper()
				if err := parent.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-parentDone:
				case <-time.After(5 * time.Second):
					t.Fatal("parent did not exit")
				}
			}
			if run.parentAlreadyGone {
				stopParent()
			}
			helper := installerCommand(systemDir, setup, dir, parent.Process.Pid)
			helperDone := startHandoffTestProcess(t, helper, systemDir)
			if !run.parentAlreadyGone {
				// Longer than the ~0.6 s a helper that ignores its parent needs
				// to reach Start-Process, so an early installer is caught.
				select {
				case <-helperDone:
					t.Fatalf("helper exited while parent alive: %v", helper.ProcessState)
				case <-time.After(1500 * time.Millisecond):
				}
				if _, err := os.Stat(started); !os.IsNotExist(err) {
					t.Fatalf("installer started while parent alive: %v", err)
				}
				stopParent()
			}
			waitForInstaller(t, started, helper, helperDone)
			select {
			case <-helperDone:
				t.Fatalf("helper exited while installer running: %v", helper.ProcessState)
			case <-time.After(150 * time.Millisecond):
			}
			if _, err := os.Stat(setup); err != nil {
				t.Fatalf("staging removed while installer running: %v", err)
			}
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-helperDone:
				if !helper.ProcessState.Success() {
					t.Fatalf("helper failed: %v", helper.ProcessState)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("helper did not exit after installer finished")
			}
			data, err := os.ReadFile(started)
			if err != nil {
				t.Fatal(err)
			}
			var fixture handoffFixture
			if err := json.Unmarshal(data, &fixture); err != nil {
				t.Fatal(err)
			}
			if strings.Join(fixture.Args, " ") != "/SILENT /SUPPRESSMSGBOXES /NORESTART /NOCLOSEAPPLICATIONS /NORESTARTAPPLICATIONS" {
				t.Fatalf("installer args=%q", fixture.Args)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("staging not removed: %v", err)
			}
			if _, err := os.Stat(release); err != nil {
				t.Fatalf("cleanup removed data outside staging: %v", err)
			}
		})
	}
}

func waitForInstaller(t *testing.T, started string, helper *exec.Cmd, helperDone <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			return
		}
		select {
		case <-helperDone:
			t.Fatalf("helper exited without executing installer: %v", helper.ProcessState)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("installer did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func startHandoffTestProcess(t *testing.T, cmd *exec.Cmd, systemDir string) <-chan struct{} {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, filepath.Join(systemDir, "taskkill.exe"), "/PID", fmt.Sprint(cmd.Process.Pid), "/T", "/F").Run()
		_ = cmd.Process.Kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("test child did not exit during cleanup")
		}
	})
	return done
}
