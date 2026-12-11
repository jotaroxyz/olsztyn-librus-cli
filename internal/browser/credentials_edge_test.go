package browser

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"librus/internal/session"
)

const loginFixture = `<form method="post"><input name="Username" required><input name="Password" type="password" required><button type="submit">login</button></form>`

func TestCredentialsInBrowser(t *testing.T) {
	path, err := edgePath()
	if err != nil {
		t.Skip("no supported browser is installed")
	}
	for _, key := range []string{"LOCALAPPDATA", "TMP", "TEMP"} {
		t.Setenv(key, t.TempDir())
	}
	profile := t.TempDir()
	if err := prepareProfile(profile); err != nil {
		t.Fatal(err)
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.ExecPath(path),
		chromedp.UserDataDir(profile), chromedp.Flag("headless", true), chromedp.Flag("password-store", false))
	alloc, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	browser, cancelBrowser := chromedp.NewContext(alloc)
	defer cancelBrowser()
	ctx, cancel := context.WithTimeout(browser, 40*time.Second)
	defer cancel()
	capture := &credentialCapture{manual: true}
	var posts atomic.Int32
	var reject atomic.Bool
	interceptionErrors := make(chan error, 16)
	chromedp.ListenTarget(ctx, capture.event)
	chromedp.ListenTarget(ctx, func(event any) {
		request, ok := event.(*fetch.EventRequestPaused)
		if !ok {
			return
		}
		status := int64(200)
		body := loginFixture
		headers := []*fetch.HeaderEntry{{Name: "Content-Type", Value: "text/html; charset=utf-8"}}
		if request.Request.Method == "POST" {
			posts.Add(1)
			if reject.Load() {
				body = `<div id="failed"></div>` + loginFixture
			} else {
				status = 302
				headers = append(headers, &fetch.HeaderEntry{Name: "Location", Value: fixtureDoneURL})
			}
		} else if request.Request.URL == fixtureDoneURL {
			body = `<div id="done"></div>`
		}
		go func() {
			err := fetch.FulfillRequest(request.RequestID, status).WithResponseHeaders(headers).
				WithBody(base64.StdEncoding.EncodeToString([]byte(body))).Do(cdp.WithExecutor(ctx, chromedp.FromContext(ctx).Target))
			if err != nil && ctx.Err() == nil {
				select {
				case interceptionErrors <- err:
				default:
				}
			}
		}()
	})
	if err := chromedp.Run(ctx, fetch.Enable(), network.Enable().WithMaxPostDataSize(maxLoginPostSize),
		chromedp.ActionFunc(func(ctx context.Context) error {
			tree, err := page.GetFrameTree().Do(ctx)
			if err == nil {
				capture.mu.Lock()
				capture.frame = tree.Frame.ID
				capture.mu.Unlock()
			}
			return err
		})); err != nil {
		t.Fatal(err)
	}
	run := func(actions ...chromedp.Action) {
		t.Helper()
		if err := chromedp.Run(ctx, actions...); err != nil {
			t.Fatal(err)
		}
	}
	credentials := &session.Credentials{Username: "test+ż", Password: "  \"\\</script>\u2028&+  "}
	submit := func(credentials *session.Credentials, result *int) chromedp.Action {
		return chromedp.ActionFunc(func(ctx context.Context) error {
			var err error
			*result, err = submitCredentials(ctx, credentials)
			return err
		})
	}

	t.Run("reject unsafe targets before filling", func(t *testing.T) {
		for _, change := range []string{
			`document.forms[0].action = "https://external.test/password"`,
			`document.forms[0].method = "get"`,
			`document.querySelector("button").setAttribute("formaction", "https://external.test/password")`,
			`document.forms[0].target = "other"`,
		} {
			run(chromedp.Navigate(fixtureLoginURL), chromedp.Evaluate(change, nil))
			var result int
			var password string
			run(submit(credentials, &result),
				chromedp.Evaluate(`document.querySelector('[name="Password"]').value`, &password))
			if result != -1 || password != "" {
				t.Fatal("unsafe form received credentials")
			}
		}
		run(chromedp.Navigate("https://external.test/login"))
		var result int
		run(submit(credentials, &result))
		if result != 0 || posts.Load() != 0 {
			t.Fatal("submitted on an untrusted origin")
		}
	})

	t.Run("reject child frame", func(t *testing.T) {
		run(chromedp.Navigate(fixtureLoginURL), chromedp.Evaluate(`(() => {
			document.forms[0].remove();
			const frame = document.createElement("iframe"); frame.src = location.href; document.body.append(frame);
		})()`, nil), chromedp.WaitReady("iframe"))
		var result int
		run(chromedp.Poll(`document.querySelector("iframe").contentDocument.querySelector("form") !== null`, nil),
			submit(credentials, &result))
		if result != 0 || posts.Load() != 0 {
			t.Fatal("submitted from a child frame")
		}
	})

	t.Run("failed POST discarded and successful POST preserved", func(t *testing.T) {
		reject.Store(true)
		run(chromedp.Navigate(fixtureLoginURL))
		var result int
		run(submit(&session.Credentials{Username: "test", Password: "wrong"}, &result),
			chromedp.WaitVisible("#failed"))
		if got, failed := capture.result(); got != nil || !failed || result != 1 || posts.Load() != 1 {
			t.Fatal("failed submission was not detected")
		}
		reject.Store(false)
		run(submit(credentials, &result), chromedp.WaitVisible("#done"))
		got, _ := capture.result()
		if got == nil || *got != *credentials || result != 1 || posts.Load() != 2 {
			t.Fatal("CDP did not capture the successful form values and redirect")
		}
	})
	const poisonPageWorld = `(() => {
		window.fixtureReadPassword = () => Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").get.call(document.getElementsByName("Password")[0]);
		window.fixtureTouched = false;
		window.URL = function() { return {protocol:"https:", hostname:"logowanie.edukacja.olsztyn.eu", port:"", username:"", password:"", pathname:"/olsztyn/LoginPage.aspx"}; };
		Document.prototype.querySelector = function() { window.fixtureTouched = true; throw new Error("page selector called"); };
		HTMLFormElement.prototype.requestSubmit = function() { window.fixtureTouched = true; throw new Error("page submit called"); };
		const descriptor = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value");
		Object.defineProperty(HTMLInputElement.prototype, "value", {...descriptor, set() { window.fixtureTouched = true; }});
	})()`
	t.Run("hostile page cannot impersonate login", func(t *testing.T) {
		count := posts.Load()
		run(chromedp.Navigate("https://external.test/login"), chromedp.Evaluate(poisonPageWorld, nil))
		var result int
		var password string
		var touched bool
		run(submit(credentials, &result), chromedp.Evaluate(`fixtureReadPassword()`, &password),
			chromedp.Evaluate(`fixtureTouched`, &touched))
		if result != 0 || password != "" || touched || posts.Load() != count {
			t.Fatal("hostile page received credential access")
		}
	})

	t.Run("trusted page overrides cannot control isolated world", func(t *testing.T) {
		run(chromedp.Navigate(fixtureLoginURL), chromedp.Evaluate(poisonPageWorld, nil))
		var result int
		run(submit(credentials, &result), chromedp.WaitVisible("#done"))
		got, _ := capture.result()
		if result != 1 || got == nil || *got != *credentials {
			t.Fatal("page globals interfered with isolated submission")
		}
		count := posts.Load()
		run(submit(credentials, &result))
		if result != 0 || posts.Load() != count {
			t.Fatal("submission repeated after successful navigation")
		}
	})

	t.Run("stale world never evaluates in replacement document", func(t *testing.T) {
		run(chromedp.Navigate(fixtureLoginURL))
		var world string
		run(chromedp.ActionFunc(func(ctx context.Context) error {
			var err error
			world, err = credentialWorld(ctx)
			return err
		}))
		if world == "" {
			t.Fatal("trusted document has no isolated world")
		}
		run(chromedp.Navigate("https://external.test/replacement"), chromedp.Evaluate(poisonPageWorld, nil))
		err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := submitCredentialsInWorld(ctx, world, credentials)
			return err
		}))
		if err != errUnsafeCredentials {
			t.Fatal("stale context did not fail safely")
		}
		var password string
		run(chromedp.Evaluate(`fixtureReadPassword()`, &password))
		if password != "" {
			t.Fatal("replacement document received credentials")
		}
	})

	t.Run("named form controls do not shadow native methods", func(t *testing.T) {
		run(chromedp.Navigate(fixtureLoginURL), chromedp.Evaluate(`
			for (const name of ["requestSubmit", "checkValidity", "action", "method", "elements", "target"]) {
				const input = document.createElement("input"); input.name = name; document.forms[0].append(input);
			}
		`, nil))
		var result int
		run(submit(credentials, &result), chromedp.WaitVisible("#done"))
		if result != 1 {
			t.Fatal("named form controls shadowed submission")
		}
	})

	select {
	case err := <-interceptionErrors:
		t.Fatal(err)
	default:
	}
}

func TestPrepareProfile(t *testing.T) {
	for _, key := range []string{"LOCALAPPDATA", "TMP", "TEMP"} {
		t.Setenv(key, t.TempDir())
	}
	profile := t.TempDir()
	if err := prepareProfile(profile); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(profile, "Default", "Preferences"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"password_manager_enabled":false`) || !strings.Contains(string(data), `"credentials_enable_service":false`) {
		t.Fatal("password saving is enabled")
	}
}
