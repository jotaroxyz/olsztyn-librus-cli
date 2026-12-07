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

type handoffFixture struct {
	PID  int
	Args []string
}

// TestMain lets a copy of this executable act as a harmless installer.
func TestMain(m *testing.M) {
	root := os.Getenv("LIBRUS_UPDATE_TEST_FIXTURE")
	if root == "" {
		os.Exit(m.Run())
	}
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	if os.Args[1] != "parent" {
		data, _ := json.Marshal(handoffFixture{PID: os.Getpid(), Args: os.Args[1:]})
		if err := os.WriteFile(filepath.Join(root, "started.tmp"), data, 0o600); err != nil {
			os.Exit(3)
		}
		if err := os.Rename(filepath.Join(root, "started.tmp"), filepath.Join(root, "started")); err != nil {
			os.Exit(3)
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(root, "release")); err == nil {
			os.Exit(0)
		}
		time.Sleep(20 * time.Millisecond)
	}
	os.Exit(4)
}

func TestInstallerCommandExecutes(t *testing.T) {
	for _, alreadyGone := range []bool{false, true} {
		t.Run(fmt.Sprintf("parent already gone=%t", alreadyGone), func(t *testing.T) {
			root := t.TempDir()
			for _, key := range []string{"LOCALAPPDATA", "TMP", "TEMP"} {
				t.Setenv(key, root)
			}
			t.Setenv("LIBRUS_UPDATE_TEST_FIXTURE", root)
			dir := filepath.Join(root, "Zażółć ' $x; & [abc]")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(exe)
			if err != nil {
				t.Fatal(err)
			}
			setup := filepath.Join(dir, "librus-setup.exe")
			if err := os.WriteFile(setup, data, 0o700); err != nil {
				t.Fatal(err)
			}
			systemDir, err := windows.GetSystemDirectory()
			if err != nil {
				t.Fatal(err)
			}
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
			if alreadyGone {
				stopParent()
			}
			helper := installerCommand(systemDir, setup, dir, parent.Process.Pid)
			helperDone := startHandoffTestProcess(t, helper, systemDir)
			started := filepath.Join(root, "started")
			if !alreadyGone {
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
			deadline := time.Now().Add(15 * time.Second)
			for {
				data, err = os.ReadFile(started)
				if err == nil {
					break
				}
				select {
				case <-helperDone:
					t.Fatalf("helper exited without executing fixture: %v", helper.ProcessState)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("fixture did not start")
				}
				time.Sleep(20 * time.Millisecond)
			}
			var fixture handoffFixture
			if err := json.Unmarshal(data, &fixture); err != nil {
				t.Fatal(err)
			}
			process, err := os.FindProcess(fixture.PID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = process.Kill()
				_ = process.Release()
			})
			if strings.Join(fixture.Args, " ") != "/SILENT /SUPPRESSMSGBOXES /NORESTART /NOCLOSEAPPLICATIONS /NORESTARTAPPLICATIONS" {
				t.Fatalf("installer args=%q", fixture.Args)
			}
			select {
			case <-helperDone:
				t.Fatalf("helper exited while fixture running: %v", helper.ProcessState)
			case <-time.After(300 * time.Millisecond):
			}
			if _, err := os.Stat(setup); err != nil {
				t.Fatalf("staging removed while fixture running: %v", err)
			}
			if err := os.WriteFile(filepath.Join(root, "release"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-helperDone:
				if !helper.ProcessState.Success() {
					t.Fatalf("helper failed: %v", helper.ProcessState)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("helper did not exit after fixture finished")
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("staging not removed: %v", err)
			}
			if _, err := os.Stat(started); err != nil {
				t.Fatalf("cleanup removed data outside staging: %v", err)
			}
		})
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
