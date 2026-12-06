//go:build !linux

package api

import (
	"errors"
	"os"
	"os/exec"
)

// Model logins from the web page need Linux (the container); other builds refuse them.
func startPTY(*exec.Cmd) (*os.File, error) {
	return nil, errors.New("model logins from the web page need the Linux container")
}
