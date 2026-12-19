// Package resolver turns the items of one request into a plan and fills in its variables.
package resolver

import "github.com/arpitnath/gru/internal/model"

func scope(vars []model.Variable) map[string]any {
	out := map[string]any{}
	for _, v := range vars {
		if !v.Disabled {
			out[v.Name] = v.Value
		}
	}
	return out
}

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
	plan := model.Plan{
		Path: request.Path, Name: request.Name,
		Method: request.Method, URL: request.URL, Params: request.Params, Body: request.Body,
		Assertions: request.Assertions, TimeoutMS: request.TimeoutMS,
		Scopes: model.Scopes{
			Collection: scope(collection.Variables), Environment: scope(environment.Variables),
			Folder: map[string]any{}, Request: scope(request.Variables), Runtime: runtime,
		},
	}
	inherited := model.Auth{Type: "none"}
	if realAuth(collection.Auth) {
		inherited = collection.Auth
	}
	for _, layer := range append(append([]model.Item{collection}, folders...), request) {
		for _, h := range layer.Headers {
			if !h.Disabled {
				plan.Headers = setHeader(plan.Headers, h)
			}
		}
		plan.Before = append(plan.Before, layer.Before...)
		plan.After = append(plan.After, layer.After...)
		plan.Tests = append(plan.Tests, layer.Tests...)
		if layer.Kind == model.FolderItem {
			for name, value := range scope(layer.Variables) {
				plan.Scopes.Folder[name] = value
			}
			if realAuth(layer.Auth) {
				inherited = layer.Auth
			}
		}
	}
	plan.Auth = request.Auth
	if plan.Auth.Type == "inherit" || plan.Auth.Type == "" {
		plan.Auth = inherited
	}
	return plan
}
