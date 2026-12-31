package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// verseta is a stand-in for the agent API: its token endpoints and a few routes.
type verseta struct {
	t   *testing.T
	srv *httptest.Server

	mu        sync.Mutex
	challenge string
	codes     map[string]bool
	refreshes int
	access    string // the access token routes accept
	refresh   string // the refresh token that works
	pending   int    // device polls answered "pending" first
	requests  []string
	bodies    []string
	answers   map[string]func() (int, string)
	view      string
	issuer    string // what the authorization response claims, to test RFC 9207
}

func newVerseta(t *testing.T) *verseta {
	v := &verseta{t: t, codes: map[string]bool{}, access: "vsat_one", refresh: "vsrt_one", answers: map[string]func() (int, string){}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		v.mu.Lock()
		v.challenge = q.Get("code_challenge")
		v.codes["code-1"] = true
		iss := v.issuer
		v.mu.Unlock()
		if iss == "" {
			iss = v.srv.URL
		}
		if q.Get("client_id") != clientID || q.Get("code_challenge_method") != "S256" || q.Get("resource") != v.srv.URL {
			http.Error(w, "bad authorization request", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {"code-1"}, "state": {q.Get("state")}, "iss": {iss}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f := r.PostForm
		v.mu.Lock()
		defer v.mu.Unlock()
		fail := func(code string) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": code})
		}
		issue := func() {
			v.refreshes++
			v.access, v.refresh = "vsat_"+strings.Repeat("n", v.refreshes), "vsrt_"+strings.Repeat("n", v.refreshes)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": v.access, "refresh_token": v.refresh, "expires_in": 3600, "scope": allScopes})
		}
		switch f.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(f.Get("code_verifier")))
			if !v.codes[f.Get("code")] || base64.RawURLEncoding.EncodeToString(sum[:]) != v.challenge || !strings.HasPrefix(f.Get("redirect_uri"), "http://127.0.0.1:") {
				fail("invalid_grant")
				return
			}
			delete(v.codes, f.Get("code"))
			issue()
		case "refresh_token":
			if f.Get("refresh_token") != v.refresh {
				fail("invalid_grant")
				return
			}
			issue()
		case "urn:ietf:params:oauth:grant-type:device_code":
			if v.pending > 0 {
				v.pending--
				fail("authorization_pending")
				return
			}
			issue()
		default:
			fail("unsupported_grant_type")
		}
	})
	mux.HandleFunc("POST /oauth/device", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"device_code": "vsdc_x", "user_code": "BCDF-GHJK", "verification_uri": v.srv.URL + "/device", "expires_in": 600, "interval": 5})
	})
	mux.HandleFunc("GET /oauth/done", func(_ http.ResponseWriter, r *http.Request) { v.record("GET /oauth/done", r.URL.RawQuery) })
	mux.HandleFunc("POST /oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		v.record("POST /oauth/revoke", r.PostForm.Get("token"))
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		v.mu.Lock()
		ok := r.Header.Get("Authorization") == "Bearer "+v.access
		v.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"The token is invalid or has expired. Sign in again."}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.Path
		v.record(key+workspaceSuffix(r), string(body))
		if answer, ok := v.answers[key]; ok {
			status, out := answer()
			w.WriteHeader(status)
			_, _ = io.WriteString(w, out)
			return
		}
		if key == "GET /api/workspace" {
			_, _ = io.WriteString(w, v.view)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	v.srv = httptest.NewServer(mux)
	t.Cleanup(v.srv.Close)
	v.view = `{"workspace":{"id":"ws_aaaa","name":"Acme"},"email":"owner@acme.co","role":"owner",
		"endpoints":{"openai":"https://api.test/v1","anthropic":"https://api.test/anthropic"},
		"agents":[{"id":"ag_1","name":"Order desk","status":"live","baseModel":"gpt-6-terra","requests":1200,
			"routing":{"mode":"fixed","shares":{"order-desk-v2":70},"baselineSample":5,"setAt":"2026-11-09T15:12:00Z"},
			"routes":[{"model":"order-desk-v2","kind":"fine-tune","size":"Large","share":70,"answered":68,"quality":{"asGoodOrBetter":0.97,"wins":0.1,"checks":200},"p50":0.412},{"model":"gpt-6-terra","kind":"base","share":30}],
			"history":[{"at":"2026-11-09T15:12:00Z","kind":"share","by":"owner@acme.co","text":"Fixed the split: order-desk-v2 70%"},{"at":"2026-11-02","kind":"live","text":"order-desk-v2 went live"}]}],
		"providerKeys":[{"provider":"anthropic","id":"","name":"Anthropic","masked":null},{"provider":"openai","id":"","name":"OpenAI","masked":"sk-…abcd"},{"provider":"openai","id":"pk_0123456789abcdef","label":"Staging","name":"OpenAI","masked":"sk-…wxyz"}],
		"apiKeys":[{"id":"key_00000000000000aa","name":"prod","masked":"vs_live_…1111","created":"2026-11-01","bindings":{}}],
		"members":[{"userId":"u-1","email":"owner@acme.co","role":"owner","joined":"2026-10-01"},{"userId":"u-2","email":"dev@acme.co","role":"member","joined":"2026-10-02"}],
		"invites":[],
		"billing":{"balanceNano":46580000000,"spentNano":3410000000,"savedNano":21900000000,"minBalanceNano":10000000,"hasCard":true,"autoTopUp":null}}`
	return v
}

