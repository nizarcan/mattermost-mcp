package mm_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
)

func newTestClient(t *testing.T, fake *mmtest.Server, mutate func(*mm.Options)) *mm.Client {
	t.Helper()
	opts := mm.Options{
		BaseURL: fake.URL, AuthMode: "token", Token: fake.Token,
		Timeout: 5 * time.Second, MaxRetries: 0, VerifySSL: true, RetryBaseDelay: time.Millisecond,
	}
	if mutate != nil {
		mutate(&opts)
	}
	c, err := mm.NewClient(opts)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return c
}

func TestBearerAuthAndPaths(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	c := newTestClient(t, fake, nil)
	ctx := context.Background()

	me, err := c.Me(ctx)
	if err != nil || me.Username != "me" {
		t.Fatalf("Me = %+v, err=%v", me, err)
	}
	rec := fake.RequestsCopy()
	if len(rec) != 1 || rec[0].Method != "GET" || rec[0].Path != "/api/v4/users/me" {
		t.Fatalf("recorded requests = %+v", rec)
	}
	if rec[0].Authorization != "Bearer "+fake.Token {
		t.Fatalf("Authorization header = %q", rec[0].Authorization)
	}

	// Channel lookup by team + name.
	ch, err := c.GetChannelByName(ctx, "team-eng", "general")
	if err != nil || ch.ID != "ch-general" {
		t.Fatalf("GetChannelByName = %+v, err=%v", ch, err)
	}
	// Search with team path.
	res, err := c.SearchPosts(ctx, "team-eng", mm.SearchPostsRequest{Terms: "hello", IsOrSearch: false, PerPage: 10})
	if err != nil || len(res.Order) != 1 {
		t.Fatalf("SearchPosts = %+v, err=%v", res, err)
	}
	// Mark read raw array body.
	if err := c.MarkChannelsRead(ctx, "user-me", []string{"ch-general"}); err != nil {
		t.Fatalf("MarkChannelsRead: %v", err)
	}
	// Bookmark sort order sends a raw JSON number.
	bm, err := c.CreateBookmark(ctx, "ch-general", map[string]any{"type": "link", "display_name": "D", "link_url": "https://example.com"})
	if err != nil {
		t.Fatalf("CreateBookmark: %v", err)
	}
	if _, err := c.UpdateBookmarkSortOrder(ctx, "ch-general", bm.ID, 42); err != nil {
		t.Fatalf("UpdateBookmarkSortOrder: %v", err)
	}
	// Upload multipart.
	up, err := c.UploadFile(ctx, "ch-general", "hello.txt", []byte("upload body"))
	if err != nil || len(up.FileInfos) != 1 || up.FileInfos[0].Name != "hello.txt" || up.FileInfos[0].Size != 11 {
		t.Fatalf("UploadFile = %+v, err=%v", up, err)
	}
	// Check the requests/headers/bodies captured by the fake.
	var sawMarkRead, sawSortOrder, sawUpload bool
	for _, r := range fake.RequestsCopy() {
		if r.Authorization != "Bearer "+fake.Token {
			t.Errorf("request %s %s missing bearer auth: %q", r.Method, r.Path, r.Authorization)
		}
		switch {
		case r.Method == "POST" && r.Path == "/api/v4/channels/members/user-me/mark_read":
			var ids []string
			_ = json.Unmarshal(r.Body, &ids)
			if len(ids) == 1 && ids[0] == "ch-general" {
				sawMarkRead = true
			}
		case r.Method == "POST" && strings.HasSuffix(r.Path, "/sort_order"):
			if strings.TrimSpace(string(r.Body)) != "42" {
				t.Errorf("sort_order body = %q, want raw JSON number 42", r.Body)
			}
			sawSortOrder = true
		case r.Method == "POST" && r.Path == "/api/v4/files":
			if !strings.HasPrefix(r.ContentType, "multipart/form-data; boundary=") || !strings.Contains(r.Query, "channel_id=ch-general") || !strings.Contains(string(r.Body), "upload body") {
				t.Errorf("upload request malformed: ct=%q query=%q", r.ContentType, r.Query)
			}
			sawUpload = true
		}
	}
	if !sawMarkRead || !sawSortOrder || !sawUpload {
		t.Errorf("missing captured requests: mark_read=%v sort_order=%v upload=%v", sawMarkRead, sawSortOrder, sawUpload)
	}
}

