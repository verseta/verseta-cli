package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// clientID is this CLI, which the authorization server knows without registration.
const clientID = "verseta-cli"

const allScopes = "workspace:read workspace:write keys:write billing:write"

// credentials is one sign-in. It is kept in the system keychain where there is one, else in a file only the user
// can read.
type credentials struct {
	URL          string    `json:"url"`
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	Expires      time.Time `json:"expires"`
	Scope        string    `json:"scope"`
}

// errSignedOut means there is no usable sign-in; the command exits 3.
var errSignedOut = errors.New("Not signed in. Run: verseta login")

// session holds the sign-in for one Verseta URL and refreshes it as it expires.
type session struct {
	url   string
	http  *http.Client
	store credentialStore
	now   func() time.Time
	// lock is a file locked while the sign-in is refreshed, so processes sharing it refresh one at a time.
	lock string

	mu    sync.Mutex
	creds *credentials
}

func newSession(baseURL string) *session {
	return &session{
		url: strings.TrimSuffix(baseURL, "/"), http: &http.Client{Timeout: 60 * time.Second}, store: defaultStore(), now: time.Now,
		lock: credentialsPath() + ".lock",
	}
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

func (s *session) tokenRequest(ctx context.Context, form url.Values) (tokenResponse, int, error) {
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.http.Do(req)
	if err != nil {
		return tokenResponse{}, 0, unreachable(err)
	}
	defer res.Body.Close()
	var out tokenResponse
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out); err != nil {
		return tokenResponse{}, res.StatusCode, fmt.Errorf("Verseta answered with something unreadable (status %d).", res.StatusCode)
	}
	return out, res.StatusCode, nil
}

func (s *session) keep(tok tokenResponse) error {
	s.creds = &credentials{
		URL: s.url, AccessToken: tok.AccessToken, RefreshToken: tok.RefreshToken, Scope: tok.Scope,
		Expires: s.now().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}
	return s.store.save(s.url, *s.creds)
}

// token returns an access token that is good for at least another minute, refreshing the sign-in when it is not.
func (s *session) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.creds == nil {
		c, err := s.store.load(s.url)
		if err != nil {
			return "", errSignedOut
		}
		s.creds = &c
	}
	if s.now().Before(s.creds.Expires.Add(-time.Minute)) {
		return s.creds.AccessToken, nil
	}
	return s.refresh(ctx)
}

// refresh replaces the tokens, one process at a time. Another process may have refreshed first, so the stored
// sign-in is read again before the refresh token is spent, and again if it turns out to have been replaced.
func (s *session) refresh(ctx context.Context) (string, error) {
	if unlock, err := lockFile(s.lock); err == nil {
		defer unlock()
	}
	for attempt := 0; attempt < 2; attempt++ {
		if stored, err := s.store.load(s.url); err == nil && stored.RefreshToken != s.creds.RefreshToken {
			s.creds = &stored
			if s.now().Before(stored.Expires.Add(-time.Minute)) {
				return stored.AccessToken, nil
			}
		}
		tok, status, err := s.tokenRequest(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.creds.RefreshToken}})
		if err != nil {
			return "", err
		}
		if status == http.StatusOK {
			if err := s.keep(tok); err != nil {
				return "", err
			}
			return tok.AccessToken, nil
		}
		if tok.Error != "invalid_grant" {
			return "", fmt.Errorf("Could not refresh the sign-in: %s", tok.Description)
		}
	}
	_ = s.store.remove(s.url)
	s.creds = nil
	return "", errSignedOut
}

