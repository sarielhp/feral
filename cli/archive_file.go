package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// lockArchive locks the directory inode, which survives replacing the file.
// It leaves no sidecar that could be mistaken for another exported mailbox.
func lockArchive(path string) (func(), error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX); err != nil {
		_ = d.Close()
		return nil, err
	}
	return func() { _ = d.Close() }, nil
}

// replaceArchive writes and verifies a private file while the caller holds
// lockArchive. The old archive remains usable on every failed write.
func replaceArchive(path string, write func(*os.File) error, verify func(string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".feral-export-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if fi, statErr := os.Stat(path); statErr == nil {
		// Never widen an existing archive's permissions.
		err = f.Chmod(fi.Mode().Perm() & 0600)
	} else if !os.IsNotExist(statErr) {
		err = statErr
	}
	if err == nil {
		err = write(f)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if verify != nil {
		if err := verify(tmp); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace archive %q: %w", path, err)
	}
	return nil
}

func copyExistingArchive(dst *os.File, path string) error {
	src, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	size, err := io.Copy(dst, src)
	if err != nil || size == 0 {
		return err
	}
	var last [1]byte
	if _, readErr := dst.ReadAt(last[:], size-1); readErr != nil {
		return readErr
	}
	if last[0] != '\n' {
		_, err = dst.WriteString("\n")
	}
	return err
}
