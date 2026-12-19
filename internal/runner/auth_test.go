package runner

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

const accessToken = "tok-abc-1234567890"

func oauth(tokenURL, flow string) string {
	return "  auth:\n    type: oauth2\n    flow: " + flow + "\n    accessTokenUrl: \"" + tokenURL + "\"\n    credentials:\n      clientId: app\n      clientSecret: \"{{api_key}}\"\n      placement: body\n    scope: read\n    tokenConfig:\n      placement:\n        header: Bearer\n"
}

// tokenServer answers the token request when the client secret is right, and the API when the token is.
func tokenServer(fetched *atomic.Int32, expiresIn int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/token" && r.PostFormValue("grant_type") == "client_credentials" && r.PostFormValue("client_id") == "app" && r.PostFormValue("client_secret") == secretValue && r.PostFormValue("scope") == "read":
			fetched.Add(1)
			fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":%d}`, accessToken, expiresIn)
		case r.URL.Path == "/token" || r.Header.Get("Authorization") != "Bearer "+accessToken:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			fmt.Fprint(w, `{"ok":true}`)
		}
	}
}

func TestOAuth2ClientCredentials(t *testing.T) {
	var fetched atomic.Int32
	g := guardedSetup(t, "", map[string]string{"a.yml": request("GET", "/a", oauth("{{host}}/token", "client_credentials"))}, tokenServer(&fetched, 3600))
	first, second := g.runner.Run("a"), g.runner.Run("a")
	if first.Exchange.Response.Status != 200 || second.Exchange.Response.Status != 200 {
		t.Fatalf("statuses %d and %d, problem %v", first.Exchange.Response.Status, second.Exchange.Response.Status, first.Exchange.Problem)
	}
	if fetched.Load() != 1 {
		t.Fatalf("two requests fetched the token %d times", fetched.Load())
	}
	token, err := g.journal.Exchange(1)
	if err != nil || token.Path != "oauth2 token" || token.Response.Status != 200 {
		t.Fatalf("the token request was not recorded first: %+v, %v", token, err)
	}
	filepath.WalkDir(filepath.Join(g.root, ".gru", "journal"), func(p string, d os.DirEntry, err error) error {
		if raw, _ := os.ReadFile(p); strings.Contains(string(raw), accessToken) || strings.Contains(string(raw), secretValue) {
			t.Errorf("%s holds the token or the client secret", filepath.Base(p))
		}
		return nil
	})
	if shown := g.runner.Mask("Bearer " + accessToken); strings.Contains(shown, accessToken) {
		t.Fatalf("the token is not hidden in output: %q", shown)
	}
}

func TestOAuth2TokenIsKeptBetweenCallsUntilItExpires(t *testing.T) {
	for _, c := range []struct{ expiresIn, fetches int }{{3600, 1}, {0, 2}} {
		var fetched atomic.Int32
		g := guardedSetup(t, "", map[string]string{"a.yml": request("GET", "/a", oauth("{{host}}/token", "client_credentials"))}, tokenServer(&fetched, c.expiresIn))
		g.runner.Run("a")
		if err := g.runner.Close(); err != nil {
			t.Fatal(err)
		}
		if res := g.again(t, Options{}).Run("a"); res.Exchange.Response.Status != 200 {
			t.Fatalf("second call: %+v", res.Exchange)
		}
		if int(fetched.Load()) != c.fetches {
			t.Errorf("expires_in %d: the token was fetched %d times over two calls, want %d", c.expiresIn, fetched.Load(), c.fetches)
		}
	}
}

