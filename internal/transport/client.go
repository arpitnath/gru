// Package transport turns a filled-in plan into an HTTP request and sends it.
package transport

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptrace"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

const defaultTimeout = 30 * time.Second

var contentTypes = map[string]string{"json": "application/json", "xml": "application/xml", "form-urlencoded": "application/x-www-form-urlencoded"}

type Client struct{ http *http.Client }

// New returns a client whose cookies and connections last for one invocation.
func New() *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{http: &http.Client{Jar: jar}}
}

type Reply struct {
	Status     int
	StatusText string
	Headers    []model.Header
	Body       []byte
	Millis     int64
	URL        string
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

// Send sends the request. left reports whether the request had gone out when a failure happened,
// which is the difference between "not sent" and "sent, no reply".
func (c *Client) Send(req *http.Request) (reply Reply, left bool, problem *model.Problem) {
	trace := &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { left = true }}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))

	start := time.Now()
	res, err := c.http.Do(req)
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
		Body: raw, Millis: time.Since(start).Milliseconds(), URL: res.Request.URL.String(),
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

// Insecure turns off certificate checks for this client.
func (c *Client) Insecure() {
	c.http.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, Proxy: http.ProxyFromEnvironment}
}
