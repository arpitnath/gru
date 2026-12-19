// Package resolver turns the items of one request into a plan and fills in its variables.
package resolver

import (
	"slices"

	"github.com/arpitnath/gru/internal/model"
)

const sequential = "sequential"

func scope(vars []model.Variable, secret map[string]bool) map[string]any {
	out := map[string]any{}
	for _, v := range vars {
		if v.Disabled {
			continue
		}
		out[v.Name] = v.Value
		if v.Secret {
			secret[v.Name] = true
		}
	}
	return out
}

// setHeader replaces a header of exactly the same name where it stands, as Bruno does, or adds it at the end.
func setHeader(headers []model.Header, h model.Header) []model.Header {
	for i := range headers {
		if headers[i].Name == h.Name {
			headers[i] = h
			return headers
		}
	}
	return append(headers, h)
}

func realAuth(a model.Auth) bool {
	return a.Type != "" && a.Type != "none" && a.Type != "inherit"
}

// Merge builds the plan for one request: collection first, then each folder downward, then the request.
// runtime is the caller's map and is shared, not copied, so what scripts set is seen by later requests.
func Merge(collection model.Item, folders []model.Item, request model.Item, environment model.Item, runtime map[string]any) model.Plan {
	secret := map[string]bool{}
	plan := model.Plan{
		Path: request.Path, Name: request.Name,
		Method: request.Method, URL: request.URL, Params: request.Params, Body: request.Body,
		Assertions: request.Assertions, TimeoutMS: request.TimeoutMS,
		Scopes: model.Scopes{
			Collection: scope(collection.Variables, secret), Environment: scope(environment.Variables, secret),
			Folder: map[string]any{}, Request: scope(request.Variables, secret), Runtime: runtime, Secret: secret,
		},
	}
	inherited := model.Auth{Type: "none"}
	if realAuth(collection.Auth) {
		inherited = collection.Auth
	}
	layers := append(append([]model.Item{collection}, folders...), request)
	for _, layer := range layers {
		for _, h := range layer.Headers {
			if !h.Disabled {
				plan.Headers = setHeader(plan.Headers, h)
			}
		}
		plan.Before = append(plan.Before, layer.Before...)
		if layer.Kind == model.FolderItem {
			for name, value := range scope(layer.Variables, secret) {
				plan.Scopes.Folder[name] = value
			}
			if realAuth(layer.Auth) {
				inherited = layer.Auth
			}
		}
	}
	// Bruno's default order for what runs after the response is the request first and the collection last.
	if collection.ScriptFlow != sequential {
		slices.Reverse(layers)
	}
	for _, layer := range layers {
		plan.After = append(plan.After, layer.After...)
		plan.Tests = append(plan.Tests, layer.Tests...)
	}
	plan.Auth = request.Auth
	if plan.Auth.Type == "inherit" || plan.Auth.Type == "" {
		plan.Auth = inherited
	}
	return plan
}
