package main

// artex-cc emergency-stop on|off|status (fork addition, package estop). Writes the same state
// file the running server, the recording proxy and the launcher read, so it works from a shell
// in the artex container even when the dashboard is unreachable:
//
//	docker exec artex-cc-artex-1 artex-cc emergency-stop on --reason "target fought back"

import (
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/SREsAreHumanToo/ARTEX-CC/estop"
)

func cmdEmergencyStop(args []string) {
	os.Exit(runEmergencyStop(args, os.Stdout, os.Stderr))
}

func defaultDataDir() string {
	if st, err := os.Stat("/app/data"); err == nil && st.IsDir() {
		return "/app/data"
	}
	return "."
}

func runEmergencyStop(args []string, stdout, stderr io.Writer) int {
	usage := func() {
		fmt.Fprintln(stderr, "usage: artex-cc emergency-stop on [--reason TEXT] | off | status   [--data DIR]")
		fmt.Fprintln(stderr, "  on      the proxy refuses all target traffic, work tools are refused, new runs are refused,")
		fmt.Fprintln(stderr, "          and the launcher pauses every run box and the shared runner")
		fmt.Fprintln(stderr, "  off     lift it (paused runs stay paused until resumed one by one)")
	}
	if len(args) == 0 {
		usage()
		return 1
	}
	cmd := args[0]
	fs := flag.NewFlagSet("emergency-stop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", defaultDataDir(), "data directory of the running server")
	reason := fs.String("reason", "", "why (shown to agents and on the dashboard)")
	if err := fs.Parse(args[1:]); err != nil {
		return 1
	}
	switch cmd {
	case "status":
	case "on", "off":
		s := estop.State{Active: cmd == "on", Reason: *reason, By: "command line"}
		if cmd == "off" {
			s.Reason = ""
		}
		if err := estop.Write(*dataDir, s); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	case "-h", "--help", "help":
		usage()
		return 0
	default:
		usage()
		return 1
	}
	s := estop.Read(*dataDir)
	if !s.Active {
		fmt.Fprintln(stdout, "emergency stop: OFF")
		return 0
	}
	fmt.Fprintf(stdout, "emergency stop: ON since %s", s.Since.Local().Format(time.DateTime))
	if s.By != "" {
		fmt.Fprintf(stdout, " (by %s)", s.By)
	}
	if s.Reason != "" {
		fmt.Fprintf(stdout, ": %s", s.Reason)
	}
	fmt.Fprintln(stdout)
	return 0
}
