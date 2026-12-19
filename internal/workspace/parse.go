package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/arpitnath/gru/internal/model"
)

type yamlVariable struct {
	Name     string    `yaml:"name"`
	Value    yaml.Node `yaml:"value"`
	Disabled bool      `yaml:"disabled"`
	Secret   bool      `yaml:"secret"`
}

type yamlPair struct {
	Name     string    `yaml:"name"`
	Value    yaml.Node `yaml:"value"`
	Type     string    `yaml:"type"`
	Disabled bool      `yaml:"disabled"`
}

type yamlBlock struct {
	Variables []yamlVariable `yaml:"variables"`
	Headers   []yamlPair     `yaml:"headers"`
	Scripts   []struct {
		Type string `yaml:"type"`
		Code string `yaml:"code"`
	} `yaml:"scripts"`
	Assertions []struct {
		Expression string `yaml:"expression"`
		Operator   string `yaml:"operator"`
		Value      string `yaml:"value"`
		Disabled   bool   `yaml:"disabled"`
	} `yaml:"assertions"`
	Auth yaml.Node `yaml:"auth"`
}

type yamlFile struct {
	Name string `yaml:"name"`
	Info struct {
		Name string  `yaml:"name"`
		Type string  `yaml:"type"`
		Seq  float64 `yaml:"seq"`
	} `yaml:"info"`
	HTTP struct {
		Method  string     `yaml:"method"`
		URL     string     `yaml:"url"`
		Headers []yamlPair `yaml:"headers"`
		Params  []yamlPair `yaml:"params"`
		Body    struct {
			Type string    `yaml:"type"`
			Data yaml.Node `yaml:"data"`
		} `yaml:"body"`
		Auth yaml.Node `yaml:"auth"`
	} `yaml:"http"`
	Runtime   yamlBlock      `yaml:"runtime"`
	Request   yamlBlock      `yaml:"request"`
	Variables []yamlVariable `yaml:"variables"`
	Settings  struct {
		Timeout int `yaml:"timeout"`
	} `yaml:"settings"`
	Extensions struct {
		Bruno struct {
			Scripts struct {
				Flow string `yaml:"flow"`
			} `yaml:"scripts"`
		} `yaml:"bruno"`
	} `yaml:"extensions"`
}

// value keeps a variable's type: a typed entry ({type, data}) or a non-text YAML scalar becomes a
// number, boolean or object; everything else stays text.
func (v yamlVariable) value() any {
	raw, typed := v.Value.Value, v.Value.Kind == yaml.ScalarNode && v.Value.Tag != "!!str"
	if v.Value.Kind == yaml.MappingNode {
		var entry struct{ Type, Data string }
		v.Value.Decode(&entry)
		raw, typed = entry.Data, entry.Type != "string"
	}
	if typed {
		if v, ok := model.Value([]byte(raw)); ok {
			return v
		}
	}
	return raw
}

func variables(in []yamlVariable) []model.Variable {
	out := make([]model.Variable, 0, len(in))
	for _, v := range in {
		out = append(out, model.Variable{Name: v.Name, Value: v.value(), Secret: v.Secret, Disabled: v.Disabled})
	}
	return out
}

func headers(in []yamlPair) []model.Header {
	out := make([]model.Header, 0, len(in))
	for _, h := range in {
		out = append(out, model.Header{Name: h.Name, Value: h.Value.Value, Disabled: h.Disabled})
	}
	return out
}

// auth reads an auth block. A file with no auth block means no auth, as in Bruno: it does not inherit.
func auth(n yaml.Node) model.Auth {
	var a struct {
		Type, Username, Password, Token, Key, Value, Flow, Scope string
		// placement is a word for an API key and a mapping for nothing else gru reads.
		Placement      yaml.Node
		AccessTokenURL string `yaml:"accessTokenUrl"`
		Credentials    struct {
			ClientID     string `yaml:"clientId"`
			ClientSecret string `yaml:"clientSecret"`
			Placement    string
		}
		TokenConfig struct {
			Placement struct{ Header, Query string }
		} `yaml:"tokenConfig"`
	}
	switch n.Kind {
	case yaml.ScalarNode:
		a.Type = n.Value
	case yaml.MappingNode:
		n.Decode(&a)
		// Bruno inherits only for the plain form `auth: inherit`. Written as `auth: {type: inherit}` it reads as none.
		if a.Type == "inherit" {
			a.Type = "none"
		}
	default:
		a.Type = "none"
	}
	return model.Auth{
		Type: a.Type, Username: a.Username, Password: a.Password, Token: a.Token, Key: a.Key, Value: a.Value, Placement: a.Placement.Value,
		Flow: a.Flow, TokenURL: a.AccessTokenURL, ClientID: a.Credentials.ClientID, ClientSecret: a.Credentials.ClientSecret,
		ClientPlacement: a.Credentials.Placement, Scope: a.Scope, TokenPrefix: a.TokenConfig.Placement.Header, TokenQuery: a.TokenConfig.Placement.Query,
	}
}

func (b yamlBlock) into(item *model.Item) {
	item.Variables = append(item.Variables, variables(b.Variables)...)
	item.Headers = append(item.Headers, headers(b.Headers)...)
	for _, s := range b.Scripts {
		switch s.Type {
		case "before-request":
			item.Before = append(item.Before, s.Code)
		case "after-response":
			item.After = append(item.After, s.Code)
		case "tests":
			item.Tests = append(item.Tests, s.Code)
		}
	}
	for _, a := range b.Assertions {
		item.Assertions = append(item.Assertions, model.Assertion(a))
	}
}

func parse(raw []byte, kind model.Kind) (model.Item, error) {
	var f yamlFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return model.Item{}, err
	}
	sum := sha256.Sum256(raw)
	item := model.Item{
		Kind: kind, Hash: hex.EncodeToString(sum[:8]),
		Name: f.Info.Name, Type: f.Info.Type, Seq: f.Info.Seq,
		Method: strings.ToUpper(f.HTTP.Method), URL: f.HTTP.URL,
		Headers: headers(f.HTTP.Headers), TimeoutMS: f.Settings.Timeout,
		ScriptFlow: f.Extensions.Bruno.Scripts.Flow,
	}
	if item.Name == "" {
		item.Name = f.Name
	}
	for _, p := range f.HTTP.Params {
		item.Params = append(item.Params, model.Param{Name: p.Name, Value: p.Value.Value, Type: p.Type, Disabled: p.Disabled})
	}
	item.Body.Type = f.HTTP.Body.Type
	if f.HTTP.Body.Data.Kind == yaml.SequenceNode {
		var form []yamlPair
		f.HTTP.Body.Data.Decode(&form)
		item.Body.Form = headers(form)
	} else {
		item.Body.Text = f.HTTP.Body.Data.Value
	}

	if kind == model.RequestItem {
		item.Auth = auth(f.HTTP.Auth)
		f.Runtime.into(&item)
	} else {
		item.Auth = auth(f.Request.Auth)
		f.Request.into(&item)
	}
	item.Variables = append(item.Variables, variables(f.Variables)...)
	return item, nil
}
