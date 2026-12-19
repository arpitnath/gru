package session

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	lockWait  = 2 * time.Second
	lockStale = 10 * time.Second
)

// lock takes the session's lock file, waiting a short time for another call to finish. A lock older than
// lockStale was left behind by a call that died, and is taken over.
func (s *Store) lock() (unlock func(), err error) {
	path := filepath.Join(s.dir, s.name+".lock")
	deadline := time.Now().Add(lockWait)
	for {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			file.Close()
			return func() { os.Remove(path) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > lockStale {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("session %q is in use by another gru call and did not become free within %v", s.name, lockWait)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