func workspaceSuffix(r *http.Request) string {
	if ws := r.Header.Get("X-Verseta-Workspace"); ws != "" {
		return " in " + ws
	}
	return ""
}

func (v *verseta) record(request, body string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.requests = append(v.requests, request)
	v.bodies = append(v.bodies, body)
}

// terminal runs the CLI against v, signed in unless signedOut.
type terminal struct {
	t      *testing.T
	v      *verseta
	e      *env
	out    bytes.Buffer
	errOut bytes.Buffer
	store  fileStore
	now    time.Time
	envs   map[string]string
}

func newTerminal(t *testing.T, v *verseta, signedIn bool) *terminal {
	tm := &terminal{t: t, v: v, store: fileStore{path: filepath.Join(t.TempDir(), "credentials.json")}, now: time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC), envs: map[string]string{}}
	s := newSession(v.srv.URL)
	s.store, s.now, s.lock = tm.store, func() time.Time { return tm.now }, tm.store.path+".lock"
	tm.e = &env{
		stdin: strings.NewReader(""), out: &tm.out, err: &tm.errOut, session: s, sleep: func(time.Duration) {},
		getenv: func(k string) string { return tm.envs[k] },
		// The "browser": follow the authorization redirect back to the CLI's own port.
		open: func(target string) error {
			go func() {
				res, err := http.Get(target)
				if err == nil {
					res.Body.Close()
				}
			}()
			return nil
		},
	}
	if signedIn {
		if err := tm.store.save(v.srv.URL, credentials{URL: v.srv.URL, AccessToken: v.access, RefreshToken: v.refresh, Expires: tm.now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	return tm
}

func (tm *terminal) run(args ...string) int {
	tm.out.Reset()
	tm.errOut.Reset()
	return run(context.Background(), tm.e, args)
}

func expect(t *testing.T, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("got %s, want %s", g, w)
	}
}

func contains(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Fatalf("%q does not contain %q", text, want)
	}
}

