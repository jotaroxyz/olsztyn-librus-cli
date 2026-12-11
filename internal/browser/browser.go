package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"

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

// profilePrefix names the throwaway browser profile directories.
const profilePrefix = "librus-login-"

var (
	errNoBrowser          = errors.New("nie znaleziono przeglądarki do logowania. Zainstaluj Microsoft Edge lub inną przeglądarkę opartą na Chromium (np. Chrome) i spróbuj ponownie.")
	errUnsupportedBrowser = errors.New("domyślna przeglądarka nie obsługuje automatycznego logowania. Ustaw jako domyślną przeglądarkę opartą na Chromium i spróbuj ponownie.")
)

// Login opens a visible browser window, waits for the user to log in, and
// returns the cookies needed for the API. Headless browsers are blocked by
// the school WAF, so the window must stay visible.
func Login(ctx context.Context) (*session.State, error) {
	return login(ctx, nil)
}

// LoginWithCredentials uses the same visible browser as manual login.
func LoginWithCredentials(ctx context.Context, credentials *session.Credentials) (*session.State, error) {
	if credentials == nil || credentials.Username == "" || credentials.Password == "" {
		return nil, errors.New("brak zapisanych danych logowania; uruchom librus login")
	}
	copy := *credentials
	return login(ctx, &copy)
}

func login(ctx context.Context, credentials *session.Credentials) (*session.State, error) {
	browser, err := browserPath()
	if err != nil {
		return nil, err
	}

	_ = CleanupProfiles()
	profile, err := os.MkdirTemp("", profilePrefix+"*")
	if err != nil {
		return nil, fmt.Errorf("nie można utworzyć profilu przeglądarki: %w", err)
	}
	defer os.RemoveAll(profile)
	if err := prepareProfile(profile); err != nil {
		return nil, fmt.Errorf("nie można przygotować profilu przeglądarki: %w", err)
	}

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(browser),
		chromedp.Flag("headless", false),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.Flag("password-store", false),
		chromedp.Flag("disable-features", "site-per-process,Translate,BlinkGenPropertyTrees,PasswordManagerOnboarding,PasswordManagerEnableAutosignin,AutofillServerCommunication"),
		chromedp.UserDataDir(profile),
		chromedp.WindowSize(1280, 900),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	defer cancelAlloc()
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer cancelBrowser()

	loginCtx, cancel := context.WithTimeout(browserCtx, loginTimeout)
	defer cancel()

	capture := &credentialCapture{manual: credentials == nil, expected: credentials}
	chromedp.ListenTarget(loginCtx, capture.event)
	if err := chromedp.Run(loginCtx,
		network.Enable().WithMaxPostDataSize(maxLoginPostSize),
		chromedp.ActionFunc(func(ctx context.Context) error {
			tree, err := page.GetFrameTree().Do(ctx)
			if err == nil {
				capture.mu.Lock()
				capture.frame = tree.Frame.ID
				capture.mu.Unlock()
			}
			return err
		}),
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
	submitted := false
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

		if credentials != nil {
			if _, failed := capture.result(); failed {
				return nil, errors.New("zapisane dane logowania nie przywróciły dostępu; uruchom librus login")
			}
			if !submitted {
				var result int
				err := chromedp.Run(loginCtx, chromedp.ActionFunc(func(ctx context.Context) error {
					var err error
					result, err = submitCredentials(ctx, credentials)
					return err
				}))
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if err != nil || result < 0 {
					return nil, errUnsafeCredentials
				}
				submitted = result == 1
			}
		}

		revision := capture.version()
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
			captured, confirmed, stable := capture.validated(revision)
			if !stable {
				continue
			}
			if credentials == nil {
				state.Credentials = captured
			} else {
				if !submitted || !confirmed {
					return nil, errors.New("zapisane dane logowania nie przywróciły dostępu; uruchom librus login")
				}
				copy := *credentials
				state.Credentials = &copy
			}
			return state, nil
		} else if errors.Is(err, librus.ErrUnauthorized) {
			continue
		} else {
			lastErr = err
		}
	}
}

func prepareProfile(profile string) error {
	path := filepath.Join(profile, "Default")
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(path, "Preferences"), []byte(`{"credentials_enable_service":false,"profile":{"password_manager_enabled":false},"autofill":{"profile_enabled":false,"credit_card_enabled":false}}`), 0o600)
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

func browserPath() (string, error) {
	return browserPathWithDefault(defaultBrowserPath())
}

func browserPathWithDefault(defaultPath string) (string, error) {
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
	if defaultPath != "" {
		if !isCDPBrowser(defaultPath) {
			return "", errUnsupportedBrowser
		}
		return defaultPath, nil
	}
	return "", errNoBrowser
}

// edgePath is retained for package-local callers and tests; it now returns
// Edge or the Windows default browser when Edge is unavailable.
func edgePath() (string, error) {
	return browserPath()
}

func defaultBrowserPath() string {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	progID, _, err := key.GetStringValue("ProgId")
	if err != nil || progID == "" {
		return ""
	}
	commandKey, err := registry.OpenKey(registry.CLASSES_ROOT, progID+`\shell\open\command`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer commandKey.Close()
	command, _, err := commandKey.GetStringValue("")
	if err != nil {
		return ""
	}
	if expanded, expandErr := registry.ExpandString(command); expandErr == nil {
		command = expanded
	}
	return browserPathFromCommand(command)
}

func browserPathFromCommand(command string) string {
	path := parseOpenCommand(command)
	if isFile(path) {
		return path
	}
	return ""
}

func parseOpenCommand(command string) string {
	command = strings.TrimSpace(command)
	if command == "" {
		return ""
	}
	if command[0] == '"' {
		if end := strings.Index(command[1:], `"`); end >= 0 {
			return command[1 : end+1]
		}
		return ""
	}
	if idx := strings.Index(strings.ToLower(command), ".exe"); idx >= 0 {
		return command[:idx+len(".exe")]
	}
	return ""
}

func isCDPBrowser(path string) bool {
	switch strings.ToLower(filepath.Base(path)) {
	case "arc.exe", "brave.exe", "browser.exe", "chrome.exe", "chromium.exe", "msedge.exe", "opera.exe", "opera_gx.exe", "vivaldi.exe", "whale.exe":
		return true
	default:
		return false
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
