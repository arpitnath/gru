// Package workspace finds a collection and reads only the files one request needs.
package workspace

import (
	"os"
	"path/filepath"

	"github.com/arpitnath/gru/internal/model"
)

const rootFile = "opencollection.yml"

type Workspace struct {
	Root     string
	readFile func(string) ([]byte, error)
}

// Open finds the collection that holds dir, looking in dir and then in each folder above it.
func Open(dir string) (*Workspace, error) {
	start, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for d := start; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, rootFile)); err == nil {
			return &Workspace{Root: d, readFile: os.ReadFile}, nil
		}
		if d == filepath.Dir(d) {
			return nil, model.Problemf(model.NotFound, "no collection here: no %s in %s or any folder above it", rootFile, start).
				WithFix("Point at one with -C <folder>")
		}
	}
}

// Detached is a workspace for a folder that is not a collection, so an ad hoc request can still be recorded.
func Detached(dir string) (*Workspace, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return &Workspace{Root: root, readFile: os.ReadFile}, nil
}
