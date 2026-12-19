package resolver

import (
	"strings"
	"testing"

	"github.com/arpitnath/gru/internal/model"
)

func layer(kind model.Kind, name string) model.Item {
	return model.Item{
		Kind:    kind,
		Headers: []model.Header{{Name: "x-shared", Value: name}, {Name: "x-" + name, Value: "1"}, {Name: "x-off", Value: name, Disabled: true}},
		Before:  []string{name + ".before"}, After: []string{name + ".after"}, Tests: []string{name + ".tests"},
		Variables: []model.Variable{{Name: "who", Value: name}, {Name: name + "_only", Value: name}},
	}
}

func merged(flow string, requestAuth model.Auth, folderAuths ...model.Auth) model.Plan {
	collection := layer(model.CollectionItem, "collection")
	collection.ScriptFlow = flow
	collection.Auth = model.Auth{Type: "basic", Username: "collection"}
	var folders []model.Item
	for i, a := range folderAuths {
		f := layer(model.FolderItem, []string{"outer", "inner"}[i])
		f.Auth = a
		folders = append(folders, f)
	}
	request := layer(model.RequestItem, "request")
	request.Auth = requestAuth
	return Merge(collection, folders, request, model.Item{}, map[string]any{})
}

func TestHeaderOverrideKeepsFirstPositionAndExactNames(t *testing.T) {
	plan := merged("", model.Auth{Type: "none"}, model.Auth{}, model.Auth{})
	var got []string
	for _, h := range plan.Headers {
		got = append(got, h.Name+"="+h.Value)
	}
	want := "x-shared=request,x-collection=1,x-outer=1,x-inner=1,x-request=1"
	if strings.Join(got, ",") != want {
		t.Fatalf("headers = %v\nwant      %s", got, want)
	}
}

func TestNearestFolderWins(t *testing.T) {
	plan := merged("", model.Auth{Type: "none"}, model.Auth{}, model.Auth{})
	if plan.Scopes.Folder["who"] != "inner" || plan.Scopes.Folder["outer_only"] != "outer" {
		t.Fatalf("folder scope = %v", plan.Scopes.Folder)
	}
	if plan.Scopes.Collection["who"] != "collection" || plan.Scopes.Request["who"] != "request" {
		t.Fatalf("scopes = %+v", plan.Scopes)
	}
}

func TestScriptOrder(t *testing.T) {
	for flow, wantAfter := range map[string]string{
		"":           "request.after,inner.after,outer.after,collection.after",
		"sandwich":   "request.after,inner.after,outer.after,collection.after",
		"sequential": "collection.after,outer.after,inner.after,request.after",
	} {
		plan := merged(flow, model.Auth{Type: "none"}, model.Auth{}, model.Auth{})
		if got := strings.Join(plan.Before, ","); got != "collection.before,outer.before,inner.before,request.before" {
			t.Errorf("flow %q: before = %s", flow, got)
		}
		if got := strings.Join(plan.After, ","); got != wantAfter {
			t.Errorf("flow %q: after = %s, want %s", flow, got, wantAfter)
		}
		if got := strings.Join(plan.Tests, ","); got != strings.ReplaceAll(wantAfter, "after", "tests") {
			t.Errorf("flow %q: tests = %s", flow, got)
		}
	}
}

func TestAuthInheritanceSkipsNoneAndInherit(t *testing.T) {
	bearer := model.Auth{Type: "bearer", Token: "folder"}
	cases := []struct {
		name    string
		request model.Auth
		folders []model.Auth
		want    string
	}{
		{"own auth is kept", model.Auth{Type: "apikey"}, []model.Auth{bearer, {}}, "apikey"},
		{"inherit takes the nearest real folder", model.Auth{Type: "inherit"}, []model.Auth{{Type: "digest"}, bearer}, "bearer"},
		{"a none folder is skipped", model.Auth{Type: "inherit"}, []model.Auth{bearer, {Type: "none"}}, "bearer"},
		{"an inherit folder is skipped", model.Auth{Type: "inherit"}, []model.Auth{bearer, {Type: "inherit"}}, "bearer"},
		{"no folder auth falls back to the collection", model.Auth{Type: "inherit"}, []model.Auth{{}, {}}, "basic"},
		{"none stays none", model.Auth{Type: "none"}, []model.Auth{bearer, {}}, "none"},
	}
	for _, c := range cases {
		if got := merged("", c.request, c.folders...).Auth.Type; got != c.want {
			t.Errorf("%s: auth = %q, want %q", c.name, got, c.want)
		}
	}
}
