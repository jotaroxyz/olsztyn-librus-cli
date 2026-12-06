package browser

import (
	"encoding/base64"
	"net/url"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
)

const fixtureLoginURL = "https://logowanie.edukacja.olsztyn.eu/olsztyn/LoginPage.aspx?ReturnUrl=%2F"
const fixtureDoneURL = "https://synergia.edukacja.olsztyn.eu/fixture-done"

func credentialRequest(body string) *network.Request {
	return &network.Request{
		URL: fixtureLoginURL, Method: "POST",
		Headers:         network.Headers{"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8"},
		PostDataEntries: []*network.PostDataEntry{{Bytes: base64.StdEncoding.EncodeToString([]byte(body))}},
	}
}

func TestPostedCredentials(t *testing.T) {
	password := "  +&=ż\"\\\n</script>  "
	body := url.Values{"Username": {"test"}, "Password": {password}}.Encode()
	got := postedCredentials(credentialRequest(body))
	if got == nil || got.Username != "test" || got.Password != password {
		t.Fatal("credentials did not preserve submitted values")
	}
	for _, body := range []string{
		"Username=u&Password=", "Username=&Password=p", "Username=u&Password=p&Password=q",
		"Username=u&Username=v&Password=p", "Username=u&Password=%zz", strings.Repeat("a", maxLoginPostSize+1),
	} {
		if postedCredentials(credentialRequest(body)) != nil {
			t.Fatal("accepted invalid form data")
		}
	}
	request := credentialRequest("Username=u&Password=p")
	request.PostDataEntries[0].Bytes = "invalid base64!"
	if postedCredentials(request) != nil {
		t.Fatal("accepted invalid base64")
	}
	request = credentialRequest("Username=u&Password=p")
	request.Headers["Content-Type"] = "application/json"
	if postedCredentials(request) != nil {
		t.Fatal("accepted a non-form body")
	}
}

func TestTrustedLoginURL(t *testing.T) {
	for _, raw := range []string{fixtureLoginURL, strings.Replace(fixtureLoginURL, ".eu/", ".eu:443/", 1)} {
		if !trustedLoginURL(raw) {
			t.Fatalf("rejected %s", raw)
		}
	}
	for _, raw := range []string{
		strings.Replace(fixtureLoginURL, "https:", "http:", 1),
		strings.Replace(fixtureLoginURL, ".eu/", ".eu:444/", 1),
		strings.Replace(fixtureLoginURL, "https://", "https://user@", 1),
		strings.Replace(fixtureLoginURL, ".eu/", ".eu.evil.test/", 1),
		strings.Replace(fixtureLoginURL, "LoginPage.aspx", "LoginPage.aspx/extra", 1),
		strings.Replace(fixtureLoginURL, "LoginPage.aspx", "Account/WK", 1),
	} {
		if trustedLoginURL(raw) {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func capturePost(c *credentialCapture, id network.RequestID, password string) {
	c.event(&network.EventRequestWillBeSent{RequestID: id, FrameID: "main", Type: network.ResourceTypeDocument,
		DocumentURL: fixtureLoginURL, Request: credentialRequest(url.Values{"Username": {"test"}, "Password": {password}}.Encode())})
}

func captureRedirect(c *credentialCapture, id network.RequestID, target string) {
	c.event(&network.EventRequestWillBeSent{RequestID: id, FrameID: "main", Type: network.ResourceTypeDocument,
		Request:          &network.Request{URL: target, Method: "GET"},
		RedirectResponse: &network.Response{URL: fixtureLoginURL, Status: 302}})
}

func TestCredentialCaptureCorrelation(t *testing.T) {
	c := &credentialCapture{frame: "main", manual: true}
	capturePost(c, "first", "wrong")
	if got, _ := c.result(); got != nil {
		t.Fatal("unconfirmed POST was exposed")
	}
	captureRedirect(c, "unrelated", fixtureDoneURL)
	if got, _ := c.result(); got != nil {
		t.Fatal("unrelated redirect confirmed credentials")
	}
	c.event(&network.EventResponseReceived{RequestID: "first", Response: &network.Response{URL: fixtureLoginURL, Status: 200}})
	captureRedirect(c, "first", fixtureDoneURL)
	if got, _ := c.result(); got != nil {
		t.Fatal("failed credentials survived")
	}
	capturePost(c, "second", "correct")
	captureRedirect(c, "second", fixtureDoneURL)
	got, _ := c.result()
	if got == nil || got.Password != "correct" {
		t.Fatal("successful replacement was not captured")
	}
	got.Password = "changed"
	if again, _ := c.result(); again.Password != "correct" {
		t.Fatal("result aliases capture state")
	}
}

func TestCredentialCaptureInvalidation(t *testing.T) {
	for _, transition := range []any{
		&network.EventLoadingFailed{RequestID: "attempt"},
		&page.EventFrameNavigated{Frame: &cdp.Frame{ID: "main", URL: fixtureLoginURL}},
		&network.EventRequestWillBeSent{RequestID: "external", FrameID: "main", Type: network.ResourceTypeDocument,
			Request: &network.Request{URL: "https://logowanie.edukacja.olsztyn.eu/olsztyn/Account/LoginIdp/3", Method: "GET"}},
		&network.EventRequestWillBeSent{RequestID: "external", FrameID: "main", Type: network.ResourceTypeDocument,
			Request: &network.Request{URL: "https://external.test/login", Method: "GET"}},
	} {
		c := &credentialCapture{frame: "main", manual: true}
		capturePost(c, "attempt", "password")
		captureRedirect(c, "attempt", fixtureDoneURL)
		c.event(transition)
		if got, _ := c.result(); got != nil {
			t.Fatalf("candidate survived %T", transition)
		}
	}
	c := &credentialCapture{frame: "main", manual: true}
	c.event(&network.EventRequestWillBeSent{RequestID: "frame", FrameID: "child", Type: network.ResourceTypeDocument,
		DocumentURL: fixtureLoginURL, Request: credentialRequest("Username=u&Password=p")})
	captureRedirect(c, "frame", fixtureDoneURL)
	if got, _ := c.result(); got != nil {
		t.Fatal("captured a child-frame POST")
	}
	c.event(&network.EventRequestWillBeSent{RequestID: "hostile", FrameID: "main", Type: network.ResourceTypeDocument,
		DocumentURL: "https://external.test", Request: credentialRequest("Username=u&Password=p")})
	captureRedirect(c, "hostile", fixtureDoneURL)
	if got, _ := c.result(); got != nil {
		t.Fatal("captured a POST from a hostile document")
	}
}
