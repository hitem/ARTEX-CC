//go:build !unix

package traffic

import (
	"fmt"
	"os"
)

// Off unix the key has no group or other mode bits to restrict.
const (
	noFollow      = 0
	nonBlock      = 0
	restrictModes = false
)

func checkKeyFile(fi os.FileInfo) error {
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file (%s)", caKeyName, fi.Mode().Type())
	}
	return nil
}

func linkCount(os.FileInfo) uint64 { return 1 }

func keepOwner(*os.File, os.FileInfo) error { return nil }
