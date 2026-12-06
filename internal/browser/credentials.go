package browser

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"strings"
	"sync"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"librus/internal/session"
)

const (
	loginHost        = "logowanie.edukacja.olsztyn.eu"
	loginPath        = "/olsztyn/LoginPage.aspx"
	maxLoginPostSize = 64 << 10
)

func trustedLoginURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && strings.EqualFold(u.Hostname(), loginHost) &&
		(u.Port() == "" || u.Port() == "443") && u.EscapedPath() == loginPath
}

func loginContinuation(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	return strings.EqualFold(u.Hostname(), "synergia.edukacja.olsztyn.eu") ||
		strings.EqualFold(u.Hostname(), loginHost) && !trustedLoginURL(raw) && !strings.Contains(strings.ToLower(u.Path), "/account/")
}

func postedCredentials(request *network.Request) *session.Credentials {
	if request == nil || request.Method != "POST" || !trustedLoginURL(request.URL) {
		return nil
	}
	var contentType string
	for key, value := range request.Headers {
		if strings.EqualFold(key, "Content-Type") {
			contentType, _ = value.(string)
		}
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return nil
	}
	body := make([]byte, 0)
	for _, entry := range request.PostDataEntries {
		if entry == nil || len(entry.Bytes) > base64.StdEncoding.EncodedLen(maxLoginPostSize-len(body)) {
			return nil
		}
		part, err := base64.StdEncoding.DecodeString(entry.Bytes)
		if err != nil || len(part) > maxLoginPostSize-len(body) {
			return nil
		}
		body = append(body, part...)
	}
	values, err := url.ParseQuery(string(body))
	if err != nil || len(values["Username"]) != 1 || len(values["Password"]) != 1 || values.Get("Username") == "" || values.Get("Password") == "" {
		return nil
	}
	return &session.Credentials{Username: values.Get("Username"), Password: values.Get("Password")}
}

// credentialCapture follows only the current top-frame login attempt.
type credentialCapture struct {
	mu         sync.Mutex
	frame      cdp.FrameID
	manual     bool
	expected   *session.Credentials
	revision   uint64
	request    network.RequestID
	candidate  *session.Credentials
	redirected bool
	failed     bool
}

func (c *credentialCapture) clear(failed bool) {
	c.revision++
	c.request, c.candidate, c.redirected = "", nil, false
	c.failed = c.failed || failed
}

func (c *credentialCapture) event(event any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch event := event.(type) {
	case *page.EventFrameNavigated:
		if event.Frame.ParentID == "" {
			c.frame = event.Frame.ID
			if c.request != "" && !loginContinuation(event.Frame.URL) {
				c.clear(true)
			}
		}
	case *network.EventRequestWillBeSent:
		if event.FrameID != c.frame || event.Type != network.ResourceTypeDocument || event.Request == nil {
			return
		}
		if event.RedirectResponse != nil && event.RequestID == c.request {
			if trustedLoginURL(event.RedirectResponse.URL) {
				status := event.RedirectResponse.Status
				if (status != 302 && status != 303) || !loginContinuation(event.Request.URL) {
					c.clear(true)
					return
				}
				c.redirected = true
				c.revision++
			}
		}
		if event.Request.Method == "POST" && trustedLoginURL(event.Request.URL) {
			c.clear(false)
			if !trustedLoginURL(event.DocumentURL) {
				return
			}
			credentials := postedCredentials(event.Request)
			if !c.manual && (credentials == nil || c.expected == nil || *credentials != *c.expected) {
				c.clear(true)
				return
			}
			c.request = event.RequestID
			if c.manual {
				c.candidate = credentials
			}
		} else if c.request != "" && !loginContinuation(event.Request.URL) {
			c.clear(true)
		}
	case *network.EventResponseReceived:
		if event.RequestID == c.request && trustedLoginURL(event.Response.URL) {
			// a failed form submission renders the login page with HTTP 200.
			c.clear(true)
		}
	case *network.EventLoadingFailed:
		if event.RequestID == c.request {
			c.clear(true)
		}
	}
}

func (c *credentialCapture) result() (*session.Credentials, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.candidate != nil && c.redirected {
		copy := *c.candidate
		return &copy, c.failed
	}
	return nil, c.failed
}

func (c *credentialCapture) version() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revision
}

// validation must use cookies from the same login attempt as the captured POST.
func (c *credentialCapture) validated(revision uint64) (*session.Credentials, bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.revision != revision {
		return nil, false, false
	}
	confirmed := c.request != "" && c.redirected && !c.failed
	if c.candidate != nil && c.redirected {
		copy := *c.candidate
		return &copy, confirmed, true
	}
	return nil, confirmed, true
}

