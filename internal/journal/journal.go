// Package journal records every exchange in plain files, so any detail can be recalled without a new request.
package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/arpitnath/gru/internal/model"
)

const defaultKeep = 500

type Journal struct {
	dir   string
	keep  int
	first int
	// last is the highest id this process has written, so the next one needs no look at the folder.
	last int
	// cache is the index as read once by this process, with its own writes added.
	cache  []Line
	loaded bool
}

// Open returns the journal of the collection at root. Nothing is created until the first write.
func Open(root string) *Journal {
	return &Journal{dir: filepath.Join(root, ".gru", "journal"), keep: defaultKeep}
}

func (j *Journal) exchangeFile(id int) string {
	return filepath.Join(j.dir, "r", fmt.Sprintf("%06d.json", id))
}

func (j *Journal) bodyFile(id int) string {
	return filepath.Join(j.dir, "r", fmt.Sprintf("%06d.body", id))
}

func (j *Journal) prepare() error {
	if err := os.MkdirAll(filepath.Join(j.dir, "r"), 0o700); err != nil {
		return err
	}
	ignore := filepath.Join(filepath.Dir(j.dir), ".gitignore")
	if _, err := os.Stat(ignore); errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(ignore, []byte("*\n"), 0o600)
	}
	return nil
}

// Write records an exchange and its response body under the next free id, and sets ex.ID.
func (j *Journal) Write(ex *model.Exchange, body []byte) error {
	if err := j.prepare(); err != nil {
		return err
	}
	if ex.Time.IsZero() {
		ex.Time = time.Now().UTC()
	}
	if body != nil {
		sum := sha256.Sum256(body)
		ex.Response.BodyHash, ex.Response.Size = hex.EncodeToString(sum[:8]), len(body)
	}

	file, err := j.claim(ex)
	if err != nil {
		return err
	}
	if j.first == 0 {
		j.first = ex.ID
	}
	ex.Run = j.first
	record, err := json.Marshal(ex)
	if err != nil {
		return err
	}
	if _, err := file.Write(record); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if body != nil {
		if err := os.WriteFile(j.bodyFile(ex.ID), body, 0o600); err != nil {
			return err
		}
	}
	if err := j.appendLine(lineOf(*ex)); err != nil {
		return err
	}
	// Pruning lists the whole folder, so it is done now and then, not on every write.
	if ex.ID%max(1, j.keep/8) == 0 {
		return j.prune()
	}
	return nil
}

// nextID is where to start looking for a free id: after this process's last write, or after the last line
// of the index, or, when there is no usable index, after the highest file in the folder.
func (j *Journal) nextID() int {
	if j.last > 0 {
		return j.last + 1
	}
	if id := j.lastIndexed(); id > 0 {
		return id + 1
	}
	return j.LastID() + 1
}

// claim takes the next id by creating its file. Another gru writing at the same moment takes a different one.
func (j *Journal) claim(ex *model.Exchange) (*os.File, error) {
	for id := j.nextID(); ; id++ {
		file, err := os.OpenFile(j.exchangeFile(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ex.ID, j.last = id, id
		return file, nil
	}
}

func (j *Journal) ids() []int {
	entries, _ := os.ReadDir(filepath.Join(j.dir, "r"))
	var ids []int
	for _, e := range entries {
		var id int
		if _, err := fmt.Sscanf(e.Name(), "%06d.json", &id); err == nil && filepath.Ext(e.Name()) == ".json" {
			ids = append(ids, id)
		}
	}
	return ids
}

func (j *Journal) LastID() int {
	ids := j.ids()
	if len(ids) == 0 {
		return 0
	}
	return ids[len(ids)-1]
}

func (j *Journal) missing(id int) error {
	ids := j.ids()
	if len(ids) == 0 {
		return model.Problemf(model.NotFound, "no exchange r%d: nothing has been recorded in this collection yet", id)
	}
	return model.Problemf(model.NotFound, "no exchange r%d", id).WithFix("Kept: r%d to r%d", ids[0], ids[len(ids)-1])
}

func (j *Journal) Exchange(id int) (model.Exchange, error) {
	var ex model.Exchange
	raw, err := os.ReadFile(j.exchangeFile(id))
	if err != nil {
		return ex, j.missing(id)
	}
	return ex, json.Unmarshal(raw, &ex)
}

func (j *Journal) Body(id int) ([]byte, error) {
	if _, err := os.Stat(j.exchangeFile(id)); err != nil {
		return nil, j.missing(id)
	}
	body, err := os.ReadFile(j.bodyFile(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return body, err
}

// prune removes the oldest exchanges beyond the limit, never one written by this process.
func (j *Journal) prune() error {
	ids := j.ids()
	removed := false
	for len(ids) > j.keep && ids[0] < j.first {
		os.Remove(j.exchangeFile(ids[0]))
		os.Remove(j.bodyFile(ids[0]))
		ids, removed = ids[1:], true
	}
	if removed {
		return j.Rebuild()
	}
	return nil
}
