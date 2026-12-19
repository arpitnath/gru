package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arpitnath/gru/internal/model"
)

func clean(path string) string {
	path = strings.ReplaceAll(path, `\`, "/")
	return strings.TrimSuffix(strings.Trim(path, "/"), ".yml")
}

func (w *Workspace) item(rel string, kind model.Kind) (model.Item, error) {
	file := filepath.Join(w.Root, filepath.FromSlash(rel))
	raw, err := w.readFile(file)
	if err != nil {
		return model.Item{}, err
	}
	item, err := parse(raw, kind)
	if err != nil {
		return model.Item{}, model.Problemf(model.Refused, "%s is not valid: %v", rel, err)
	}
	item.Source = file
	return item, nil
}

// Collection reads the collection's root file. A detached workspace has none, and gets an empty one.
func (w *Workspace) Collection() (model.Item, error) {
	item, err := w.item(rootFile, model.CollectionItem)
	if errors.Is(err, fs.ErrNotExist) {
		return model.Item{Kind: model.CollectionItem}, nil
	}
	return item, err
}

func (w *Workspace) IsFolder(path string) bool {
	info, err := os.Stat(filepath.Join(w.Root, filepath.FromSlash(clean(path))))
	return err == nil && info.IsDir()
}

// Request reads one request and the folder files above it, outermost first.
func (w *Workspace) Request(path string) (model.Item, []model.Item, error) {
	path = clean(path)
	request, err := w.item(path+".yml", model.RequestItem)
	if errors.Is(err, fs.ErrNotExist) {
		return model.Item{}, nil, w.noSuchRequest(path)
	}
	if err != nil {
		return model.Item{}, nil, err
	}
	request.Path = path

	var folders []model.Item
	parts := strings.Split(path, "/")
	for i := 1; i < len(parts); i++ {
		folder, err := w.item(strings.Join(parts[:i], "/")+"/folder.yml", model.FolderItem)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return model.Item{}, nil, err
		}
		folders = append(folders, folder)
	}
	return request, folders, nil
}

func (w *Workspace) noSuchRequest(path string) error {
	all, _ := w.requestPaths("")
	want := strings.ToLower(filepath.Base(path))
	var near []string
	for _, p := range all {
		if strings.Contains(strings.ToLower(p), want) && len(near) < 5 {
			near = append(near, p)
		}
	}
	p := model.Problemf(model.NotFound, "request %q not found", path)
	if len(near) > 0 {
		return p.WithFix("Close matches: %s", strings.Join(near, ", "))
	}
	return p.WithFix("List requests with: gru find")
}

// Environment reads one environment by name.
func (w *Workspace) Environment(name string) (model.Item, error) {
	item, err := w.item("environments/"+name+".yml", model.EnvironmentItem)
	if errors.Is(err, fs.ErrNotExist) {
		return model.Item{}, model.Problemf(model.NotFound, "environment %q not found", name).
			WithFix("Environments: %s", strings.Join(w.EnvironmentNames(), ", "))
	}
	return item, err
}

func (w *Workspace) EnvironmentNames() []string {
	entries, _ := os.ReadDir(filepath.Join(w.Root, "environments"))
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".yml"); ok {
			names = append(names, name)
		}
	}
	return names
}

func (w *Workspace) requestPaths(under string) ([]string, error) {
	var paths []string
	start := filepath.Join(w.Root, filepath.FromSlash(clean(under)))
	err := filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != w.Root && (name == "environments" || name == "node_modules" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".yml") && name != "folder.yml" && name != rootFile {
			rel, _ := filepath.Rel(w.Root, p)
			paths = append(paths, clean(filepath.ToSlash(rel)))
		}
		return nil
	})
	return paths, err
}

// Requests lists the request paths under a folder, in the order Bruno runs them: by sequence, then by name.
func (w *Workspace) Requests(under string) ([]string, error) {
	paths, err := w.requestPaths(under)
	if err != nil {
		return nil, err
	}
	seq := map[string]float64{}
	for _, p := range paths {
		if item, err := w.item(p+".yml", model.RequestItem); err == nil {
			seq[p] = item.Seq
		}
	}
	slices.SortStableFunc(paths, func(a, b string) int {
		if da, db := filepath.Dir(a), filepath.Dir(b); da != db {
			return strings.Compare(da, db)
		}
		if seq[a] != seq[b] {
			if seq[a] < seq[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	return paths, nil
}
