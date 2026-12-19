package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Exit codes. Frozen: callers branch on them.
const (
	exitOK = iota
	exitFailed
	exitUsage
	exitNotFound
	exitNetwork
	exitRefused
)

// State is what later requests in the same call inherit from earlier ones.
type State struct {
	root, envName string
	coll          *File
	env, runtime  map[string]any
	secrets       []string
	client        *http.Client
	dry           bool
}

type Result struct {
	Rel, Status, CType, Sent, Err string
	Code, ID, Exit                int
	Ms                            int64
	Body                          []byte
	Checks                        []jsResult
	Logs                          []string
}

func vars(vs []Var, into map[string]any, secrets *[]string) map[string]any {
	for _, v := range vs {
		if v.Disabled {
			continue
		}
		into[v.Name] = v.val()
		if v.Secret && secrets != nil {
			*secrets = append(*secrets, fmt.Sprint(v.val()))
		}
	}
	return into
}

func newState(root, envName string) (*State, error) {
	s := &State{root: root, envName: envName, coll: &File{}, env: map[string]any{}, runtime: map[string]any{}}
	if f, err := load(filepath.Join(root, "opencollection.yml")); err == nil {
		s.coll = f
	}
	if envName != "" {
		var e struct{ Variables []Var }
		b, err := os.ReadFile(filepath.Join(root, "environments", envName+".yml"))
		if err != nil {
			return nil, fmt.Errorf("env %q not found. Environments: %s", envName, strings.Join(envNames(root), ", "))
		}
		if err := yaml.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		vars(e.Variables, s.env, &s.secrets)
	}
	jar, _ := cookiejar.New(nil)
	s.client = &http.Client{Jar: jar}
	return s, nil
}

var placeholder = regexp.MustCompile(`\{\{([^}]+)\}\}`)

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *State) mask(t string) string {
	for _, sec := range s.secrets {
		if sec != "" {
			t = strings.ReplaceAll(t, sec, "***")
		}
	}
	return t
}

