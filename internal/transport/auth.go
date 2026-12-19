package transport

import (
	"net/http"

	"github.com/arpitnath/gru/internal/model"
)

func applyAuth(req *http.Request, plan model.Plan) *model.Problem {
	a := plan.Auth
	switch a.Type {
	case "", "none", "inherit":
	case "digest":
		// Nothing to add yet: the server challenges first, and Answer builds the second request.
	case "basic":
		req.SetBasicAuth(a.Username, a.Password)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+a.Token)
	case "apikey":
		if a.Placement == "query" || a.Placement == "queryparams" {
			q := req.URL.Query()
			q.Set(a.Key, a.Value)
			req.URL.RawQuery = q.Encode()
		} else {
			req.Header.Set(a.Key, a.Value)
		}
	default:
		return model.Problemf(model.Refused, "%s uses auth type %q, which gru does not support yet", plan.Path, a.Type)
	}
	return nil
}
