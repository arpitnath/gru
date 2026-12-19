package runner

import (
	"regexp"
	"slices"

	"github.com/arpitnath/gru/internal/resolver"
)

// Entry is what is known about one request without running it.
type Entry struct {
	Path   string
	Method string
	URL    string
	// Needs are the variables the request refers to, after inheritance.
	Needs []string
	// Sets are the variables it was seen to set in an earlier run, or that its scripts set by name.
	Sets []string
}

var setsByName = regexp.MustCompile("bru\\.set(?:Var|EnvVar|GlobalEnvVar)\\(\\s*[\"'`]([\\w.-]+)[\"'`]")

// Map describes every request in the collection. It is worked out from the files and the Journal each
// time: nothing is sent and no script runs.
// ponytail: no cache file. 86 requests take 6.5 ms; add .gru/map.json when a collection makes find slow.
func (r *Runner) Map() ([]Entry, error) {
	paths, err := r.ws.Requests("")
	if err != nil {
		return nil, err
	}
	seen := r.journal.Sets()
	var entries []Entry
	for _, path := range paths {
		request, folders, err := r.ws.Request(path)
		if err != nil || request.URL == "" {
			continue
		}
		w := &work{request: request, folders: folders}
		if merge(r, w) != nil {
			continue
		}
		sets := slices.Clone(seen[path])
		for _, code := range slices.Concat(request.Before, request.After, request.Tests) {
			for _, match := range setsByName.FindAllStringSubmatch(code, -1) {
				sets = append(sets, match[1])
			}
		}
		slices.Sort(sets)
		entries = append(entries, Entry{Path: path, Method: request.Method, URL: request.URL,
			Needs: resolver.References(&w.plan), Sets: slices.Compact(sets)})
	}
	return entries, nil
}

// SetBy returns the requests that set a variable.
func (r *Runner) SetBy(name string) []string {
	entries, _ := r.Map()
	var paths []string
	for _, e := range entries {
		if slices.Contains(e.Sets, name) {
			paths = append(paths, e.Path)
		}
	}
	return paths
}
