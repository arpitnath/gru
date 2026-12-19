package gate

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func policyFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "policy.yml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newGate(t *testing.T, policy string) *Gate {
	t.Helper()
	path := filepath.Join(t.TempDir(), "absent.yml")
	if policy != "" {
		path = policyFile(t, policy)
	}
	return New(path, NewVault())
}

func TestNoPolicyFileMeansOnlyTheAlwaysOnRules(t *testing.T) {
	g := newGate(t, "")
	if d := g.Check(Request{Method: "DELETE", URL: "https://api.example.com/x", Environment: "prod"}); !d.Allowed {
		t.Fatalf("blocked with no policy: %+v", d)
	}
}

func TestBrokenPolicyBlocksEverything(t *testing.T) {
	for name, content := range map[string]string{"not yaml": "environments: [unclosed", "unknown setting": "enviroments:\n  prod:\n    methods: [GET]\n"} {
		g := New(policyFile(t, content), NewVault())
		d := g.Check(Request{Method: "GET", URL: "https://api.example.com/x"})
		if d.Allowed || !strings.Contains(d.Rule, "policy file") {
			t.Errorf("%s: decision = %+v, want blocked naming the policy file", name, d)
		}
	}
}

func TestProtectedEnvironmentAllowsOnlyReads(t *testing.T) {
	g := newGate(t, "environments:\n  prod:\n    methods: [GET, HEAD]\n")
	for method, want := range map[string]bool{"GET": true, "HEAD": true, "POST": false, "DELETE": false} {
		if d := g.Check(Request{Method: method, URL: "https://api.example.com/x", Environment: "prod"}); d.Allowed != want {
			t.Errorf("%s on prod: allowed = %v, want %v (%s)", method, d.Allowed, want, d.Rule)
		}
	}
	if d := g.Check(Request{Method: "DELETE", URL: "https://api.example.com/x", Environment: "staging"}); !d.Allowed {
		t.Errorf("DELETE on an unprotected environment was blocked: %s", d.Rule)
	}
}

func TestHostAllowAndDeny(t *testing.T) {
	g := newGate(t, "hosts:\n  allow: [api.example.com, \"*.internal.test\", \"127.0.0.1\"]\n  deny: [bad.internal.test]\n")
	for url, want := range map[string]bool{
		"https://api.example.com/x": true, "https://a.internal.test/x": true, "http://127.0.0.1:8080/x": true,
		"https://bad.internal.test/x": false, "https://other.example.com/x": false, "https://example.com.evil.test/x": false,
	} {
		if d := g.Check(Request{Method: "GET", URL: url}); d.Allowed != want {
			t.Errorf("%s: allowed = %v, want %v (%s)", url, d.Allowed, want, d.Rule)
		}
	}
}

func TestSecretOnlyToItsHost(t *testing.T) {
	g := newGate(t, "secrets:\n  partner_key:\n    hosts: [partner.example.com]\n")
	cases := []struct {
		name    string
		request Request
		want    bool
	}{
		{"to the request's own host", Request{URL: "https://api.example.com/x", Home: "api.example.com", Secrets: []string{"api_key"}}, true},
		{"to another host", Request{URL: "https://evil.example.net/x", Home: "api.example.com", Secrets: []string{"api_key"}}, false},
		{"from an ad hoc request", Request{URL: "https://api.example.com/x", Home: "", Secrets: []string{"api_key"}}, false},
		{"to a host the policy binds it to", Request{URL: "https://partner.example.com/x", Home: "api.example.com", Secrets: []string{"partner_key"}}, true},
		{"no secret, any host", Request{URL: "https://anywhere.example.org/x", Home: ""}, true},
	}
	for _, c := range cases {
		c.request.Method = "GET"
		d := g.Check(c.request)
		if d.Allowed != c.want {
			t.Errorf("%s: allowed = %v, want %v (%s)", c.name, d.Allowed, c.want, d.Rule)
		}
		if !d.Allowed && (!strings.Contains(d.Rule, c.request.Secrets[0]) || d.Fix == "") {
			t.Errorf("%s: a block should name the secret and say what to change: %+v", c.name, d)
		}
	}
}