func TestLoginInTheBrowser(t *testing.T) {
	v := newVerseta(t)
	tm := newTerminal(t, v, false)
	if code := tm.run("status"); code != exitSignIn {
		t.Fatalf("status before signing in exits %d, want %d", code, exitSignIn)
	}
	contains(t, tm.errOut.String(), "verseta login")

	if code := tm.run("login"); code != 0 {
		t.Fatalf("login exits %d: %s", code, tm.errOut.String())
	}
	contains(t, tm.out.String(), "Signed in")
	// The browser ends on Verseta's own page, which is not handed the code.
	landed := false
	for i := 0; i < 200 && !landed; i++ {
		v.mu.Lock()
		landed = len(v.requests) > 0 && v.requests[0] == "GET /oauth/done" && v.bodies[0] == ""
		v.mu.Unlock()
		if !landed {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !landed {
		t.Fatal("the browser was not sent on to Verseta's sign-in finished page")
	}
	saved, err := tm.store.load(v.srv.URL)
	if err != nil || saved.AccessToken != "vsat_n" || saved.RefreshToken != "vsrt_n" {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	info, _ := os.Stat(tm.store.path)
	expect(t, info.Mode().Perm(), os.FileMode(0o600))
	if strings.Contains(tm.out.String(), "vsat_") || strings.Contains(tm.out.String(), "vsrt_") {
		t.Fatal("a token was printed")
	}
	if code := tm.run("status"); code != 0 {
		t.Fatalf("status after signing in exits %d: %s", code, tm.errOut.String())
	}

	if code := tm.run("logout"); code != 0 {
		t.Fatal(tm.errOut.String())
	}
	expect(t, v.requests[len(v.requests)-1], "POST /oauth/revoke")
	expect(t, v.bodies[len(v.bodies)-1], "vsrt_n")
	if _, err := tm.store.load(v.srv.URL); err == nil {
		t.Fatal("the sign-in was kept after logout")
	}
}

func TestLoginRefusesAnAnswerFromAnotherServer(t *testing.T) {
	v := newVerseta(t)
	v.issuer = "https://evil.example"
	tm := newTerminal(t, v, false)
	if code := tm.run("login"); code == 0 {
		t.Fatal("login accepted an authorization response from another issuer")
	}
	contains(t, tm.errOut.String(), "different server")
	if _, err := tm.store.load(v.srv.URL); err == nil {
		t.Fatal("something was saved")
	}
}

func TestLoginWithADeviceCode(t *testing.T) {
	v := newVerseta(t)
	v.pending = 2
	tm := newTerminal(t, v, false)
	if code := tm.run("login", "--device"); code != 0 {
		t.Fatalf("exit %d: %s", code, tm.errOut.String())
	}
	contains(t, tm.out.String(), "BCDF-GHJK")
	contains(t, tm.out.String(), v.srv.URL+"/device")
	if saved, err := tm.store.load(v.srv.URL); err != nil || saved.AccessToken != "vsat_n" {
		t.Fatalf("saved %+v, %v", saved, err)
	}
}

func TestTheSignInRefreshesItself(t *testing.T) {
	t.Run("when the access token is about to expire", func(t *testing.T) {
		v := newVerseta(t)
		tm := newTerminal(t, v, true)
		tm.now = tm.now.Add(59*time.Minute + 30*time.Second)
		if code := tm.run("status"); code != 0 {
			t.Fatalf("exit %d: %s", code, tm.errOut.String())
		}
		expect(t, v.refreshes, 1)
		saved, _ := tm.store.load(v.srv.URL)
		expect(t, saved.RefreshToken, "vsrt_n")
	})
	t.Run("another process refreshed first", func(t *testing.T) {
		v := newVerseta(t)
		tm := newTerminal(t, v, true)
		if code := tm.run("status"); code != 0 { // loads the sign-in into this process
			t.Fatal(tm.errOut.String())
		}
		tm.now = tm.now.Add(2 * time.Hour)
		// Meanwhile another process spent the refresh token and saved the new pair.
		v.access, v.refresh = "vsat_other", "vsrt_other"
		_ = tm.store.save(v.srv.URL, credentials{URL: v.srv.URL, AccessToken: "vsat_other", RefreshToken: "vsrt_other", Expires: tm.now.Add(time.Hour)})
		if code := tm.run("status"); code != 0 {
			t.Fatalf("exit %d: %s", code, tm.errOut.String())
		}
		expect(t, v.refreshes, 0)
	})
	t.Run("a connection that has ended asks to sign in again", func(t *testing.T) {
		v := newVerseta(t)
		tm := newTerminal(t, v, true)
		v.refresh = "vsrt_gone"
		tm.now = tm.now.Add(2 * time.Hour)
		if code := tm.run("status"); code != exitSignIn {
			t.Fatalf("exit %d, want %d", code, exitSignIn)
		}
		contains(t, tm.errOut.String(), "verseta login")
		if _, err := tm.store.load(v.srv.URL); err == nil {
			t.Fatal("a dead sign-in was kept")
		}
	})
}

func TestStatusSaysTheNextStep(t *testing.T) {
	tests := []struct {
		name, setup, want string
	}{
		{name: "the first step not done", setup: `[{"step":"Connect","done":true,"next":"no"},{"step":"Create","next":"make a key"},{"step":"Send","next":"send one"}]`,
			want: "[x] Connect\n[ ] Create\n[ ] Send\n\nNext: make a key\n"},
		{name: "never an optional one", setup: `[{"step":"Send","done":true,"next":"no"},{"step":"Fund","optional":true,"next":"buy"}]`,
			want: "[x] Send\n[ ] Fund (optional)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newVerseta(t)
			v.answers["GET /api/status"] = func() (int, string) { return http.StatusOK, `{"setup":` + tt.setup + `}` }
			tm := newTerminal(t, v, true)
			expect(t, tm.run("status"), 0)
			if out := tm.out.String(); !strings.HasSuffix(out, "\n\n"+tt.want) {
				t.Fatalf("%q does not end with %q", out, tt.want)
			}
		})
	}
}

func TestCommands(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		answers     map[string]string
		wantCode    int
		wantOut     []string
		wantErr     string
		wantRequest string
		wantBody    string
	}{
		{name: "agents", args: []string{"agents"}, wantOut: []string{"Order desk", "ag_1", "fixed", "order-desk-v2 70%"}},
		{name: "one agent", args: []string{"agents", "get", "order desk"}, wantOut: []string{"97% as good or better (200 checks)", "0.41 s", "68%", "HISTORY", "2026-11-09  Fixed the split: order-desk-v2 70% (owner@acme.co)", "2026-11-02  order-desk-v2 went live"}},
		{name: "one agent as JSON", args: []string{"--json", "agents", "get", "ag_1"}, wantOut: []string{`"baseModel": "gpt-6-terra"`}},
		{name: "an unknown agent", args: []string{"agents", "get", "nope"}, wantCode: exitNotFound, wantErr: "Order desk (ag_1)"},
		{name: "turn specialists off", args: []string{"agents", "routing", "Order desk", "--mode", "base_only"},
			wantRequest: "PUT /api/agents/ag_1/routing", wantBody: `{"baselineSample":5,"expect":"2026-11-09T15:12:00Z","mode":"fixed","shares":{}}`},
		{name: "pin a version, flags before the agent", args: []string{"agents", "routing", "--mode", "fixed", "--share", "order-desk-v2=100", "--baseline", "0", "ag_1"},
			wantRequest: "PUT /api/agents/ag_1/routing", wantBody: `{"baselineSample":0,"expect":"2026-11-09T15:12:00Z","mode":"fixed","shares":{"order-desk-v2":100}}`},
		{name: "fixed needs a share", args: []string{"agents", "routing", "ag_1", "--mode", "fixed"}, wantCode: exitUsage, wantErr: "base_only"},
		{name: "a key bound by label", args: []string{"keys", "create", "--name", "staging", "--bind", "openai=staging"},
			answers:     map[string]string{"POST /api/api-keys": `{"id":"key_1","key":"vs_live_secret","masked":"vs_live_…cret"}`},
			wantRequest: "POST /api/api-keys", wantBody: `{"bindings":{"openai":"pk_0123456789abcdef"},"name":"staging"}`, wantOut: []string{"vs_live_secret", "only time"}},
		{name: "revoke by name", args: []string{"keys", "revoke", "prod"}, wantRequest: "DELETE /api/api-keys/key_00000000000000aa", wantOut: []string{"Revoked vs_live_…1111"}},
		{name: "provider keys", args: []string{"provider-keys"}, wantOut: []string{"not connected", "Staging", "sk-…wxyz"}},
		{name: "remove a labelled provider key", args: []string{"provider-keys", "rm", "openai", "staging"}, wantRequest: "DELETE /api/provider-keys/openai/pk_0123456789abcdef"},
		{name: "billing", args: []string{"billing"}, wantOut: []string{"$46.58", "$21.90", "saved"}},
		{name: "buy", args: []string{"billing", "buy", "50"}, wantRequest: "POST /api/billing/buy", wantOut: []string{"Charged $50"}},
		{name: "top-up rule", args: []string{"billing", "auto-topup", "--below", "20", "--add", "100", "--daily-limit", "300"},
			wantRequest: "PUT /api/billing/auto-topup", wantBody: `{"amountUsd":100,"dailyLimitUsd":300,"thresholdUsd":20}`},
		{name: "top-up off", args: []string{"billing", "auto-topup", "off"}, wantRequest: "DELETE /api/billing/auto-topup"},
		{name: "invite", args: []string{"team", "invite", "new@acme.co"}, wantRequest: "POST /api/invites", wantBody: `{"email":"new@acme.co"}`},
		{name: "remove a member by address", args: []string{"team", "remove", "DEV@acme.co"}, wantRequest: "DELETE /api/members/u-2"},
		{name: "end a connection", args: []string{"connections", "revoke", "gr_0000000000000001"}, wantRequest: "DELETE /api/connections/gr_0000000000000001"},
		{name: "any route, raw", args: []string{"api", "patch", "/api/workspace", "-d", `{"name":"Acme Inc"}`}, wantRequest: "PATCH /api/workspace", wantBody: `{"name":"Acme Inc"}`},
		{name: "a joined workspace", args: []string{"--workspace", "ws_bbbb", "team", "invite", "a@b.co"}, wantRequest: "POST /api/invites in ws_bbbb"},
		{name: "a refusal exits 1 with Verseta's words", args: []string{"billing", "buy", "50"}, answers: map[string]string{"POST /api/billing/buy": `403 {"error":"Only the workspace’s owner manages its credit."}`},
			wantCode: exitRefused, wantErr: "Only the workspace’s owner"},
		{name: "an unknown command", args: []string{"frobnicate"}, wantCode: exitUsage, wantErr: "Unknown command"},
		{name: "help", args: []string{"help"}, wantOut: []string{"verseta login", "Exit codes", "verseta version"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := newVerseta(t)
			for route, answer := range tt.answers {
				status, body := http.StatusOK, answer
				if len(answer) > 4 && answer[3] == ' ' && answer[0] >= '1' && answer[0] <= '5' {
					status = int(answer[0]-'0')*100 + int(answer[1]-'0')*10 + int(answer[2]-'0')
					body = answer[4:]
				}
				v.answers[route] = func() (int, string) { return status, body }
			}
			tm := newTerminal(t, v, true)
			if code := tm.run(tt.args...); code != tt.wantCode {
				t.Fatalf("exit %d, want %d: %s%s", code, tt.wantCode, tm.out.String(), tm.errOut.String())
			}
			for _, want := range tt.wantOut {
				contains(t, tm.out.String(), want)
			}
			if tt.wantErr != "" {
				contains(t, tm.errOut.String(), tt.wantErr)
			}
			if tt.wantRequest != "" {
				last := len(v.requests) - 1
				expect(t, v.requests[last], tt.wantRequest)
				if tt.wantBody != "" {
					var got, want any
					_ = json.Unmarshal([]byte(v.bodies[last]), &got)
					_ = json.Unmarshal([]byte(tt.wantBody), &want)
					expect(t, got, want)
				}
			}
		})
	}
}

func TestBuyingWithNoSavedCardPrintsThePaymentLink(t *testing.T) {
	v := newVerseta(t)
	v.answers["POST /api/billing/buy"] = func() (int, string) { return http.StatusConflict, `{"error":"No saved card."}` }
	v.answers["POST /api/billing/checkout"] = func() (int, string) { return http.StatusOK, `{"url":"https://checkout.stripe.com/c/pay/cs_1"}` }
	tm := newTerminal(t, v, true)
	if code := tm.run("billing", "buy", "$25"); code != 0 {
		t.Fatal(tm.errOut.String())
	}
	contains(t, tm.out.String(), "https://checkout.stripe.com/c/pay/cs_1")
	contains(t, tm.out.String(), "nothing was charged")
}

func TestAProviderKeyGoesStraightToVerseta(t *testing.T) {
	const secret = "sk-proj-THIS-IS-THE-SECRET"
	sources := []struct {
		name  string
		args  []string
		setup func(tm *terminal)
		want  string
	}{
		{name: "from the environment", args: []string{"provider-keys", "set", "openai", "--from-env", "OPENAI_API_KEY"},
			setup: func(tm *terminal) { tm.envs["OPENAI_API_KEY"] = secret + "\n" }, want: "PUT /api/provider-keys/openai"},
		{name: "from a file, as a labelled key", args: []string{"provider-keys", "set", "OpenAI", "--label", "Staging", "--from-file", "KEYFILE"},
			want: "POST /api/provider-keys/openai"},
		{name: "from a dotenv file, read and never run", args: []string{"provider-keys", "set", "openai", "--from-dotenv", "DOTENV"},
			want: "PUT /api/provider-keys/openai"},
		{name: "from a named variable in a dotenv file", args: []string{"provider-keys", "set", "openai", "--from-dotenv", "DOTENV:STAGING_OPENAI_KEY", "--label", "Staging"},
			want: "POST /api/provider-keys/openai"},
		{name: "from standard input", args: []string{"provider-keys", "set", "openai"},
			setup: func(tm *terminal) { tm.e.stdin = strings.NewReader("  " + secret + "\n") }, want: "PUT /api/provider-keys/openai"},
	}
	for _, tt := range sources {
		t.Run(tt.name, func(t *testing.T) {
			v := newVerseta(t)
			for _, route := range []string{"PUT /api/provider-keys/openai", "POST /api/provider-keys/openai"} {
				v.answers[route] = func() (int, string) { return http.StatusOK, `{"masked":"sk-…CRET"}` }
			}
			tm := newTerminal(t, v, true)
			if tt.setup != nil {
				tt.setup(tm)
			}
			for i, a := range tt.args {
				if a == "KEYFILE" {
					path := filepath.Join(t.TempDir(), "key")
					_ = os.WriteFile(path, []byte(secret+"\n"), 0o600)
					tt.args[i] = path
				}
				if file, variable, _ := strings.Cut(a, ":"); file == "DOTENV" {
					path := filepath.Join(t.TempDir(), ".env")
					// A line that would run a command if the file were sourced; it must only ever be read.
					_ = os.WriteFile(path, []byte("# keys\nPORT=3000\nexport OPENAI_API_KEY=\""+secret+"\"\nSTAGING_OPENAI_KEY='"+secret+"' # staging\nOOPS=$(touch "+filepath.Join(t.TempDir(), "ran")+")\n"), 0o600)
					tt.args[i] = strings.TrimSuffix(path+":"+variable, ":")
				}
			}
			if code := tm.run(tt.args...); code != 0 {
				t.Fatalf("exit %d: %s", code, tm.errOut.String())
			}
			last := len(v.requests) - 1
			expect(t, v.requests[last], tt.want)
			var body map[string]string
			_ = json.Unmarshal([]byte(v.bodies[last]), &body)
			expect(t, body["key"], secret)
			if strings.Contains(tm.out.String()+tm.errOut.String(), secret) {
				t.Fatal("the provider key was printed")
			}
			contains(t, tm.out.String(), "sk-…CRET")
		})
	}
	t.Run("never as an argument, and not from a variable that is unset", func(t *testing.T) {
		v := newVerseta(t)
		tm := newTerminal(t, v, true)
		if code := tm.run("provider-keys", "set", "openai", secret); code != exitUsage {
			t.Fatalf("exit %d, want usage", code)
		}
		if code := tm.run("provider-keys", "set", "openai", "--from-env", "NOPE"); code != exitUsage {
			t.Fatalf("exit %d, want usage", code)
		}
		contains(t, tm.errOut.String(), "$NOPE is not set")
		if code := tm.run("provider-keys", "set", "openai", "--from-env", "A", "--from-dotenv", "b"); code != exitUsage {
			t.Fatalf("two sources exit %d, want usage", code)
		}
		empty := filepath.Join(t.TempDir(), ".env")
		_ = os.WriteFile(empty, []byte("PORT=3000\n"), 0o600)
		if code := tm.run("provider-keys", "set", "anthropic", "--from-dotenv", empty); code != exitUsage {
			t.Fatalf("a dotenv file without the variable exits %d, want usage", code)
		}
		contains(t, tm.errOut.String(), "has no ANTHROPIC_API_KEY")
		expect(t, len(v.requests), 0)
	})
}

func TestAVersetaKeyIsWrittenToDotenvWithoutBeingPrinted(t *testing.T) {
	v := newVerseta(t)
	v.answers["POST /api/api-keys"] = func() (int, string) {
		return http.StatusCreated, `{"id":"key_1","key":"vs_live_THE_SECRET","masked":"vs_live_…CRET"}`
	}
	tm := newTerminal(t, v, true)
	path := filepath.Join(t.TempDir(), ".env")
	_ = os.WriteFile(path, []byte("# app\nOPENAI_API_KEY=sk-old\nexport VERSETA_API_KEY=vs_live_old\nPORT=3000\n"), 0o644)
	if code := tm.run("keys", "create", "--name", "staging", "--write-env", path); code != 0 {
		t.Fatalf("exit %d: %s", code, tm.errOut.String())
	}
	if strings.Contains(tm.out.String(), "vs_live_THE_SECRET") {
		t.Fatal("the key was printed")
	}
	contains(t, tm.out.String(), "vs_live_…CRET")
	raw, _ := os.ReadFile(path)
	expect(t, string(raw), "# app\nOPENAI_API_KEY=sk-old\nVERSETA_API_KEY=vs_live_THE_SECRET\nPORT=3000\n")
	info, _ := os.Stat(path)
	expect(t, info.Mode().Perm(), os.FileMode(0o600)) // a file others could read is made private once it holds the key

	fresh := filepath.Join(t.TempDir(), ".env.local")
	if code := tm.run("keys", "create", "--write-env", fresh+":STAGING_KEY"); code != 0 {
		t.Fatal(tm.errOut.String())
	}
	raw, _ = os.ReadFile(fresh)
	expect(t, string(raw), "STAGING_KEY=vs_live_THE_SECRET\n")
	info, _ = os.Stat(fresh)
	expect(t, info.Mode().Perm(), os.FileMode(0o600))

	// A symbolic link is refused: the key would land wherever it points.
	target := filepath.Join(t.TempDir(), "elsewhere")
	link := filepath.Join(t.TempDir(), ".env")
	_ = os.WriteFile(target, []byte("A=1\n"), 0o600)
	if err := os.Symlink(target, link); err == nil {
		if code := tm.run("keys", "create", "--write-env", link); code == 0 {
			t.Fatal("a key was written through a symbolic link")
		}
		raw, _ = os.ReadFile(target)
		expect(t, string(raw), "A=1\n")
	}

	// A key that could not be stored is revoked, not left where nobody can use or see it.
	if code := tm.run("keys", "create", "--write-env", filepath.Join(t.TempDir(), "no-such-dir", ".env")); code == 0 {
		t.Fatal("an unwritable path succeeded")
	}
	expect(t, v.requests[len(v.requests)-1], "DELETE /api/api-keys/key_1")
	contains(t, tm.errOut.String(), "The key was revoked")

	// And if even the revoke fails, the person is told which key to revoke, not that nothing was left behind.
	v.answers["DELETE /api/api-keys/key_1"] = func() (int, string) { return http.StatusInternalServerError, `{"error":"Something went wrong."}` }
	if code := tm.run("keys", "create", "--write-env", filepath.Join(t.TempDir(), "no-such-dir", ".env")); code == 0 {
		t.Fatal("an unwritable path succeeded")
	}
	contains(t, tm.errOut.String(), "could not be revoked either")
	contains(t, tm.errOut.String(), "verseta keys revoke key_1")
}

func TestDotenvLines(t *testing.T) {
	tests := []struct {
		line        string
		name, value string
		ok          bool
	}{
		{"OPENAI_API_KEY=sk-1", "OPENAI_API_KEY", "sk-1", true},
		{"export OPENAI_API_KEY=sk-1", "OPENAI_API_KEY", "sk-1", true},
		{`  KEY = "quoted value"  `, "KEY", "quoted value", true},
		{"KEY='single # not a comment'", "KEY", "single # not a comment", true},
		{"KEY=value # a comment", "KEY", "value", true},
		{"KEY='quoted' # then a comment", "KEY", "quoted", true},
		{`KEY="unterminated`, "KEY", `"unterminated`, true},
		{"KEY=", "KEY", "", true},
		{"# KEY=commented", "", "", false},
		{"", "", "", false},
		{"not an assignment", "", "", false},
		{"=value", "", "value", false},
	}
	for _, tt := range tests {
		name, value, ok := dotenvAssignment(tt.line)
		if name != tt.name || value != tt.value || ok != tt.ok {
			t.Errorf("%q: got (%q, %q, %v), want (%q, %q, %v)", tt.line, name, value, ok, tt.name, tt.value, tt.ok)
		}
	}
}

func TestTheVersetaURL(t *testing.T) {
	tests := []struct {
		raw, want string
	}{
		{"https://mcp.verseta.ai", "https://mcp.verseta.ai"},
		{"https://mcp.example.test/", "https://mcp.example.test"},
		{"http://localhost:8080", "http://localhost:8080"},
		{"http://127.0.0.1:3000", "http://127.0.0.1:3000"},
		{"http://mcp.verseta.ai", ""},            // the sign-in would cross the network in the clear
		{"https://mcp.verseta.ai/some/path", ""}, // only a host
		{"https://user:pw@mcp.verseta.ai", ""},   // no credentials
		{"https://mcp.verseta.ai?x=1", ""},       // no query
		{"https://mcp.verseta.ai -a other", ""},  // one word: it names a keychain entry
		{"https://mcp.verseta.ai\nadd-generic-password", ""},
		{"mcp.verseta.ai", ""},
		{"", ""},
	}
	for _, tt := range tests {
		got, err := validURL(tt.raw)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%q: got (%q, %v), want %q", tt.raw, got, err, tt.want)
		}
	}
	tm := newTerminal(t, newVerseta(t), true)
	tm.e.session = nil
	if code := tm.run("--url", "http://evil.example", "status"); code != exitUsage {
		t.Fatalf("a plain-http URL exits %d, want usage", code)
	}
	contains(t, tm.errOut.String(), "must be https")
}