func TestAPIErrorVerbatim(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	c := newTestClient(t, fake, nil)
	_, err := c.GetChannel(context.Background(), "missing-channel")
	if err == nil {
		t.Fatal("expected error for missing channel")
	}
	ae, ok := err.(*mm.APIError)
	if !ok {
		t.Fatalf("error type = %T, want *mm.APIError", err)
	}
	if ae.StatusCode != 404 || ae.Message != "Channel not found" || mm.StatusCode(err) != 404 || !mm.IsNotFound(err) {
		t.Fatalf("APIError = %+v", ae)
	}
	if !strings.Contains(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), "Channel not found") {
		t.Fatalf("APIError text = %q", err.Error())
	}
}

func TestCookieAuthAndCSRF(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	ctx := context.Background()

	c := newTestClient(t, fake, func(o *mm.Options) {
		o.AuthMode = "cookie"
		o.Token = ""
		o.Cookie = fake.Cookie
		o.CSRF = fake.CSRF
	})
	if _, err := c.Me(ctx); err != nil {
		t.Fatalf("cookie Me: %v", err)
	}
	// GET must send MMAUTHTOKEN and MMCSRF cookies but no X-CSRF-Token header.
	fake.ClearRequests()
	if _, err := c.Me(ctx); err != nil {
		t.Fatalf("cookie Me second: %v", err)
	}
	rec := fake.RequestsCopy()
	if len(rec) != 1 || !strings.Contains(rec[0].Cookie, "MMAUTHTOKEN="+fake.Cookie) || rec[0].CSRFToken != "" || rec[0].Authorization != "" {
		t.Fatalf("cookie GET request = %+v", rec)
	}
	// Mutating request sends Cookie + X-CSRF-Token.
	fake.ClearRequests()
	post, err := c.CreatePost(ctx, mm.CreatePostRequest{ChannelID: "ch-general", Message: "cookie post"})
	if err != nil || post.Message != "cookie post" {
		t.Fatalf("cookie CreatePost = %+v, err=%v", post, err)
	}
	rec = fake.RequestsCopy()
	if len(rec) != 1 || rec[0].CSRFToken != fake.CSRF || !strings.Contains(rec[0].Cookie, "MMCSRF="+fake.CSRF) || rec[0].Authorization != "" {
		t.Fatalf("cookie POST request = %+v", rec)
	}
	// Logout also sends CSRF and succeeds against the fake.
	if err := c.Logout(ctx); err != nil {
		t.Fatalf("cookie Logout: %v", err)
	}

	// Without CSRF, mutating requests are refused locally before hitting the network.
	noCSRF := newTestClient(t, fake, func(o *mm.Options) {
		o.AuthMode = "cookie"
		o.Token = ""
		o.Cookie = fake.Cookie
		o.CSRF = ""
	})
	fake.ClearRequests()
	if _, err := noCSRF.CreatePost(ctx, mm.CreatePostRequest{ChannelID: "ch-general", Message: "nope"}); err == nil || !strings.Contains(err.Error(), "requires a CSRF token") {
		t.Fatalf("cookie write without CSRF error = %v", err)
	}
	if len(fake.RequestsCopy()) != 0 {
		t.Fatalf("cookie write without CSRF still sent a request")
	}
}