func TestOAuth2ClientSecretGoesOnlyToTheTokenHostInTheFiles(t *testing.T) {
	var fetched atomic.Int32
	g := guardedSetup(t, "", map[string]string{"a.yml": request("GET", "/a", oauth("{{token_url}}", "client_credentials"))}, tokenServer(&fetched, 3600))
	res := g.again(t, Options{Variables: map[string]any{"token_url": g.other.URL + "/token"}}).Run("a")
	if res.Exchange.State != model.Blocked || g.otherHits.Load() != 0 || g.hits.Load() != 0 {
		t.Fatalf("state %q, other host hit %d times, own host %d times, problem %v", res.Exchange.State, g.otherHits.Load(), g.hits.Load(), res.Exchange.Problem)
	}
}

func TestOAuth2TokenGoesOnlyToTheRequestsOwnHost(t *testing.T) {
	var fetched atomic.Int32
	file := "info:\n  name: r\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{target}}/a\"\n" + oauth("{{host}}/token", "client_credentials")
	g := guardedSetup(t, "", map[string]string{"a.yml": file}, tokenServer(&fetched, 3600))
	res := g.again(t, Options{Variables: map[string]any{"target": g.other.URL}}).Run("a")
	if res.Exchange.State != model.Blocked || g.otherHits.Load() != 0 || fetched.Load() != 0 {
		t.Fatalf("state %q, other host hit %d times, token fetched %d times", res.Exchange.State, g.otherHits.Load(), fetched.Load())
	}
}

func TestOtherOAuth2FlowsAreRefusedByName(t *testing.T) {
	var fetched atomic.Int32
	g := guardedSetup(t, "", map[string]string{"a.yml": request("GET", "/a", oauth("{{host}}/token", "authorization_code"))}, tokenServer(&fetched, 3600))
	res := g.runner.Run("a")
	if p := res.Exchange.Problem; p == nil || p.Class != model.Refused || !strings.Contains(p.Message, "authorization_code") || g.hits.Load() != 0 {
		t.Fatalf("problem %v, requests made %d", res.Exchange.Problem, g.hits.Load())
	}
}

func TestFailedTokenRequestSaysWhatTheServerAnswered(t *testing.T) {
	f := setup(t, map[string]string{"a.yml": request("GET", "/a", oauth("{{host}}/token", "client_credentials"))}, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_client"}`)
	})
	res := f.runner.Run("a")
	if p := res.Exchange.Problem; p == nil || !strings.Contains(p.Message, "400") || !strings.Contains(p.Message, "invalid_client") || f.hits.Load() != 1 {
		t.Fatalf("problem %v, requests made %d", res.Exchange.Problem, f.hits.Load())
	}
}

func TestDigestAuthAnswersTheChallenge(t *testing.T) {
	sum := func(s string) string { h := md5.Sum([]byte(s)); return hex.EncodeToString(h[:]) }
	field := func(header, name string) string {
		m := regexp.MustCompile(name + `="?([^",]+)"?`).FindStringSubmatch(header)
		if m == nil {
			return ""
		}
		return m[1]
	}
	digestAuth := "  auth:\n    type: digest\n    username: user\n    password: pass-word\n"
	f := setup(t, map[string]string{"a.yml": request("POST", "/a?x=1", digestAuth+"  body:\n    type: json\n    data: '{\"n\":1}'\n")}, func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("Authorization")
		want := sum(sum("user:realm-1:pass-word") + ":nonce-1:" + field(got, "nc") + ":" + field(got, "cnonce") + ":auth:" + sum("POST:/a?x=1"))
		body := make([]byte, 7)
		r.Body.Read(body)
		if got == "" || field(got, "response") != want || string(body) != `{"n":1}` {
			w.Header().Set("WWW-Authenticate", `Digest realm="realm-1", nonce="nonce-1", qop="auth", algorithm=MD5`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		ok(w, r)
	})
	res := f.runner.Run("a")
	if res.Exchange.Response.Status != 200 || f.hits.Load() != 2 || f.journal.LastID() != 1 {
		t.Fatalf("status %d after %d requests, %d exchanges recorded, problem %v", res.Exchange.Response.Status, f.hits.Load(), f.journal.LastID(), res.Exchange.Problem)
	}
}