func TestCeiling(t *testing.T) {
	g := newGate(t, "ceiling: 3\n")
	for i := 1; i <= 3; i++ {
		if d := g.Check(Request{Method: "GET", URL: "https://api.example.com/x"}); !d.Allowed {
			t.Fatalf("request %d was blocked: %s", i, d.Rule)
		}
	}
	if d := g.Check(Request{Method: "GET", URL: "https://api.example.com/x"}); d.Allowed || !strings.Contains(d.Rule, "3") {
		t.Fatalf("request 4 = %+v, want blocked naming the ceiling of 3", d)
	}
}

func TestDefaultCeilingIsTwoHundred(t *testing.T) {
	g := newGate(t, "")
	for range 200 {
		g.Check(Request{Method: "GET", URL: "https://api.example.com/x"})
	}
	if d := g.Check(Request{Method: "GET", URL: "https://api.example.com/x"}); d.Allowed {
		t.Fatal("request 201 was allowed")
	}
}

func TestAddressesBlockedAtConnectionTime(t *testing.T) {
	for address, blocked := range map[string]bool{
		"169.254.169.254:80": true, "169.254.10.1:443": true, "[fe80::1]:80": true, "[fd00:ec2::254]:80": true,
		"127.0.0.1:8080": false, "[::1]:8080": false, "93.184.216.34:443": false, "10.0.0.5:80": false,
	} {
		err := checkAddress(address)
		if (err != nil) != blocked {
			t.Errorf("%s: err = %v, want blocked = %v", address, err, blocked)
		}
	}
}

func TestANameThatResolvesToABlockedAddressCannotConnect(t *testing.T) {
	g := newGate(t, "")
	dialer := &net.Dialer{Control: g.Control}
	if conn, err := dialer.Dial("tcp", "169.254.169.254:80"); err == nil {
		conn.Close()
		t.Fatal("connected to the metadata address")
	} else if !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("error does not say it was blocked: %v", err)
	}
}

func TestVaultSourcesInOrderAndUpperCaseNames(t *testing.T) {
	t.Setenv("FROM_ENV", "env-value")
	t.Setenv("BOTH", "env-wins")
	dotenv := filepath.Join(t.TempDir(), ".env")
	os.WriteFile(dotenv, []byte("# comment\nFROM_FILE=file-value\nBOTH=file-loses\nQUOTED=\"with spaces\"\n\nEMPTY=\n"), 0o600)
	v := NewVault(Environment{}, LoadDotEnv(dotenv))
	for name, want := range map[string]string{"FROM_ENV": "env-value", "from_env": "env-value", "FROM_FILE": "file-value", "from_file": "file-value", "BOTH": "env-wins", "QUOTED": "with spaces"} {
		if got, ok := v.Value(name); !ok || got != want {
			t.Errorf("%s = %q, %v; want %q", name, got, ok, want)
		}
	}
	if _, ok := v.Value("nowhere"); ok {
		t.Error("found a secret that is in no source")
	}
}

func TestMaskReplacesEverySecretTheVaultHasGivenOut(t *testing.T) {
	t.Setenv("API_KEY", "s3cr3t-value")
	v := NewVault(Environment{})
	v.Value("api_key")
	v.Remember("another-secret")
	v.Remember("")
	got := v.Mask(`{"echo":"s3cr3t-value","also":"another-secret","fine":"visible"}`)
	if got != `{"echo":"***","also":"***","fine":"visible"}` {
		t.Fatalf("masked = %s", got)
	}
}

func TestHandles(t *testing.T) {
	text := "Bearer " + Handle("api_key") + " and " + Handle("other.name")
	names := Handles(text)
	if len(names) != 2 || names[0] != "api_key" || names[1] != "other.name" {
		t.Fatalf("handles found = %v", names)
	}
	if Handles("no handles here")[:] != nil && len(Handles("no handles here")) != 0 {
		t.Fatal("found a handle in plain text")
	}
}
