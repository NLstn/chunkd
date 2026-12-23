//go:build linux

package minecraft

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"io/fs"
	"os"
	"path"
	"syscall"
)

func regularWorldFile(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && ok && st.Nlink == 1
}
func exchangeWorld(a, b string) error {
	return unix.Renameat2(unix.AT_FDCWD, a, unix.AT_FDCWD, b, unix.RENAME_EXCHANGE)
}

func renameWorldNoReplace(root *os.Root, old, new string) error {
	from, err := root.Open(path.Dir(old))
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := root.Open(path.Dir(new))
	if err != nil {
		return err
	}
	defer to.Close()
	if err = unix.Renameat2(int(from.Fd()), path.Base(old), int(to.Fd()), path.Base(new), unix.RENAME_NOREPLACE); errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("%w: destination exists", ErrConflict)
	}
	return err
}

func freeBackupBytes(root *os.Root) (int64, error) {
	f, err := root.Open(".")
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var stats unix.Statfs_t
	if err := unix.Fstatfs(int(f.Fd()), &stats); err != nil {
		return 0, err
	}
	free := uint64(stats.Bavail) * uint64(stats.Bsize)
	const reserve = 16 << 20
	if free <= reserve {
		return 0, nil
	}
	if free > 1<<50 {
		return 1 << 50, nil
	}
	return int64(free - reserve), nil
}
