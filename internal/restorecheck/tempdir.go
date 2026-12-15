package restorecheck

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const tempPrefix = "autoship-restore-check-"

// tempDir makes a folder for one restored copy, readable by this user only,
// and returns how to remove it. It first removes what a killed run left: each
// folder in use holds a lock, which ends with its process.
func tempDir() (dir string, remove func() error, err error) {
	old, _ := filepath.Glob(filepath.Join(os.TempDir(), tempPrefix+"*"))
	for _, d := range old {
		// A very new one may belong to a run that is about to lock it.
		if info, err := os.Lstat(d); err != nil || !info.IsDir() || time.Since(info.ModTime()) < time.Minute {
			continue
		}
		if f, err := lock(d); err == nil {
			os.RemoveAll(d)
			f.Close()
		}
	}

	if dir, err = os.MkdirTemp("", tempPrefix); err != nil {
		return "", nil, errors.New("no temporary folder could be made")
	}
	f, err := lock(dir)
	if err != nil {
		os.RemoveAll(dir)
		return "", nil, errors.New("the temporary folder could not be locked")
	}
	return dir, func() error {
		defer f.Close()
		if os.RemoveAll(dir) != nil {
			return errors.New("the restored copy could not be deleted")
		}
		return nil
	}, nil
}

func lock(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
