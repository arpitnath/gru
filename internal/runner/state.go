package runner

import (
	"maps"
	"net/http"
	"reflect"
	"time"

	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/session"
	"github.com/arpitnath/gru/internal/transport"
)

const defaultSession = "default"

// open loads what an earlier call left: variables, the environment overlay and cookies.
func (r *Runner) open(opt Options) {
	name := opt.Session
	if name == "" {
		name = defaultSession
	}
	r.store = session.Open(r.ws.Root, name)
	r.overlay, r.loaded, r.tokens = map[string]any{}, map[string]any{}, map[string]session.Token{}
	if opt.Fresh {
		return
	}
	stored, err := r.store.Load()
	if err != nil {
		r.Warning = err.Error()
	}
	maps.Copy(r.runtime, stored.Runtime)
	maps.Copy(r.loaded, stored.Runtime)
	maps.Copy(r.overlay, stored.Overlay[r.envName])
	for key, token := range stored.Tokens {
		r.tokens[key] = token
		r.vault.Remember(token.Value)
	}
	byOrigin := map[string][]*http.Cookie{}
	for _, c := range stored.Cookies {
		byOrigin[c.Origin] = append(byOrigin[c.Origin], &http.Cookie{
			Name: c.Name, Value: c.Value, Path: c.Path, Domain: c.Domain, Expires: c.Expires, Secure: c.Secure, HttpOnly: c.HTTPOnly,
		})
	}
	for origin, cookies := range byOrigin {
		r.client.Restore(origin, cookies)
	}
}

func (r *Runner) changed(name string, value any) {
	if r.changes.Overlay == nil {
		r.changes.Overlay = map[string]map[string]any{}
	}
	if r.changes.Overlay[r.envName] == nil {
		r.changes.Overlay[r.envName] = map[string]any{}
	}
	r.changes.Overlay[r.envName][name] = value
}

func writes(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// keep notes what a completed request leaves behind for later calls: its cookies, and that it changed something.
func (r *Runner) keep(req *http.Request, reply transport.Reply, ex *model.Exchange) {
	origin := req.URL.Scheme + "://" + req.URL.Host
	for _, c := range reply.Cookies {
		r.changes.Cookies = append(r.changes.Cookies, session.Cookie{
			Origin: origin, Name: c.Name, Value: c.Value, Path: c.Path, Domain: c.Domain, Expires: c.Expires, Secure: c.Secure, HTTPOnly: c.HttpOnly,
		})
	}
	if writes(req.Method) && reply.Status < 400 {
		r.changes.Created = append(r.changes.Created, session.Created{Method: req.Method, URL: ex.Sent.URL, Time: time.Now().UTC()})
	}
}

// Close saves what this call changed. A call that changed nothing writes nothing.
func (r *Runner) Close() error {
	if r.spare != nil {
		r.spare.Close()
		r.spare = nil
	}
	changes := r.changes
	changes.Set = map[string]any{}
	for name, value := range r.runtime {
		if old, had := r.loaded[name]; !had || !reflect.DeepEqual(old, value) {
			changes.Set[name] = value
		}
	}
	for name := range r.loaded {
		if _, still := r.runtime[name]; !still {
			changes.Removed = append(changes.Removed, name)
		}
	}
	if len(changes.Set)+len(changes.Removed)+len(changes.Overlay)+len(changes.Cookies)+len(changes.Created) > 0 {
		changes.Environment = r.envName
	}
	return r.store.Save(changes)
}
