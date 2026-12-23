package minecraft

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Lock the directory itself, so recovery cannot accidentally create a fresh,
// unlocked lockfile. Never LOCK_UN: that would also unlock the child's copy.
func lockWorld(dir string) (*os.File, string, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return nil, "", err
	}
	var stat syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &stat); err != nil {
		f.Close()
		return nil, "", err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, "", errWorldBusy
		}
		return nil, "", err
	}
	return f, fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}