func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// login signs in through the browser: the authorization code flow with PKCE, the code coming back to a port on
// this machine.
func (s *session) login(ctx context.Context, out io.Writer, open func(string) error) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("Could not listen for the sign-in to come back: %w. Try: verseta login --device", err)
	}
	defer listener.Close()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", listener.Addr().(*net.TCPAddr).Port)
	verifier, state := randomString(48), randomString(24)
	sum := sha256.Sum256([]byte(verifier))
	authorize := s.url + "/oauth/authorize?" + url.Values{
		"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"resource": {s.url}, "scope": {allScopes},
	}.Encode()

	type result struct {
		code string
		err  error
	}
	done := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		var res result
		switch {
		case q.Get("state") != state:
			res.err = errors.New("The sign-in came back for a different request. Run verseta login again.")
		case q.Get("iss") != s.url: // RFC 9207: the answer must come from the server that was asked
			res.err = errors.New("The sign-in came back from a different server. Nothing was signed in.")
		case q.Get("error") != "":
			res.err = errors.New("Sign-in was cancelled.")
		case q.Get("code") == "":
			res.err = errors.New("The sign-in came back without a code. Run verseta login again.")
		default:
			res.code = q.Get("code")
		}
		// The browser goes on to Verseta's own page, which says how it went; the code leaves the address bar.
		landing := s.url + "/oauth/done"
		if res.err != nil {
			landing += "?result=failed"
		}
		http.Redirect(w, r, landing, http.StatusFound)
		select {
		case done <- res:
		default:
		}
	})}
	go func() { _ = srv.Serve(listener) }()
	defer srv.Close()

	fmt.Fprintf(out, "Opening your browser to sign in. If it doesn’t open, visit:\n\n  %s\n\n", authorize)
	if open != nil {
		_ = open(authorize)
	}
	var got result
	select {
	case got = <-done:
	case <-ctx.Done():
		return errors.New("Sign-in timed out. Run verseta login again, or verseta login --device on a machine with no browser.")
	}
	if got.err != nil {
		return got.err
	}
	tok, status, err := s.tokenRequest(ctx, url.Values{
		"grant_type": {"authorization_code"}, "code": {got.code}, "redirect_uri": {redirect}, "code_verifier": {verifier}, "resource": {s.url},
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("Sign-in failed: %s", tok.Description)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keep(tok)
}

// loginDevice signs in with a device code (RFC 8628): the person approves in a browser on any device.
func (s *session) loginDevice(ctx context.Context, out io.Writer, sleep func(time.Duration)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/oauth/device", strings.NewReader(url.Values{"client_id": {clientID}, "scope": {allScopes}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.http.Do(req)
	if err != nil {
		return unreachable(err)
	}
	defer res.Body.Close()
	var device struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
		URI        string `json:"verification_uri"`
		Complete   string `json:"verification_uri_complete"`
		ExpiresIn  int    `json:"expires_in"`
		Interval   int    `json:"interval"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&device); err != nil || res.StatusCode != http.StatusOK || device.DeviceCode == "" {
		return fmt.Errorf("Could not start a device sign-in (status %d).", res.StatusCode)
	}
	fmt.Fprintf(out, "On any device, open:\n\n  %s\n\nand enter the code:\n\n  %s\n\nWaiting for you to approve…\n", device.URI, device.UserCode)
	interval := time.Duration(max(device.Interval, 1)) * time.Second
	deadline := s.now().Add(time.Duration(device.ExpiresIn) * time.Second)
	for s.now().Before(deadline) {
		sleep(interval)
		tok, status, err := s.tokenRequest(ctx, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {device.DeviceCode}})
		if err != nil {
			return err
		}
		switch {
		case status == http.StatusOK:
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.keep(tok)
		case tok.Error == "authorization_pending":
		case tok.Error == "slow_down":
			interval += 5 * time.Second
		case tok.Error == "access_denied":
			return errors.New("Sign-in was declined.")
		default:
			return fmt.Errorf("Sign-in failed: %s", tok.Description)
		}
	}
	return errors.New("The code expired before it was approved. Run verseta login --device again.")
}

// logout ends the connection at Verseta and forgets it here.
func (s *session) logout(ctx context.Context) error {
	c, err := s.store.load(s.url)
	if err != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/oauth/revoke", strings.NewReader(url.Values{"token": {c.RefreshToken}}.Encode()))
	if err == nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if res, err := s.http.Do(req); err == nil {
			res.Body.Close()
		}
	}
	return s.store.remove(s.url)
}

// validURL checks the Verseta URL the CLI was pointed at: HTTPS, or plain HTTP on this machine for development, and
// nothing but a host. The sign-in's tokens are sent to it, so it is never guessed at or cleaned up.
func validURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" || strings.ContainsAny(raw, " \t\r\n\"'\\") {
		return "", fmt.Errorf("%q is not a Verseta URL. It looks like https://mcp.verseta.ai", raw)
	}
	host := u.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", fmt.Errorf("%q must be https, so the sign-in is never sent in the clear", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

func openBrowser(target string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", target).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
	}
	return exec.Command("xdg-open", target).Start()
}

type credentialStore interface {
	load(url string) (credentials, error)
	save(url string, c credentials) error
	remove(url string) error
}

func defaultStore() credentialStore {
	if runtime.GOOS == "darwin" && os.Getenv("VERSETA_CREDENTIALS_FILE") == "" {
		if _, err := exec.LookPath("security"); err == nil {
			return keychain{}
		}
	}
	return fileStore{path: credentialsPath()}
}

func credentialsPath() string {
	if p := os.Getenv("VERSETA_CREDENTIALS_FILE"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "verseta", "credentials.json")
}

// fileStore keeps sign-ins in one JSON file, readable only by the user.
type fileStore struct{ path string }

func (f fileStore) all() map[string]credentials {
	out := map[string]credentials{}
	if raw, err := os.ReadFile(f.path); err == nil {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func (f fileStore) write(all map[string]credentials) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

func (f fileStore) load(url string) (credentials, error) {
	c, ok := f.all()[url]
	if !ok {
		return credentials{}, errSignedOut
	}
	return c, nil
}

func (f fileStore) save(url string, c credentials) error {
	all := f.all()
	all[url] = c
	return f.write(all)
}

func (f fileStore) remove(url string) error {
	all := f.all()
	delete(all, url)
	return f.write(all)
}

// keychain keeps sign-ins in the macOS login keychain. The secret is handed to `security` on its standard input,
// never as an argument, where other processes could read it.
type keychain struct{}

const keychainService = "ai.verseta.cli"

func (keychain) load(url string) (credentials, error) {
	raw, err := exec.Command("security", "find-generic-password", "-s", keychainService, "-a", url, "-w").Output()
	if err != nil {
		return credentials{}, errSignedOut
	}
	var c credentials
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || json.Unmarshal(decoded, &c) != nil {
		return credentials{}, errSignedOut
	}
	return c, nil
}

func (keychain) save(url string, c credentials) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// The line is read by `security` as a command: the URL was checked to be a plain one (validURL), and is
	// refused here if it could be read as more than one word.
	if strings.ContainsAny(url, " \t\r\n\"'\\") {
		return errors.New("saving the sign-in to the keychain: the URL has characters a keychain entry cannot be named with")
	}
	cmd := exec.Command("security", "-i")
	cmd.Stdin = bytes.NewBufferString(fmt.Sprintf("add-generic-password -U -s %s -a %s -w %s\n", keychainService, url, base64.StdEncoding.EncodeToString(raw)))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("saving the sign-in to the keychain: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (keychain) remove(url string) error {
	_ = exec.Command("security", "delete-generic-password", "-s", keychainService, "-a", url).Run()
	return nil
}