func (s *State) runOne(r *Resolved) (res Result) {
	res.Rel = r.Rel
	refuse := func(why string) Result {
		res.Err, res.Exit = "refused: "+r.Rel+" "+why+". Nothing was sent", exitRefused
		return res
	}
	f := r.File
	if f.Info.Type != "" && f.Info.Type != "http" {
		return refuse(fmt.Sprintf("is a %s request, which gru does not support yet", f.Info.Type))
	}

	// Variable scopes, lowest to highest: collection, env, folder, request, runtime.
	scope := map[string]map[string]any{
		"collection": vars(s.coll.Request.Variables, map[string]any{}, nil),
		"env":        s.env, "folder": {}, "request": vars(f.Runtime.Variables, map[string]any{}, nil), "runtime": s.runtime,
	}
	for _, fo := range r.Folders {
		vars(fo.Request.Variables, scope["folder"], nil)
	}
	lookup := func(k string) (any, bool) {
		for _, name := range []string{"runtime", "request", "folder", "env", "collection"} {
			if v, ok := scope[name][k]; ok {
				return v, true
			}
		}
		if e, ok := strings.CutPrefix(k, "process.env."); ok {
			return os.Getenv(e), true
		}
		return nil, false
	}
	interp := func(t string) string {
		return placeholder.ReplaceAllStringFunc(t, func(m string) string {
			if v, ok := lookup(strings.TrimSpace(m[2 : len(m)-2])); ok {
				return text(v)
			}
			return m
		})
	}

	// The request as written: headers, scripts and auth come from the collection, then folders, then the request.
	blocks := []Block{s.coll.Request}
	for _, fo := range r.Folders {
		blocks = append(blocks, fo.Request)
	}
	q := jsReq{Name: f.Info.Name, Method: strings.ToUpper(f.HTTP.Method), URL: f.HTTP.URL, Headers: map[string]string{}, BodyType: f.HTTP.Body.Type}
	auth := parseAuth(f.HTTP.Auth)
	var before, after, tests []string
	for _, b := range append(blocks, Block{Headers: f.HTTP.Headers, Scripts: f.Runtime.Scripts}) {
		for _, h := range b.Headers {
			if !h.Disabled {
				q.Headers[h.Name] = h.Value.Value
			}
		}
		for _, sc := range b.Scripts {
			switch sc.Type {
			case "before-request":
				before = append(before, sc.Code)
			case "after-response":
				after = append(after, sc.Code)
			case "tests":
				tests = append(tests, sc.Code)
			}
		}
	}
	for i := len(blocks) - 1; i >= 0 && auth.Type == "inherit"; i-- {
		auth = parseAuth(blocks[i].Auth)
	}
	var form []KV
	switch f.HTTP.Body.Type {
	case "", "none":
	case "json", "text", "xml", "sparql":
		q.Body = f.HTTP.Body.Data.Value
	case "form-urlencoded":
		f.HTTP.Body.Data.Decode(&form)
	default:
		return refuse(fmt.Sprintf("has a %q body, which gru does not support yet", f.HTTP.Body.Type))
	}
	switch auth.Type {
	case "", "none", "inherit", "basic", "bearer", "apikey":
	default:
		return refuse(fmt.Sprintf("uses auth type %q, which gru does not support yet", auth.Type))
	}

	var eng *engine
	scriptFail := func(phase string, err error) Result {
		res.Err, res.Exit = fmt.Sprintf("%s script error in %s: %v", phase, r.Rel, err), exitRefused
		return res
	}
	absorb := func(st *jsState) {
		if st == nil {
			return
		}
		res.Checks, res.Logs = st.Results, st.Logs
		for k := range s.runtime {
			delete(s.runtime, k)
		}
		for k, v := range st.Runtime {
			s.runtime[k] = v
		}
		for k, v := range st.Env {
			s.env[k] = v
		}
	}
	if len(before)+len(after)+len(tests)+len(f.Runtime.Assertions) > 0 && !s.dry {
		env := map[string]string{}
		for _, kv := range os.Environ() {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		var err error
		eng, err = newEngine(map[string]any{
			"vars": scope, "req": q, "processEnv": env, "envName": s.envName,
			"collectionName": s.coll.Info.Name, "cwd": s.root,
		})
		if err != nil {
			return scriptFail("engine", err)
		}
		defer eng.vm.Close()
		for _, code := range before {
			st, err := eng.script(code)
			absorb(st)
			if err != nil {
				return scriptFail("before-request", err)
			}
			q = st.Req
		}
	}

	// Interpolate after scripts, as Bruno does, then build the wire request.
	u := interp(q.URL)
	if !strings.Contains(u, "?") {
		qs := url.Values{}
		for _, p := range f.HTTP.Params {
			switch {
			case p.Disabled:
			case p.Type == "path":
				u = strings.ReplaceAll(u, ":"+p.Name, url.PathEscape(interp(p.Value.Value)))
			default:
				qs.Add(p.Name, interp(p.Value.Value))
			}
		}
		if len(qs) > 0 {
			u += "?" + qs.Encode()
		}
	}
	body := interp(q.Body)
	if form != nil {
		vals := url.Values{}
		for _, kv := range form {
			if !kv.Disabled {
				vals.Add(kv.Name, interp(kv.Value.Value))
			}
		}
		body = vals.Encode()
	}
	timeout := 30 * time.Second
	if f.Settings.Timeout > 0 {
		timeout = time.Duration(f.Settings.Timeout) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, q.Method, u, strings.NewReader(body))
	if err != nil {
		res.Err, res.Exit = fmt.Sprintf("%s: bad request: %v", r.Rel, err), exitUsage
		return res
	}
	for k, v := range q.Headers {
		hr.Header.Set(k, interp(v))
	}
	if hr.Header.Get("Content-Type") == "" && body != "" {
		ct := map[string]string{"json": "application/json", "xml": "application/xml", "form-urlencoded": "application/x-www-form-urlencoded"}[q.BodyType]
		if ct == "" {
			ct = "text/plain"
		}
		hr.Header.Set("Content-Type", ct)
	}
	switch auth.Type {
	case "basic":
		hr.SetBasicAuth(interp(auth.Username), interp(auth.Password))
	case "bearer":
		hr.Header.Set("Authorization", "Bearer "+interp(auth.Token))
	case "apikey":
		if auth.Placement == "query" || auth.Placement == "queryparams" {
			qv := hr.URL.Query()
			qv.Set(interp(auth.Key), interp(auth.Value))
			hr.URL.RawQuery = qv.Encode()
		} else {
			hr.Header.Set(interp(auth.Key), interp(auth.Value))
		}
	}
	names := make([]string, 0, len(hr.Header))
	for k := range hr.Header {
		names = append(names, k)
	}
	sort.Strings(names)
	res.Sent = q.Method + " " + hr.URL.String()
	for _, k := range names {
		v := hr.Header.Get(k)
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, auth.Key) {
			v = "***"
		}
		res.Sent += "\n  " + k + ": " + v
	}
	res.Sent = s.mask(res.Sent)
	if s.dry {
		if body != "" {
			res.Sent += "\n\n" + s.mask(body)
		}
		return res
	}

	start := time.Now()
	resp, err := s.client.Do(hr)
	if err != nil {
		res.Err, res.Exit = fmt.Sprintf("network: %s: %v", r.Rel, err), exitNetwork
		return res
	}
	defer resp.Body.Close()
	res.Body, err = io.ReadAll(resp.Body)
	if err != nil {
		res.Err, res.Exit = fmt.Sprintf("network: %s: reading the body: %v", r.Rel, err), exitNetwork
		return res
	}
	res.Ms = time.Since(start).Milliseconds()
	res.Status, res.Code, res.CType = resp.Status, resp.StatusCode, resp.Header.Get("Content-Type")
	res.ID = s.store(res.Body)

	if eng != nil {
		headers := map[string]string{}
		for k := range resp.Header {
			headers[strings.ToLower(k)] = strings.Join(resp.Header.Values(k), ", ")
		}
		st := strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)+" ")
		if err := eng.call("__setRes", map[string]any{
			"status": resp.StatusCode, "statusText": st, "headers": headers, "bodyText": string(res.Body),
			"responseTime": res.Ms, "url": hr.URL.String(), "size": len(res.Body),
		}); err != nil {
			return scriptFail("engine", err)
		}
		for _, code := range after {
			st, err := eng.script(code)
			absorb(st)
			if err != nil {
				return scriptFail("after-response", err)
			}
		}
		for _, a := range f.Runtime.Assertions {
			if !a.Disabled {
				if err := eng.call("__assert", a.Expression, a.Operator, a.Value); err != nil {
					return scriptFail("assertion", err)
				}
			}
		}
		for _, code := range tests {
			st, err := eng.script(code)
			absorb(st)
			if err != nil {
				return scriptFail("tests", err)
			}
		}
		st2, err := eng.state()
		if err != nil {
			return scriptFail("engine", err)
		}
		absorb(st2)
		for _, c := range res.Checks {
			if !c.OK {
				res.Exit = exitFailed
			}
		}
	}
	return res
}

// store keeps the full body under .gru/r/<n>.body and returns n. The folder ignores itself in git.
func (s *State) store(body []byte) int {
	dir := filepath.Join(s.root, ".gru", "r")
	if os.MkdirAll(dir, 0o700) != nil {
		return 0
	}
	os.WriteFile(filepath.Join(s.root, ".gru", ".gitignore"), []byte("*\n"), 0o600)
	for n := lastID(s.root) + 1; ; n++ {
		f, err := os.OpenFile(filepath.Join(dir, strconv.Itoa(n)+".body"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if os.IsExist(err) {
			continue // another gru took this number
		}
		if err != nil {
			return 0
		}
		f.Write(body)
		f.Close()
		return n
	}
}

func lastID(root string) int {
	max := 0
	es, _ := os.ReadDir(filepath.Join(root, ".gru", "r"))
	for _, e := range es {
		if n, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".body")); err == nil && n > max {
			max = n
		}
	}
	return max
}
