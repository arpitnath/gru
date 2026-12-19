package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

type Var struct {
	Name     string    `yaml:"name"`
	Value    yaml.Node `yaml:"value"`
	Disabled bool      `yaml:"disabled"`
	Secret   bool      `yaml:"secret"`
}

// val turns a YAML variable into the value scripts see: typed ({type, data}) and
// non-string scalars become numbers, booleans or objects; everything else is a string.
func (v Var) val() any {
	raw, typed := v.Value.Value, v.Value.Tag != "!!str"
	if v.Value.Kind == yaml.MappingNode {
		var t struct{ Type, Data string }
		v.Value.Decode(&t)
		raw, typed = t.Data, t.Type != "string"
	}
	if typed {
		d := json.NewDecoder(strings.NewReader(raw))
		d.UseNumber()
		var x any
		if d.Decode(&x) == nil {
			return x
		}
	}
	return raw
}

type KV struct {
	Name     string    `yaml:"name"`
	Value    yaml.Node `yaml:"value"`
	Type     string    `yaml:"type"`
	Disabled bool      `yaml:"disabled"`
}

type Script struct{ Type, Code string }

type Assertion struct {
	Expression, Operator, Value string
	Disabled                    bool
}

type Auth struct {
	Type, Username, Password, Token, Key, Value, Placement string
}

func parseAuth(n yaml.Node) Auth {
	var a Auth
	switch n.Kind {
	case yaml.ScalarNode:
		a.Type = n.Value
	case yaml.MappingNode:
		n.Decode(&a)
	default:
		a.Type = "inherit"
	}
	return a
}

// Block is the part shared by the collection root, a folder and a request.
type Block struct {
	Variables  []Var       `yaml:"variables"`
	Headers    []KV        `yaml:"headers"`
	Scripts    []Script    `yaml:"scripts"`
	Assertions []Assertion `yaml:"assertions"`
	Auth       yaml.Node   `yaml:"auth"`
}

type File struct {
	Info struct {
		Name, Type string
	} `yaml:"info"`
	HTTP struct {
		Method  string `yaml:"method"`
		URL     string `yaml:"url"`
		Headers []KV   `yaml:"headers"`
		Params  []KV   `yaml:"params"`
		Body    struct {
			Type string    `yaml:"type"`
			Data yaml.Node `yaml:"data"`
		} `yaml:"body"`
		Auth yaml.Node `yaml:"auth"`
	} `yaml:"http"`
	Runtime  Block `yaml:"runtime"` // request files
	Request  Block `yaml:"request"` // opencollection.yml and folder.yml
	Settings struct {
		Timeout int `yaml:"timeout"`
	} `yaml:"settings"`
}

func load(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f File
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}

func findRoot(dir string) (string, error) {
	dir, _ = filepath.Abs(dir)
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "opencollection.yml")); err == nil {
			return d, nil
		}
		if d == filepath.Dir(d) {
			return "", fmt.Errorf("no collection here: no opencollection.yml in %s or any parent. Use -C <dir>", dir)
		}
	}
}

// Resolved is one request plus the folder files between it and the root. Nothing else is read.
type Resolved struct {
	Rel     string
	File    *File
	Folders []*File
}

func resolve(root, rel string) (*Resolved, error) {
	rel = strings.TrimSuffix(filepath.ToSlash(rel), ".yml")
	f, err := load(filepath.Join(root, rel+".yml"))
	if err != nil {
		return nil, err
	}
	r := &Resolved{Rel: rel, File: f}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		if ff, err := load(filepath.Join(root, filepath.Join(parts[:i]...), "folder.yml")); err == nil {
			r.Folders = append(r.Folders, ff)
		}
	}
	return r, nil
}

// requests lists request paths under dir (relative to root), in name order.
func requests(root, dir string) []string {
	var out []string
	filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		n := d.Name()
		if d.IsDir() && (n == "environments" || n == "node_modules" || strings.HasPrefix(n, ".")) && p != root {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(n, ".yml") && n != "folder.yml" && n != "opencollection.yml" {
			rel, _ := filepath.Rel(root, p)
			out = append(out, strings.TrimSuffix(filepath.ToSlash(rel), ".yml"))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func envNames(root string) []string {
	var out []string
	es, _ := os.ReadDir(filepath.Join(root, "environments"))
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".yml") {
			out = append(out, strings.TrimSuffix(e.Name(), ".yml"))
		}
	}
	return out
}
