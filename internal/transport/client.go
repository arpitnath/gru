// Package transport turns a filled-in plan into an HTTP request and sends it.
package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/gate"
	"github.com/arpitnath/gru/internal/model"
)

const defaultTimeout = 30 * time.Second

var contentTypes = map[string]string{"json": "application/json", "xml": "application/xml", "form-urlencoded": "application/x-www-form-urlencoded"}

// Client sends requests. Every connection it makes, and every redirect it follows, is put to the Gate.
type Client struct {
	http *http.Client
	gate *gate.Gate
}

// sending is what a redirect needs to know about the request it belongs to. It travels in the request's
// context, so requests sent at the same time each keep their own.
type sending struct {
	environment string
	secret      []string
}

type sendingKey struct{}

// New returns a client whose cookies and connections last for one invocation.
func New(g *gate.Gate) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{gate: g}
	dialer := &net.Dialer{Timeout: 15 * time.Second, Control: g.Control}
	c.http = &http.Client{
		Jar:           jar,
		Transport:     &http.Transport{DialContext: dialer.DialContext, Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{}},
		CheckRedirect: c.redirect,
	}
	return c
}

// redirect puts each hop to the Gate, and drops headers that carried a secret when the hop goes to another host.
func (c *Client) redirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	s, _ := req.Context().Value(sendingKey{}).(sending)
	if d := c.gate.Check(gate.Request{Method: req.Method, URL: req.URL.String(), Environment: s.environment}); !d.Allowed {
		return &gate.Blocked{Decision: d}
	}
	if req.URL.Host != via[0].URL.Host {
		for _, name := range s.secret {
			req.Header.Del(name)
		}
	}
	return nil
}

type Reply struct {
	Status     int
	StatusText string
	Headers    []model.Header
	Body       []byte
	Millis     int64
	URL        string
	Cookies    []*http.Cookie
}

func Timeout(plan model.Plan) time.Duration {
	if plan.TimeoutMS > 0 {
		return time.Duration(plan.TimeoutMS) * time.Millisecond
	}
	return defaultTimeout
}

func body(plan model.Plan) (string, *model.Problem) {
	switch plan.Body.Type {
	case "", "none":
		return "", nil
	case "json", "text", "xml", "sparql":
		return plan.Body.Text, nil
	case "form-urlencoded":
		form := url.Values{}
		for _, f := range plan.Body.Form {
			if !f.Disabled {
				form.Add(f.Name, f.Value)
			}
		}
		return form.Encode(), nil
	}
	return "", model.Problemf(model.Refused, "%s has a %q body, which gru does not support yet", plan.Path, plan.Body.Type)
}

func target(plan model.Plan) string {
	u := plan.URL
	if strings.Contains(u, "?") {
		return u
	}
	query := url.Values{}
	for _, p := range plan.Params {
		switch {
		case p.Disabled:
		case p.Type == "path":
			u = strings.ReplaceAll(u, ":"+p.Name, url.PathEscape(p.Value))
		default:
			query.Add(p.Name, p.Value)
		}
	}
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	return u
}

// Build makes the wire request for a filled-in plan. Nothing is sent.
func Build(ctx context.Context, plan model.Plan) (*http.Request, string, *model.Problem) {
	text, problem := body(plan)
	if problem != nil {
		return nil, "", problem
	}
	req, err := http.NewRequestWithContext(ctx, plan.Method, target(plan), strings.NewReader(text))
	if err != nil {
		return nil, "", model.Problemf(model.Usage, "%s: the request cannot be built: %v", plan.Path, err)
	}
	for _, h := range plan.Headers {
		req.Header.Set(h.Name, h.Value)
	}
	if req.Header.Get("Content-Type") == "" && text != "" {
		ct := contentTypes[plan.Body.Type]
		if ct == "" {
			ct = "text/plain"
		}
		req.Header.Set("Content-Type", ct)
	}
	if problem := applyAuth(req, plan); problem != nil {
		return nil, "", problem
	}
	return req, text, nil
}

// Describe is the request as sent, with credentials replaced by ***.
func Describe(req *http.Request, text string, plan model.Plan) model.Sent {
	sent := model.Sent{Method: req.Method, URL: req.URL.String(), BodySize: len(text)}
	const keep = 64 << 10
	sent.Body = text[:min(len(text), keep)]
	names := make([]string, 0, len(req.Header))
	for name := range req.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := req.Header.Get(name)
		if strings.EqualFold(name, "Authorization") || (plan.Auth.Type == "apikey" && strings.EqualFold(name, plan.Auth.Key)) {
			value = "***"
		}
		sent.Headers = append(sent.Headers, model.Header{Name: name, Value: value})
	}
	return sent
}

// Send sends the request. secretHeaders are the headers that carry a secret. left reports whether the
// request had gone out when a failure happened: the difference between "not sent" and "sent, no reply".
func (c *Client) Send(req *http.Request, environment string, secretHeaders []string) (reply Reply, left bool, problem *model.Problem) {
	req = req.WithContext(context.WithValue(req.Context(), sendingKey{}, sending{environment, secretHeaders}))
	trace := &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { left = true }}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))

	start := time.Now()
	res, err := c.http.Do(req)
	var blocked *gate.Blocked
	if errors.As(err, &blocked) {
		return reply, left, &model.Problem{Class: model.BlockedByGate, Message: "blocked: " + blocked.Decision.Rule, Fix: blocked.Decision.Fix}
	}
	if err != nil {
		return reply, left, model.Problemf(model.Network, "network: %v", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return reply, true, model.Problemf(model.Network, "network: the response body could not be read: %v", err)
	}
	reply = Reply{
		Status: res.StatusCode, StatusText: strings.TrimPrefix(res.Status, strconv.Itoa(res.StatusCode)+" "),
		Body: raw, Millis: time.Since(start).Milliseconds(), URL: res.Request.URL.String(), Cookies: res.Cookies(),
	}
	names := make([]string, 0, len(res.Header))
	for name := range res.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		reply.Headers = append(reply.Headers, model.Header{Name: strings.ToLower(name), Value: strings.Join(res.Header.Values(name), ", ")})
	}
	return reply, true, nil
}

// Restore puts cookies kept from an earlier call back into the jar.
func (c *Client) Restore(origin string, cookies []*http.Cookie) {
	if u, err := url.Parse(origin); err == nil {
		c.http.Jar.SetCookies(u, cookies)
	}
}

// Insecure turns off certificate checks for this client.
func (c *Client) Insecure() {
	c.http.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify = true
}
