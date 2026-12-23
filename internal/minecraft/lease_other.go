//go:build !linux

package minecraft

import "os"

// Development hosts without Linux flock inheritance cannot prove release.
func lockWorld(string) (*os.File, string, error) { return nil, "", nil }
