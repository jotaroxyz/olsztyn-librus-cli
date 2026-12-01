package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"librus/internal/librus"
	"librus/internal/session"
)

const (
	loginTimeout = 5 * time.Minute
	pollInterval = 1500 * time.Millisecond
)

// profilePrefix names the throwaway Edge profile directories.
const profilePrefix = "librus-login-"

// Login opens a visible browser window, waits for the user to log in, and
// returns the cookies needed for the API. Headless Edge is blocked by the
// school WAF, so the window must stay visible.
func Login(ctx context.Context) (*session.State, error) {
	edge, err := edgePath()
	if err != nil {
		return nil, err
	}

	_ = CleanupProfiles()
	profile, err := os.MkdirTemp("", profilePrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("nie można utworzyć profilu przeglądarki: %w", err)
	}
	defer os.RemoveAll(profile)

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(edge),
		chromedp.Flag("headless", false),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.UserDataDir(profile),
		chromedp.WindowSize(1280, 900),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelAlloc()
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	loginCtx, cancel := context.WithTimeout(browserCtx, loginTimeout)
	defer cancel()

	if err := chromedp.Run(loginCtx,
		chromedp.Navigate(librus.BaseURL+"/"),
		chromedp.ActionFunc(func(ctx context.Context) error {
			return page.BringToFront().Do(ctx)
		}),
	); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("nie można otworzyć okna logowania: %w", err)
	}

	var userAgent string
	if err := chromedp.Run(loginCtx, chromedp.Evaluate(`navigator.userAgent`, &userAgent)); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("nie można odczytać przeglądarki: %w", err)
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	var lastErr error
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-loginCtx.Done():
			message := fmt.Sprintf("Nie wykryto zalogowanej sesji w ciągu %d minut. Spróbuj ponownie.", int(loginTimeout.Minutes()))
			if lastErr != nil {
				message += " Ostatni błąd: " + lastErr.Error()
			}
			return nil, errors.New(message)
		case <-ticker.C:
		}

		cookies, err := readCookies(loginCtx)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if loginCtx.Err() != nil {
				continue
			}
			return nil, fmt.Errorf("okno przeglądarki zostało zamknięte przed zalogowaniem: %w", err)
		}

		state := session.NewState(userAgent, cookies)
		if _, err := librus.NewClient(state).Attendances(loginCtx); err == nil {
			return state, nil
		} else if errors.Is(err, librus.ErrUnauthorized) {
			continue
		} else {
			lastErr = err
		}
	}
}

// CleanupProfiles deletes profile directories left behind by a killed login.
func CleanupProfiles() error {
	matches, err := filepath.Glob(filepath.Join(os.TempDir(), profilePrefix+"*"))
	if err != nil {
		return fmt.Errorf("nie można wyszukać profilu przeglądarki: %w", err)
	}
	var errs []error
	for _, match := range matches {
		if err := os.RemoveAll(match); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func readCookies(ctx context.Context) ([]session.Cookie, error) {
	var raw []*network.Cookie
	if err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		var err error
		raw, err = network.GetCookies().WithURLs([]string{librus.BaseURL + "/"}).Do(ctx)
		return err
	})); err != nil {
		return nil, err
	}

	cookies := make([]session.Cookie, 0, len(raw))
	for _, cookie := range raw {
		cookies = append(cookies, session.Cookie{
			Name:   cookie.Name,
			Value:  cookie.Value,
			Domain: cookie.Domain,
		})
	}
	return cookies, nil
}

func edgePath() (string, error) {
	if path := os.Getenv("LIBRUS_EDGE_PATH"); path != "" && isFile(path) {
		return path, nil
	}
	for _, root := range []string{
		os.Getenv("ProgramFiles(x86)"),
		os.Getenv("ProgramFiles"),
		os.Getenv("LOCALAPPDATA"),
	} {
		if root == "" {
			continue
		}
		path := filepath.Join(root, "Microsoft", "Edge", "Application", "msedge.exe")
		if isFile(path) {
			return path, nil
		}
	}
	if path, err := exec.LookPath("msedge.exe"); err == nil {
		return path, nil
	}
	return "", errors.New("nie znaleziono Microsoft Edge. Zainstaluj Edge i spróbuj ponownie.")
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