var errUnsafeCredentials = errors.New("nie można bezpiecznie użyć zapisanych danych logowania; uruchom librus login")

func trustedLoginFrame(frame *cdp.Frame) bool {
	if frame == nil || frame.ParentID != "" || !trustedLoginURL(frame.URL) {
		return false
	}
	return frame.SecurityOrigin == "https://"+loginHost || frame.SecurityOrigin == "https://"+loginHost+":443"
}

// a unique context binds the evaluation to this document even across process changes.
func credentialWorld(ctx context.Context) (string, error) {
	tree, err := page.GetFrameTree().Do(ctx)
	if err != nil {
		return "", errUnsafeCredentials
	}
	if !trustedLoginFrame(tree.Frame) {
		return "", nil
	}
	frame, loader := tree.Frame.ID, tree.Frame.LoaderID
	name := "librus-credentials-" + rand.Text()
	created := make(chan *runtime.ExecutionContextDescription, 1)
	listenCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	chromedp.ListenTarget(listenCtx, func(event any) {
		if event, ok := event.(*runtime.EventExecutionContextCreated); ok && event.Context.Name == name {
			select {
			case created <- event.Context:
			default:
			}
		}
	})
	if err := runtime.Enable().Do(ctx); err != nil {
		return "", errUnsafeCredentials
	}
	id, err := page.CreateIsolatedWorld(frame).WithWorldName(name).Do(ctx)
	if err != nil {
		return "", errUnsafeCredentials
	}
	var world *runtime.ExecutionContextDescription
	select {
	case world = <-created:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	var aux struct {
		FrameID   cdp.FrameID `json:"frameId"`
		Type      string      `json:"type"`
		IsDefault bool        `json:"isDefault"`
	}
	if world.ID != id || world.UniqueID == "" || json.Unmarshal(world.AuxData, &aux) != nil ||
		aux.FrameID != frame || aux.IsDefault || aux.Type != "isolated" {
		return "", errUnsafeCredentials
	}
	tree, err = page.GetFrameTree().Do(ctx)
	if err != nil || !trustedLoginFrame(tree.Frame) || tree.Frame.ID != frame || tree.Frame.LoaderID != loader {
		return "", errUnsafeCredentials
	}
	return world.UniqueID, nil
}

func submitCredentials(ctx context.Context, credentials *session.Credentials) (int, error) {
	world, err := credentialWorld(ctx)
	if err != nil || world == "" {
		return 0, err
	}
	return submitCredentialsInWorld(ctx, world, credentials)
}

func submitCredentialsInWorld(ctx context.Context, world string, credentials *session.Credentials) (int, error) {
	if world == "" {
		return 0, errUnsafeCredentials
	}
	var result int
	err := chromedp.Evaluate(submitCredentialsScript(credentials), &result, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
		return p.WithUniqueContextID(world)
	}).Do(ctx)
	if err != nil {
		return 0, errUnsafeCredentials
	}
	return result, nil
}

func submitCredentialsScript(credentials *session.Credentials) string {
	encoded, _ := json.Marshal(map[string]string{"Username": credentials.Username, "Password": credentials.Password})
	return `(() => {
		const trusted = value => {
			const u = new URL(value, location.href);
			return u.protocol === "https:" && u.hostname === "` + loginHost + `" &&
				!u.port && !u.username && !u.password && u.pathname === "` + loginPath + `";
		};
		if (window !== window.top || !trusted(location.href)) return 0;
		const query = selector => Document.prototype.querySelector.call(document, selector);
		const username = query('input[name="Username"]');
		const password = query('input[name="Password"]');
		if (!username || !password) return 0;
		const inputForm = input => Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "form").get.call(input);
		const form = inputForm(username);
		const formValue = key => Object.getOwnPropertyDescriptor(HTMLFormElement.prototype, key).get.call(form);
		if (!form || inputForm(password) !== form || formValue("method").toLowerCase() !== "post" || !trusted(formValue("action"))) return -1;
		const button = [...formValue("elements")].find(e => !e.disabled && (e.type === "submit" || e.type === "image"));
		if (button && ((button.hasAttribute("formaction") && !trusted(button.formAction)) ||
			(button.hasAttribute("formmethod") && button.formMethod.toLowerCase() !== "post") ||
			(button.hasAttribute("formtarget") && button.formTarget !== "" && button.formTarget !== "_self"))) return -1;
		if (formValue("target") && formValue("target") !== "_self") return -1;
		const credentials = ` + string(encoded) + `;
		const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
		setValue.call(username, credentials.Username);
		setValue.call(password, credentials.Password);
		if (!HTMLFormElement.prototype.checkValidity.call(form)) return -1;
		HTMLFormElement.prototype.requestSubmit.call(form, button || undefined);
		return 1;
	})()`
}
