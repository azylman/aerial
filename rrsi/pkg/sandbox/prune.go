package sandbox

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

const elfMagic = "\x7fELF"

// PruneELFBinaries walks dir and removes regular files whose first 4 bytes
// match the ELF magic header, leaving directories, symlinks, and non-ELF
// files intact. It returns (0, nil) if dir is empty or does not exist.
func PruneELFBinaries(dir string) (removed int, retErr error) {
	if strings.TrimSpace(dir) == "" {
		return 0, nil
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	defer closeChecked(root, &retErr)

	err = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		isELF, checkErr := isELFFile(root, rel)
		if checkErr != nil {
			return checkErr
		}
		if !isELF {
			return nil
		}
		if removeErr := root.Remove(rel); removeErr != nil {
			return removeErr
		}
		removed++
		return nil
	})
	return removed, err
}

func isELFFile(root *os.Root, rel string) (isELF bool, retErr error) {
	f, err := root.Open(rel)
	if err != nil {
		return false, err
	}
	defer closeChecked(f, &retErr)

	var magic [4]byte
	n, err := io.ReadFull(f, magic[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false, err
	}
	return n == len(elfMagic) && string(magic[:]) == elfMagic, nil
}

func closeChecked(c io.Closer, dst *error) {
	if err := c.Close(); err != nil && *dst == nil {
		*dst = err
	}
}
