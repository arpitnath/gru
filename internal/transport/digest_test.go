package transport

import "testing"

func TestDigestMatchesTheRFCExample(t *testing.T) {
	challenge := `Digest realm="testrealm@host.com", qop="auth,auth-int", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", opaque="5ccc069c403ebaf9f0171e9517f40e41"`
	got, ok := digest(challenge, "GET", "/dir/index.html", "Mufasa", "Circle Of Life", "0a4f113b")
	want := `Digest username="Mufasa", realm="testrealm@host.com", nonce="dcd98b7102dd2f0e8b11d0f600bfb0c093", uri="/dir/index.html", response="6629fae49393a05397450978507c4ef1", qop=auth, nc=00000001, cnonce="0a4f113b", opaque="5ccc069c403ebaf9f0171e9517f40e41"`
	if !ok || got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if _, ok := digest(`Basic realm="x"`, "GET", "/", "u", "p", "c"); ok {
		t.Fatal("a Basic challenge was answered as digest")
	}
	if _, ok := digest(`Digest realm="x", nonce="n", algorithm=SHA-512-256`, "GET", "/", "u", "p", "c"); ok {
		t.Fatal("an algorithm gru does not have was answered anyway")
	}
}
