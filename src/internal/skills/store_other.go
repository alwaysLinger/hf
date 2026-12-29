//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package skills

import "os"

func lockStore(*os.Root) (*os.File, error)  { return nil, os.ErrInvalid }
func singleLink(*os.File, os.FileInfo) bool { return false }
func syncStore(*os.Root) error              { return os.ErrInvalid }
