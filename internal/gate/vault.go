package gate

import (
	"bufio"
	"os"
	"regexp"
	"slices"
	"strings"
)

const hidden = "***"

// Source is one place a human keeps secret values.
type Source interface {
	Lookup(name string) (string, bool)
}

// Environment is the process environment.
type Environment struct{}

func (Environment) Lookup(name string) (string, bool) { return os.LookupEnv(name) }

// DotEnv is a .env file.
type DotEnv map[string]string

func (d DotEnv) Lookup(name string) (string, bool) {
	v, ok := d[name]
	return v, ok
}

// LoadDotEnv reads NAME=value lines. A file that is missing gives an empty source.
func LoadDotEnv(path string) DotEnv {
	values := DotEnv{}
	file, err := os.Open(path)
	if err != nil {
		return values
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		name, value, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[strings.TrimSpace(name)] = value
	}
	return values
}

// Vault finds secret values where a human put them. It stores nothing; it only remembers, for this run, the
// values it has given out, so they can be hidden in anything shown.
type Vault struct {
	sources []Source
	given   []string
}

func NewVault(sources ...Source) *Vault { return &Vault{sources: sources} }

// Value finds a secret by name, then by the same name in upper case, in each source in order.
func (v *Vault) Value(name string) (string, bool) {
	for _, candidate := range []string{name, strings.ToUpper(name)} {
		for _, source := range v.sources {
			if value, ok := source.Lookup(candidate); ok {
				v.Remember(value)
				return value, true
			}
		}
	}
	return "", false
}

// Remember marks a value as secret, so Mask hides it.
func (v *Vault) Remember(value string) {
	if value != "" && !slices.Contains(v.given, value) {
		v.given = append(v.given, value)
	}
}

// Mask hides every secret value this run has used. All text that is shown passes through here.
func (v *Vault) Mask(text string) string {
	for _, secret := range v.given {
		text = strings.ReplaceAll(text, secret, hidden)
	}
	return text
}

var handle = regexp.MustCompile(`gru-secret\(([^()\s]+)\)`)

// Handle is the stand-in a script sees in place of a secret's value.
func Handle(name string) string { return "gru-secret(" + name + ")" }

// Handles lists the names of the secrets whose handles appear in a text.
func Handles(text string) []string {
	var names []string
	for _, m := range handle.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}
	return names
}

// Redeem replaces each handle in a text. replace is given the secret's name and returns what goes in its place.
func Redeem(text string, replace func(name string) string) string {
	return handle.ReplaceAllStringFunc(text, func(match string) string {
		return replace(handle.FindStringSubmatch(match)[1])
	})
}