func TestPasswordLazyLoginAndLogout(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	fake.MFAToken = "654321"
	ctx := context.Background()
	c := newTestClient(t, fake, func(o *mm.Options) {
		o.AuthMode = "password"
		o.Token = ""
		o.Username = fake.LoginID
		o.Password = fake.Password
		o.MFAToken = fake.MFAToken
	})
	if _, err := c.Me(ctx); err != nil {
		t.Fatalf("lazy login Me: %v", err)
	}
	if c.SessionToken() == "" || !strings.HasPrefix(c.SessionToken(), "session-token-") {
		t.Fatalf("session token not captured from Token header: %q", c.SessionToken())
	}
	var loginReq *mmtest.RecordedRequest
	for _, r := range fake.RequestsCopy() {
		if r.Method == "POST" && r.Path == "/api/v4/users/login" {
			cp := r
			loginReq = &cp
		}
	}
	if loginReq == nil {
		t.Fatal("no login request recorded")
	}
	var body map[string]string
	_ = json.Unmarshal(loginReq.Body, &body)
	if body["login_id"] != fake.LoginID || body["password"] != fake.Password || body["token"] != fake.MFAToken {
		t.Fatalf("login body = %v", body)
	}
	if loginReq.Authorization != "" {
		t.Fatalf("login request should not send Authorization header: %q", loginReq.Authorization)
	}
	if err := c.Logout(ctx); err != nil {
		t.Fatalf("password Logout: %v", err)
	}
	// After logout the fake invalidated the session; a new Me must transparently log in again.
	if _, err := c.Me(ctx); err != nil {
		t.Fatalf("Me after logout: %v", err)
	}

	// Wrong password surfaces the API error verbatim.
	bad := newTestClient(t, fake, func(o *mm.Options) {
		o.AuthMode = "password"
		o.Token = ""
		o.Username = fake.LoginID
		o.Password = "wrong-password"
	})
	_, err := bad.Login(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "Enter a valid email or username and/or password.") {
		t.Fatalf("bad login error = %v", err)
	}
	if mm.StatusCode(err) != 401 {
		t.Fatalf("bad login status = %d", mm.StatusCode(err))
	}
	// Token mode cannot logout.
	tokClient := newTestClient(t, fake, nil)
	if err := tokClient.Logout(ctx); err == nil || !strings.Contains(err.Error(), "cannot be logged out") {
		t.Fatalf("token Logout error = %v", err)
	}
}

