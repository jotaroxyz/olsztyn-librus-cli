//go:build windows

package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestUpdateHelpAndInvalidArgs(t *testing.T) {
	deps := Deps{
		Update: func(context.Context) (string, error) {
			t.Fatal("update check called for help or invalid arguments")
			return "", nil
		},
		NotifyUpdate: func(context.Context, io.Writer) { t.Fatal("unexpected automatic update notice") },
	}
	if code, out, _ := runCLI(t, []string{"--help"}, deps); code != 0 || !strings.Contains(out, "  update ") {
		t.Errorf("global help: code=%d out=%q; want update listed", code, out)
	}
	if code, out, _ := runCLI(t, []string{"update", "--help"}, deps); code != 0 || !strings.Contains(out, "Użycie: librus update") || !strings.Contains(out, "ręcznie") {
		t.Errorf("update help: code=%d out=%q; want usage and manual install instructions", code, out)
	}
	for _, arg := range []string{"--silent", "extra"} {
		if code, _, errOut := runCLI(t, []string{"update", arg}, deps); code != 1 || !strings.Contains(errOut, "Użycie: librus update") {
			t.Errorf("update %s: code=%d stderr=%q; want usage error", arg, code, errOut)
		}
	}
}

func TestUpdateWithoutSession(t *testing.T) {
	const url = "https://github.com/jotaroxyz/olsztyn-librus-cli/releases/download/v2.0.0/librus-setup.exe"
	failure := errors.New("test failure")
	for _, tc := range []struct {
		name, url   string
		err         error
		code        int
		out, errOut string
	}{
		{name: "no newer version", out: "Brak nowszej wersji."},
		{name: "browser opened", url: url, out: "Po pobraniu uruchom instalator ręcznie."},
		{name: "check failed", err: failure, code: 1, errOut: "najnowszym wydaniu z GitHuba"},
		{name: "manual fallback", url: url, err: failure, code: 1, errOut: "Pobierz i uruchom instalator ręcznie: " + url},
		{name: "interrupted", url: url, err: context.Canceled, code: ExitInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			deps := Deps{
				Update: func(context.Context) (string, error) {
					calls++
					return tc.url, tc.err
				},
				NotifyUpdate: func(context.Context, io.Writer) { t.Fatal("unexpected automatic update notice") },
			}
			code, out, errOut := runCLI(t, []string{"update"}, deps)
			if calls != 1 || code != tc.code || !matchesUpdateOutput(out, tc.out) || !matchesUpdateOutput(errOut, tc.errOut) {
				t.Errorf("calls=%d code=%d stdout=%q stderr=%q; want one call, code=%d, stdout=%q stderr=%q", calls, code, out, errOut, tc.code, tc.out, tc.errOut)
			}
		})
	}
}

func matchesUpdateOutput(got, want string) bool {
	if want == "" {
		return got == ""
	}
	return strings.Contains(got, want)
}

func TestUpdateCanceledContextSuppressesResult(t *testing.T) {
	for _, preCanceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		if preCanceled {
			cancel()
		}
		var out, errOut bytes.Buffer
		code := Run(ctx, []string{"update"}, Deps{
			Stdout: &out,
			Stderr: &errOut,
			Update: func(ctx context.Context) (string, error) {
				if preCanceled {
					t.Error("update check called with a canceled context")
				}
				cancel()
				return "", nil
			},
			NotifyUpdate: func(context.Context, io.Writer) { t.Fatal("unexpected automatic update notice") },
		})
		cancel()
		if code != ExitInterrupted || out.Len() != 0 || errOut.Len() != 0 {
			t.Errorf("preCanceled=%t code=%d stdout=%q stderr=%q; want silent interrupt", preCanceled, code, &out, &errOut)
		}
	}
}
