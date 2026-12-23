//go:build !linux

package minecraft

import (
	"fmt"
	"io/fs"
	"os"
)

func regularWorldFile(info fs.FileInfo) bool { return info.Mode().IsRegular() }
func exchangeWorld(a, b string) error        { return fmt.Errorf("atomic restore requires Linux") }

func renameWorldNoReplace(_ *os.Root, _, _ string) error {
	return fmt.Errorf("atomic rename requires Linux")
}

func freeBackupBytes(root *os.Root) (int64, error) {
	return 0, fmt.Errorf("backup disk capacity checks require Linux")
}
