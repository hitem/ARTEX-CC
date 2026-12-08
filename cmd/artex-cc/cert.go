package main

import (
	"path/filepath"

	"github.com/SREsAreHumanToo/ARTEX-CC/traffic"
)

func generateCA(dataDir string) (certPath string, err error) {
	return traffic.CreateCA(filepath.Join(dataDir, "traffic"))
}