func TestPasswordLogin401RefreshSingleFlight(t *testing.T) {
	var loginCalls atomic.Int32
	var mu sync.Mutex
	var loginBodies []map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/users/login":
			loginCalls.Add(1)
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			loginBodies = append(loginBodies, body)
			mu.Unlock()
			time.Sleep(25 * time.Millisecond)
			w.Header().Set("Token", "fresh-token")
			_ = json.NewEncoder(w).Encode(mm.User{ID: "u1", Username: "alice"})
		case "/api/v4/users/me":
			if r.Header.Get("Authorization") == "Bearer fresh-token" {
				_ = json.NewEncoder(w).Encode(mm.User{ID: "u1", Username: "alice"})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"id":"api.context.session_expired.app_error","message":"Invalid or expired session, please login again.","status_code":401}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := mm.NewClient(mm.Options{
		BaseURL: srv.URL, AuthMode: "password", Token: "stale-token",
		Username: "alice", Password: "secret", MFAToken: "999999",
		Timeout: 5 * time.Second, MaxRetries: 0, RetryBaseDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			me, err := c.Me(context.Background())
			if err == nil && me.Username != "alice" {
				err = io.ErrUnexpectedEOF
			}
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Me failed: %v", err)
		}
	}
	if got := loginCalls.Load(); got != 1 {
		t.Fatalf("login calls after concurrent 401s = %d, want 1 (single-flight refresh)", got)
	}
	if c.SessionToken() != "fresh-token" {
		t.Fatalf("session token = %q", c.SessionToken())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(loginBodies) != 1 || loginBodies[0]["login_id"] != "alice" || loginBodies[0]["password"] != "secret" || loginBodies[0]["token"] != "999999" {
		t.Fatalf("login body = %+v", loginBodies)
	}

	// A second 401 after the token has become stale again triggers another single refresh.
	// (Fresh login returns the same fresh-token here, which the server still accepts.)
	if _, err := c.Me(context.Background()); err != nil {
		t.Fatalf("Me after refresh: %v", err)
	}
}

func TestRetriesOn429And5xx(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	ctx := context.Background()

	// 429 with Retry-After: 0 then success.
	c := newTestClient(t, fake, func(o *mm.Options) { o.MaxRetries = 2 })
	fake.SetFailure("GET", "/api/v4/users/me", mmtest.Failure{Status: 429, RetryAfter: "0", Remaining: 1})
	if _, err := c.Me(ctx); err != nil {
		t.Fatalf("Me should succeed after 429 retry: %v", err)
	}
	if got := countPath(fake, "GET", "/api/v4/users/me"); got != 2 {
		t.Fatalf("GET /users/me attempts = %d, want 2", got)
	}

	// 500 twice with MaxRetries=1 fails after 2 attempts with the API error verbatim.
	fake2 := mmtest.New()
	defer fake2.Close()
	limited := newTestClient(t, fake2, func(o *mm.Options) { o.MaxRetries = 1 })
	fake2.SetFailure("GET", "/api/v4/users/me", mmtest.Failure{Status: 500, Message: "boom failure", Remaining: 2})
	_, err := limited.Me(ctx)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") || !strings.Contains(err.Error(), "boom failure") {
		t.Fatalf("Me 500 error = %v", err)
	}
	if got := countPath(fake2, "GET", "/api/v4/users/me"); got != 2 {
		t.Fatalf("500 attempts with MaxRetries=1 = %d, want 2", got)
	}

	// Two 500s then success with MaxRetries=2.
	fake3 := mmtest.New()
	defer fake3.Close()
	patient := newTestClient(t, fake3, func(o *mm.Options) { o.MaxRetries = 2 })
	fake3.SetFailure("GET", "/api/v4/users/me", mmtest.Failure{Status: 500, Message: "temporary", Remaining: 2})
	if _, err := patient.Me(ctx); err != nil {
		t.Fatalf("Me should succeed on third attempt: %v", err)
	}
	if got := countPath(fake3, "GET", "/api/v4/users/me"); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func countPath(fake *mmtest.Server, method, path string) int {
	n := 0
	for _, r := range fake.RequestsCopy() {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

func TestNetworkErrorRetries(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepts atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			_ = conn.Close()
		}
	}()
	c, err := mm.NewClient(mm.Options{
		BaseURL: "http://" + ln.Addr().String(), AuthMode: "token", Token: "t",
		Timeout: 2 * time.Second, MaxRetries: 2, RetryBaseDelay: time.Millisecond, VerifySSL: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Me(context.Background())
	if err == nil {
		t.Fatal("expected network error")
	}
	// Give the accept loop a moment to observe all connections.
	deadline := time.Now().Add(time.Second)
	for accepts.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := accepts.Load(); got != 3 {
		t.Fatalf("network attempts = %d, want 3 (1 + 2 retries)", got)
	}
	// Context cancellation stops retries promptly.
	ln2, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln2.Close()
	go func() {
		for {
			conn, err := ln2.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	slow, _ := mm.NewClient(mm.Options{BaseURL: "http://" + ln2.Addr().String(), AuthMode: "token", Token: "t", Timeout: 2 * time.Second, MaxRetries: 5, RetryBaseDelay: 500 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := slow.Me(ctx); err == nil {
		t.Fatal("expected context error")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("cancelled retry took too long: %v", time.Since(start))
	}
}

func TestTLSVerificationAndExtraCA(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mm.User{ID: "u1", Username: "alice"})
	}))
	defer srv.Close()

	// VerifySSL=false works.
	insecure, err := mm.NewClient(mm.Options{BaseURL: srv.URL, AuthMode: "token", Token: "t", VerifySSL: false, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := insecure.Me(context.Background()); err != nil {
		t.Fatalf("VerifySSL=false Me: %v", err)
	}
	// Default verification rejects the httptest certificate.
	strict, err := mm.NewClient(mm.Options{BaseURL: srv.URL, AuthMode: "token", Token: "t", VerifySSL: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := strict.Me(context.Background()); err == nil {
		t.Fatal("VerifySSL=true should reject untrusted test certificate")
	}
	// Extra CA cert makes verification succeed.
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	pemData := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caFile, pemData, 0o600); err != nil {
		t.Fatal(err)
	}
	withCA, err := mm.NewClient(mm.Options{BaseURL: srv.URL, AuthMode: "token", Token: "t", VerifySSL: true, ExtraCACerts: caFile, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewClient with CA: %v", err)
	}
	if _, err := withCA.Me(context.Background()); err != nil {
		t.Fatalf("Me with ExtraCACerts: %v", err)
	}
	// Invalid/missing CA files are rejected at construction.
	if _, err := mm.NewClient(mm.Options{BaseURL: srv.URL, AuthMode: "token", Token: "t", VerifySSL: true, ExtraCACerts: filepath.Join(t.TempDir(), "missing.pem")}); err == nil {
		t.Fatal("missing ExtraCACerts should fail")
	}
	badCA := filepath.Join(t.TempDir(), "bad.pem")
	_ = os.WriteFile(badCA, []byte("not a certificate"), 0o600)
	if _, err := mm.NewClient(mm.Options{BaseURL: srv.URL, AuthMode: "token", Token: "t", VerifySSL: true, ExtraCACerts: badCA}); err == nil || !strings.Contains(err.Error(), "no valid PEM") {
		t.Fatalf("invalid ExtraCACerts error = %v", err)
	}
}

func TestMetadataCacheTTL(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := newTestClient(t, fake, func(o *mm.Options) {
		o.CacheTTL = time.Hour
		o.Now = func() time.Time { return now }
	})
	if _, err := c.GetTeam(ctx, "team-eng"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetTeam(ctx, "team-eng"); err != nil {
		t.Fatal(err)
	}
	if got := countPath(fake, "GET", "/api/v4/teams/team-eng"); got != 1 {
		t.Fatalf("cached team lookups = %d requests, want 1", got)
	}
	// Name lookup gets cached back into the ID key.
	if _, err := c.GetTeamByName(ctx, "eng"); err != nil {
		t.Fatal(err)
	}
	if got := countPath(fake, "GET", "/api/v4/teams/team-eng"); got != 1 {
		t.Fatalf("team name lookup should populate ID cache, ID requests = %d", got)
	}
	now = now.Add(61 * time.Minute)
	if _, err := c.GetTeam(ctx, "team-eng"); err != nil {
		t.Fatal(err)
	}
	if got := countPath(fake, "GET", "/api/v4/teams/team-eng"); got != 2 {
		t.Fatalf("after TTL team requests = %d, want 2", got)
	}

	// Channel cache is cleared by post creation (metadata freshness).
	if _, err := c.GetChannel(ctx, "ch-general"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetChannel(ctx, "ch-general"); err != nil {
		t.Fatal(err)
	}
	if got := countPath(fake, "GET", "/api/v4/channels/ch-general"); got != 1 {
		t.Fatalf("cached channel lookups = %d, want 1", got)
	}
	if _, err := c.CreatePost(ctx, mm.CreatePostRequest{ChannelID: "ch-general", Message: "cache bust"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetChannel(ctx, "ch-general"); err != nil {
		t.Fatal(err)
	}
	if got := countPath(fake, "GET", "/api/v4/channels/ch-general"); got != 2 {
		t.Fatalf("channel lookups after post = %d, want 2 (cache cleared)", got)
	}

	// TTL 0 disables caching.
	fake.ClearRequests()
	uncached := newTestClient(t, fake, func(o *mm.Options) { o.CacheTTL = 0 })
	for i := 0; i < 3; i++ {
		if _, err := uncached.GetUser(ctx, "user-alex"); err != nil {
			t.Fatal(err)
		}
	}
	if got := countPath(fake, "GET", "/api/v4/users/user-alex"); got != 3 {
		t.Fatalf("TTL=0 user lookups = %d requests, want 3", got)
	}
}

func TestClientOptionsValidation(t *testing.T) {
	cases := []mm.Options{
		{BaseURL: "http://x"},
		{BaseURL: "http://x", AuthMode: "token"},
		{BaseURL: "http://x", AuthMode: "password", Username: "u"},
		{BaseURL: "http://x", AuthMode: "cookie"},
		{BaseURL: "http://x", AuthMode: "bogus", Token: "t"},
	}
	for _, o := range cases {
		if _, err := mm.NewClient(o); err == nil {
			t.Errorf("NewClient(%+v) should fail", o)
		}
	}
}

func TestCachedEntitiesAreNotAliasedByReturnedSlices(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	ctx := context.Background()
	c := newTestClient(t, fake, func(o *mm.Options) { o.CacheTTL = time.Hour })
	teams, err := c.GetMyTeams(ctx)
	if err != nil || len(teams) != 2 {
		t.Fatalf("GetMyTeams = %v, err=%v", teams, err)
	}
	// Reorder the returned slice in place (like list_teams sorting does).
	teams[0], teams[1] = teams[1], teams[0]
	got, err := c.GetTeam(ctx, "team-eng")
	if err != nil || got.ID != "team-eng" || got.Name != "eng" {
		t.Fatalf("cached team corrupted by caller slice mutation: %+v, err=%v", got, err)
	}
	channels, err := c.GetMyChannels(ctx)
	if err != nil || len(channels) == 0 {
		t.Fatalf("GetMyChannels = %v, err=%v", channels, err)
	}
	first := channels[0]
	channels[0].Name = "mutated-by-caller"
	cached, err := c.GetChannel(ctx, first.ID)
	if err != nil || cached.Name != first.Name {
		t.Fatalf("cached channel corrupted by caller slice mutation: cached=%+v want name %q", cached, first.Name)
	}
}
