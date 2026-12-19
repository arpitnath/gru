package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/arpitnath/gru/internal/model"
	"github.com/arpitnath/gru/internal/resolver"
	"github.com/arpitnath/gru/internal/session"
	"github.com/arpitnath/gru/internal/transport"
)

const (
	// tokenPath is the path recorded for a token request.
	tokenPath = "oauth2 token"
	// accessTokenName is the name the Gate knows an OAuth2 access token by: like any secret, it goes only
	// to the host the request was written for, unless the policy file allows another.
	accessTokenName = "oauth2-access-token"
	// earlyBy is how long before its end a kept token stops being used.
	earlyBy = 30 * time.Second
)

// authorize gets the access token for a request with OAuth2 auth and puts it on the request.
func authorize(r *Runner, w *work) *model.Problem {
	a := w.plan.Auth
	if a.Type != "oauth2" {
		return nil
	}
	switch {
	case a.Flow != "client_credentials":
		return model.Problemf(model.Refused, "%s uses the OAuth2 flow %q, which gru does not support yet: only client_credentials", w.plan.Path, a.Flow)
	case a.TokenQuery != "":
		return model.Problemf(model.Refused, "%s puts its OAuth2 token in the url, which gru does not support yet: only a header", w.plan.Path)
	}
	token := "***"
	if !w.dry {
		var problem *model.Problem
		if token, problem = r.token(w); problem != nil {
			return problem
		}
	}
	for plan, value := range map[*model.Plan]string{&w.plan: token, &w.hidden: "***"} {
		plan.Auth = model.Auth{Type: "none"}
		plan.Headers = append(plan.Headers, model.Header{Name: "Authorization", Value: strings.TrimSpace(a.TokenPrefix + " " + value)})
	}
	return nil
}

// token returns a kept access token, or fetches one. The token request is its own small plan: it is filled,
// put to the Gate with the token url's own host as home, sent and recorded like any request.
func (r *Runner) token(w *work) (string, *model.Problem) {
	a := w.plan.Auth
	request := model.Plan{Path: tokenPath, Method: http.MethodPost, URL: a.TokenURL, Scopes: w.plan.Scopes,
		Auth: model.Auth{Username: a.ClientID, Password: a.ClientSecret, Token: a.Scope}}
	home := resolver.Home(request)
	hidden, report, problem := resolver.Fill(&request, r.filling)
	if problem != nil {
		return "", problem
	}
	key := strings.Join([]string{hidden.URL, hidden.Auth.Username, hidden.Auth.Token}, " ")
	if kept, ok := r.tokens[key]; ok && (kept.Expires.IsZero() || time.Now().Before(kept.Expires)) {
		return kept.Value, nil
	}

	decision := r.release(&request, &hidden, report.Secrets, home)
	ex := model.Exchange{Path: tokenPath, Environment: r.envName, State: model.NotSent, Gate: &decision,
		Sent: model.Sent{Method: request.Method, URL: hidden.URL}}
	defer func() { r.journal.Write(&ex, nil) }()
	if ex.Problem = blocked(decision); ex.Problem != nil {
		ex.State = model.Blocked
		return "", ex.Problem
	}

	form := url.Values{"grant_type": {"client_credentials"}}
	if request.Auth.Token != "" {
		form.Set("scope", request.Auth.Token)
	}
	if a.ClientPlacement != "basic_auth_header" {
		form.Set("client_id", request.Auth.Username)
		form.Set("client_secret", request.Auth.Password)
	}
	ctx, cancel := context.WithTimeout(context.Background(), transport.Timeout(w.plan))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, request.Method, request.URL, strings.NewReader(form.Encode()))
	if err != nil {
		ex.Problem = model.Problemf(model.Usage, "%s: the token url %q cannot be used: %v", w.plan.Path, hidden.URL, err)
		return "", ex.Problem
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if a.ClientPlacement == "basic_auth_header" {
		req.SetBasicAuth(request.Auth.Username, request.Auth.Password)
	}
	reply, left, problem := r.client.Send(req, r.envName, []string{"Authorization"})
	if problem != nil {
		if left {
			ex.State = model.SentNoReply
		}
		problem.Message = "the token request for " + w.plan.Path + ": " + problem.Message
		ex.Problem = problem
		return "", problem
	}
	ex.State, ex.Millis = model.Completed, reply.Millis
	ex.Response = model.Response{Status: reply.Status, StatusText: reply.StatusText, ContentType: contentType(reply.Headers)}

	var answer struct {
		AccessToken string      `json:"access_token"`
		ExpiresIn   json.Number `json:"expires_in"`
	}
	json.Unmarshal(reply.Body, &answer)
	if reply.Status >= 400 || answer.AccessToken == "" {
		said := r.Mask(string(reply.Body[:min(len(reply.Body), 200)]))
		ex.Problem = model.Problemf(model.Refused, "the token request for %s to %s answered %d without a token: %s", w.plan.Path, hidden.URL, reply.Status, said)
		return "", ex.Problem
	}
	r.vault.Remember(answer.AccessToken)
	kept := session.Token{Value: answer.AccessToken}
	if seconds, _ := answer.ExpiresIn.Float64(); seconds > 0 {
		kept.Expires = time.Now().Add(time.Duration(seconds)*time.Second - earlyBy).UTC()
		if r.changes.Tokens == nil {
			r.changes.Tokens = map[string]session.Token{}
		}
		r.changes.Tokens[key] = kept
	}
	r.tokens[key] = kept
	return kept.Value, nil
}
