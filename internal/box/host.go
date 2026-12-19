package box

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"time"
)

const mostRandomBytes = 1 << 16

// sleep waits real time, never past the engine's deadline.
func (e *Engine) sleep(args []json.RawMessage) (any, error) {
	var ms float64
	if len(args) > 0 {
		json.Unmarshal(args[0], &ms)
	}
	wait := time.Duration(ms) * time.Millisecond
	if left := time.Until(e.deadline); wait > left {
		time.Sleep(max(left, 0))
		return nil, ErrTimeLimit
	}
	time.Sleep(wait)
	return nil, nil
}

func random(args []json.RawMessage) (any, error) {
	var n int
	if len(args) > 0 {
		json.Unmarshal(args[0], &n)
	}
	if n < 0 || n > mostRandomBytes {
		return nil, errors.New("too many random bytes asked for at once")
	}
	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	out := make([]int, n)
	for i, b := range raw {
		out[i] = int(b)
	}
	return out, nil
}

// parseURL answers JavaScript's URL class, which QuickJS does not have.
func parseURL(args []json.RawMessage) (any, error) {
	var input, base string
	if len(args) > 0 {
		json.Unmarshal(args[0], &input)
	}
	if len(args) > 1 {
		json.Unmarshal(args[1], &base)
	}
	u, err := url.Parse(input)
	if err == nil && base != "" {
		var b *url.URL
		if b, err = url.Parse(base); err == nil {
			u = b.ResolveReference(u)
		}
	}
	if err != nil || u.Scheme == "" {
		return nil, errors.New("invalid URL")
	}
	search := ""
	if u.RawQuery != "" {
		search = "?" + u.RawQuery
	}
	hash := ""
	if u.Fragment != "" {
		hash = "#" + u.EscapedFragment()
	}
	password, _ := u.User.Password()
	return map[string]string{
		"href": u.String(), "protocol": u.Scheme + ":", "host": u.Host, "hostname": u.Hostname(), "port": u.Port(),
		"pathname": u.EscapedPath(), "search": search, "hash": hash, "origin": u.Scheme + "://" + u.Host,
		"username": u.User.Username(), "password": password,
	}, nil
}
