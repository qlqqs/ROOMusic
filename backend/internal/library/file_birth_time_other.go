//go:build !linux

package library

import (
	"os"
	"time"
)

func fileBirthTime(_ string, info os.FileInfo) time.Time {
	return info.ModTime().UTC().Truncate(time.Microsecond)
}