func TestTheTokenGoesOnlyToVerseta(t *testing.T) {
	var elsewhere string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { elsewhere = r.Header.Get("Authorization") }))
	defer other.Close()
	store := fileStore{path: filepath.Join(t.TempDir(), "credentials.json")}
	_ = store.save("https://mcp.verseta.ai", credentials{AccessToken: "vsat_one", RefreshToken: "vsrt_one", Expires: time.Now().Add(time.Hour)})
	s := newSession("https://mcp.verseta.ai")
	s.store, s.lock = store, store.path+".lock"
	req, _ := http.NewRequest(http.MethodGet, other.URL+"/redirected-here", nil)
	res, err := bearer{s}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	expect(t, elsewhere, "")
}

func TestTheStdioBridge(t *testing.T) {
	// Verseta's MCP server, which needs the sign-in's token.
	upstream := mcp.NewServer(&mcp.Implementation{Name: "verseta", Version: "1"}, &mcp.ServerOptions{Instructions: "Start with get_status."})
	type in struct {
		Agent string `json:"agent"`
	}
	mcp.AddTool(upstream, &mcp.Tool{Name: "get_agent", Description: "One agent."}, func(_ context.Context, _ *mcp.CallToolRequest, args in) (*mcp.CallToolResult, any, error) {
		return nil, map[string]string{"agent": args.Agent, "status": "live"}, nil
	})
	mcp.AddTool(upstream, &mcp.Tool{Name: "buy_credits", Description: "Buy credit."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return nil, map[string]bool{"charged": true}, nil
	})
	upstream.AddResource(&mcp.Resource{URI: "verseta://docs/llms.txt", Name: "llms.txt"}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: "verseta://docs/llms.txt", Text: "the manual"}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	var tokens []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokens = append(tokens, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer vsat_one" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// As the agent API does for a tool the connection was not given: 403, with a JSON-RPC error for a body.
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var call struct {
			ID     json.RawMessage       `json:"id"`
			Params struct{ Name string } `json:"params"`
		}
		if json.Unmarshal(body, &call) == nil && call.Params.Name == "buy_credits" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "error": map[string]any{"code": -32001, "message": "This connection wasn’t given billing:write."}})
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	store := fileStore{path: filepath.Join(t.TempDir(), "credentials.json")}
	_ = store.save(srv.URL, credentials{URL: srv.URL, AccessToken: "vsat_one", RefreshToken: "vsrt_one", Expires: time.Now().Add(time.Hour)})
	s := newSession(srv.URL)
	s.store, s.lock = store, store.path+".lock"
	e := &env{out: io.Discard, err: io.Discard, session: s}

	agentSide, bridgeSide := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- mcpServe(ctx, e, bridgeSide) }()
	agent, err := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "1"}, nil).Connect(ctx, agentSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, agent.InitializeResult().Instructions, "get_status")
	tools, err := agent.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("tools %+v, %v", tools, err)
	}
	res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "get_agent", Arguments: map[string]any{"agent": "Order desk"}})
	if err != nil || res.IsError {
		t.Fatalf("call %+v, %v", res, err)
	}
	contains(t, res.Content[0].(*mcp.TextContent).Text, `"agent":"Order desk"`)
	// A call Verseta refuses comes back as a refusal the agent can read, and the bridge carries on.
	refused, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "buy_credits"})
	if err == nil && !refused.IsError {
		t.Fatalf("the refused call succeeded: %+v", refused)
	}
	words := ""
	if err != nil {
		words = err.Error()
	} else {
		words = refused.Content[0].(*mcp.TextContent).Text
	}
	contains(t, words, "billing:write")
	res, err = agent.CallTool(ctx, &mcp.CallToolParams{Name: "get_agent", Arguments: map[string]any{"agent": "Returns"}})
	if err != nil || res.IsError {
		t.Fatalf("the bridge stopped after a refusal: %+v, %v", res, err)
	}
	manual, err := agent.ReadResource(ctx, &mcp.ReadResourceParams{URI: "verseta://docs/llms.txt"})
	if err != nil || manual.Contents[0].Text != "the manual" {
		t.Fatalf("manual %+v, %v", manual, err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, tok := range tokens {
		expect(t, tok, "Bearer vsat_one")
	}

	// Signed out, the bridge says so rather than serving nothing.
	signedOut := newSession(srv.URL)
	signedOut.store = fileStore{path: filepath.Join(t.TempDir(), "none.json")}
	if err := mcpServe(ctx, &env{out: io.Discard, err: io.Discard, session: signedOut}, bridgeSide); err != errSignedOut {
		t.Fatalf("got %v, want the sign-in error", err)
	}
}
