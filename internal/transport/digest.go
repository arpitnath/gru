package transport

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/arpitnath/gru/internal/model"
)

var challengeField = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^,\s]+))`)

// digest answers a WWW-Authenticate challenge (RFC 7616, with or without qop=auth).
func digest(challenge, method, uri, username, password, cnonce string) (string, bool) {
	at := strings.Index(strings.ToLower(challenge), "digest ")
	if at < 0 {
		return "", false
	}
	c := map[string]string{}
	for _, m := range challengeField.FindAllStringSubmatch(challenge[at+len("digest "):], -1) {
		c[strings.ToLower(m[1])] = m[2] + m[3]
	}
	var newHash func() hash.Hash
	switch strings.TrimSuffix(strings.ToUpper(c["algorithm"]), "-SESS") {
	case "", "MD5":
		newHash = md5.New
	case "SHA-256":
		newHash = sha256.New
	default:
		return "", false
	}
	sum := func(text string) string {
		h := newHash()
		h.Write([]byte(text))
		return hex.EncodeToString(h.Sum(nil))
	}
	ha1 := sum(username + ":" + c["realm"] + ":" + password)
	if strings.HasSuffix(strings.ToUpper(c["algorithm"]), "-SESS") {
		ha1 = sum(ha1 + ":" + c["nonce"] + ":" + cnonce)
	}
	ha2 := sum(method + ":" + uri)
	qop := slices.ContainsFunc(strings.Split(c["qop"], ","), func(q string) bool { return strings.TrimSpace(q) == "auth" })

	answer := fmt.Sprintf(`Digest username="%s", realm="%s", nonce="%s", uri="%s"`, username, c["realm"], c["nonce"], uri)
	if c["algorithm"] != "" {
		answer += ", algorithm=" + c["algorithm"]
	}
	if qop {
		const count = "00000001"
		answer += fmt.Sprintf(`, response="%s", qop=auth, nc=%s, cnonce="%s"`, sum(ha1+":"+c["nonce"]+":"+count+":"+cnonce+":auth:"+ha2), count, cnonce)
	} else {
		answer += fmt.Sprintf(`, response="%s"`, sum(ha1+":"+c["nonce"]+":"+ha2))
	}
	if c["opaque"] != "" {
		answer += fmt.Sprintf(`, opaque="%s"`, c["opaque"])
	}
	return answer, true
}

// Answer returns the request to send again when the reply is a digest challenge for a request with digest auth.
func Answer(req *http.Request, reply Reply, auth model.Auth) (*http.Request, bool) {
	if auth.Type != "digest" || reply.Status != http.StatusUnauthorized {
		return nil, false
	}
	challenge := ""
	for _, h := range reply.Headers {
		if h.Name == "www-authenticate" {
			challenge = h.Value
		}
	}
	nonce := make([]byte, 8)
	rand.Read(nonce)
	header, ok := digest(challenge, req.Method, req.URL.RequestURI(), auth.Username, auth.Password, hex.EncodeToString(nonce))
	if !ok {
		return nil, false
	}
	again := req.Clone(req.Context())
	if req.GetBody != nil {
		again.Body, _ = req.GetBody()
	}
	again.Header.Set("Authorization", header)
	return again, true
}
