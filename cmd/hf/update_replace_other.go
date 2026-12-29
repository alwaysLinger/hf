//go:build !linux && !darwin

package main

import (
	"context"
	"errors"
	"os"
)

func checkHFPath(string) error {
	return errors.New("in-place hf updates are supported on Linux and macOS only")
}

func replaceHF(_ context.Context, path, _ string, _ os.FileInfo, _ func(string) error) error {
	return checkHFPath(path)
}
