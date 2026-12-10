// Package auth logs wr in to Roomve Workspace: OAuth 2.1 with PKCE in the browser (the same flow Claude uses to
// connect Roomve MCP, with a redirect to a local port) or a personal token made on the Connect page.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/roomve-lab/roomve-workspace-cli/internal/config"
)

// Metadata is the part of the authorization server metadata (RFC 8414) that wr uses.
type Metadata struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
	RevocationEndpoint    string `json:"revocation_endpoint"`
}

var httpClient = &http.Client{Timeout: 30 * time.Second}

// Discover reads the metadata of the issuer <base>/mcp.
func Discover(ctx context.Context, base string) (*Metadata, error) {
	var m Metadata
	if err := getJSON(ctx, base+"/.well-known/oauth-authorization-server/mcp", &m); err != nil {
		return nil, fmt.Errorf("cannot read the login settings of %s: %w", base, err)
	}
	if m.AuthorizationEndpoint == "" || m.TokenEndpoint == "" || m.RegistrationEndpoint == "" {
		return nil, errors.New("the server does not offer the browser login")
	}
	return &m, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

// BrowserLogin runs the whole OAuth flow: a local listener, the client registration for its address, the consent
// page in the browser, the exchange of the code. say prints messages for the person.
func BrowserLogin(ctx context.Context, base, clientName string, openBrowser bool, say func(string)) (*config.Auth, error) {
	meta, err := Discover(ctx, base)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("cannot open a local port for the login: %w", err)
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port)

	clientID, err := register(ctx, meta.RegistrationEndpoint, clientName, redirect)
	if err != nil {
		return nil, err
	}
	verifier := randomString(48)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomString(24)

	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
		"state":                 {state},
		"resource":              {base + "/mcp"},
	}
	authURL := meta.AuthorizationEndpoint + "?" + q.Encode()

	type outcome struct {
		code string
		err  error
	}
	got := make(chan outcome, 1)
	var once sync.Once
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		p := r.URL.Query()
		var o outcome
		switch {
		case p.Get("state") != state:
			o.err = errors.New("the answer of the login does not match this request: try again")
		case p.Get("error") != "":
			o.err = fmt.Errorf("login refused: %s", strings.TrimSpace(p.Get("error")+" "+p.Get("error_description")))
		case p.Get("code") == "":
			o.err = errors.New("the login answered without a code")
		default:
			o.code = p.Get("code")
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		msg := "You are logged in. You can close this tab and go back to the terminal."
		if o.err != nil {
			msg = "Login failed: " + html.EscapeString(o.err.Error())
		}
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Roomve CLI</title>`+
			`<body style="font-family:system-ui,sans-serif;margin:4rem auto;max-width:32rem;text-align:center">`+
			`<h1>Roomve CLI</h1><p>%s</p></body>`, msg)
		once.Do(func() { got <- o })
	})}
	go srv.Serve(ln)                         //nolint:errcheck
	defer srv.Shutdown(context.Background()) //nolint:errcheck

	say("Open this page to log in to " + strings.TrimPrefix(base, "https://") + ":\n  " + authURL)
	if openBrowser {
		if err := Open(authURL); err == nil {
			say("(opened in your browser; waiting for the approval…)")
			openBrowser = false
		}
	}
	if !openBrowser {
		say("The page must be opened on this computer: it sends the approval back to " + redirect + ".\n" +
			"Without a browser here, use a personal token instead: wr login --token rmcp_…")
	}

	var o outcome
	select {
	case o = <-got:
	case <-time.After(10 * time.Minute):
		return nil, errors.New("no approval within 10 minutes: run `wr login` again")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if o.err != nil {
		return nil, o.err
	}
	tok, err := postToken(ctx, meta.TokenEndpoint, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {o.code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"code_verifier": {verifier},
		"resource":      {base + "/mcp"},
	})
	if err != nil {
		return nil, err
	}
	return &config.Auth{
		Kind:         "oauth",
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		ExpiresAt:    expiry(tok.ExpiresIn),
		ClientID:     clientID,
		TokenURL:     meta.TokenEndpoint,
		RevokeURL:    meta.RevocationEndpoint,
	}, nil
}

// Refresh trades the refresh token for a new pair (the old refresh token stops working).
func Refresh(ctx context.Context, a *config.Auth) error {
	if a.Kind != "oauth" || a.RefreshToken == "" || a.TokenURL == "" {
		return errors.New("this login cannot be renewed: run `wr login`")
	}
	tok, err := postToken(ctx, a.TokenURL, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {a.RefreshToken},
		"client_id":     {a.ClientID},
	})
	if err != nil {
		return fmt.Errorf("the login has expired (%v): run `wr login`", err)
	}
	a.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		a.RefreshToken = tok.RefreshToken
	}
	a.ExpiresAt = expiry(tok.ExpiresIn)
	return nil
}

// Revoke ends an OAuth session on the server (best effort).
func Revoke(ctx context.Context, a *config.Auth) error {
	if a.Kind != "oauth" || a.RevokeURL == "" {
		return nil
	}
	var last error
	for _, t := range []struct{ tok, hint string }{{a.RefreshToken, "refresh_token"}, {a.AccessToken, "access_token"}} {
		if t.tok == "" {
			continue
		}
		// The MCP SDK wants the client_secret field even for a public client: empty.
		form := url.Values{"token": {t.tok}, "token_type_hint": {t.hint}, "client_id": {a.ClientID}, "client_secret": {""}}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.RevokeURL, strings.NewReader(form.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := httpClient.Do(req)
		if err != nil {
			last = err
			continue
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			last = fmt.Errorf("HTTP %d", resp.StatusCode)
		} else {
			return nil // revoking one token of the family revokes the whole family
		}
	}
	return last
}

func register(ctx context.Context, endpoint, name, redirect string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":                name,
		"client_uri":                 "https://github.com/roomve-lab/roomve-workspace-cli",
		"redirect_uris":              []string{redirect},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot register wr with the server: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		ClientID  string `json:"client_id"`
		Error     string `json:"error"`
		ErrorDesc string `json:"error_description"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(data, &out)
	if resp.StatusCode >= 300 || out.ClientID == "" {
		return "", fmt.Errorf("the server refused to register wr: HTTP %d %s %s", resp.StatusCode, out.Error, out.ErrorDesc)
	}
	return out.ClientID, nil
}

func postToken(ctx context.Context, endpoint string, form url.Values) (*tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the server: %w", err)
	}
	defer resp.Body.Close()
	var t tokenResponse
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = json.Unmarshal(data, &t)
	if resp.StatusCode >= 300 || t.AccessToken == "" {
		if t.Error != "" {
			return nil, fmt.Errorf("%s %s", t.Error, t.ErrorDesc)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return &t, nil
}

func getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

func expiry(seconds int64) time.Time {
	if seconds <= 0 {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(seconds) * time.Second)
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Open opens a URL in the default browser.
func Open(u string) error {
	if os.Getenv("WR_NO_BROWSER") != "" {
		return errors.New("disabled")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no display")
		}
		cmd = exec.Command("xdg-open", u)
	}
	cmd.Stdout, cmd.Stderr = nil, nil
	return cmd.Start()
}
