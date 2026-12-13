// Package estop is the emergency stop (fork addition): one switch that halts all target-facing
// work at once.
//
// While it is on:
//   - the recording proxy refuses every request with 403 and "X-Artex-Blocked: emergency-stop";
//   - MCP tools that send traffic or start work are refused, and every tool result carries an
//     "ARTEX EMERGENCY STOP" notice (record-keeping tools still work, so agents can save what
//     they did);
//   - the dashboard refuses new runs, and the launcher pauses every run box and the shared runner.
//
// The state is a file, <data>/emergency-stop.json, so the proxy, the API, the MCP server and the
// command line (artex-cc emergency-stop) agree without talking to each other. Turning it off does
// not resume anything by itself: paused runs are resumed one by one by the operator.
package estop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FileName is the state file inside the data directory.
const FileName = "emergency-stop.json"

// BlockedHeader is the X-Artex-Blocked value the proxy answers with.
const BlockedHeader = "emergency-stop"

// NoticeMark starts the notice appended to MCP tool results.
const NoticeMark = "ARTEX EMERGENCY STOP"

// State is the switch as stored on disk.
type State struct {
	Active bool      `json:"active"`
	Reason string    `json:"reason,omitempty"`
	By     string    `json:"by,omitempty"`
	Since  time.Time `json:"since,omitempty"`
}

var (
	mu       sync.Mutex
	dataDir  string
	cached   State
	cachedAt time.Time
)

// cacheFor bounds how stale a reader can be: the proxy checks on every request.
const cacheFor = time.Second

// Configure sets the data directory. Until it is called the switch reads as off.
func Configure(dir string) {
	mu.Lock()
	dataDir, cachedAt = dir, time.Time{}
	mu.Unlock()
}

// Path is the state file's path ("" when not configured).
func Path() string {
	mu.Lock()
	defer mu.Unlock()
	return pathLocked()
}

func pathLocked() string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, FileName)
}

// Read returns the state stored in dir (off when there is no file). A file that exists but
// cannot be read or parsed counts as ON: failing toward stopping is the safe side.
func Read(dir string) State {
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return State{}
	}
	if err != nil {
		return State{Active: true, Reason: "emergency-stop file unreadable: " + err.Error()}
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return State{Active: true, Reason: "emergency-stop file unparsable: " + err.Error()}
	}
	return s
}

// Current returns the configured state, re-read at most once a second.
func Current() State {
	mu.Lock()
	defer mu.Unlock()
	if dataDir == "" {
		return State{}
	}
	if time.Since(cachedAt) < cacheFor {
		return cached
	}
	cached, cachedAt = Read(dataDir), time.Now()
	return cached
}

// Active reports whether the configured switch is on.
func Active() bool { return Current().Active }

// Write stores a state in dir (atomically) and refreshes the cache when dir is the configured one.
func Write(dir string, s State) error {
	if dir == "" {
		return errors.New("emergency stop: no data directory")
	}
	s.Reason = strings.TrimSpace(s.Reason)
	if len(s.Reason) > 300 {
		s.Reason = s.Reason[:300]
	}
	if s.Active && s.Since.IsZero() {
		s.Since = time.Now().UTC()
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".emergency-stop-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, FileName)); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	mu.Lock()
	if dir == dataDir {
		cached, cachedAt = s, time.Now()
	}
	mu.Unlock()
	return nil
}

// Set turns the configured switch on or off.
func Set(active bool, reason, by string) (State, error) {
	mu.Lock()
	dir := dataDir
	mu.Unlock()
	s := State{Active: active, Reason: reason, By: by}
	if !active {
		s.Reason = ""
	}
	return s, Write(dir, s)
}

// Notice is the text appended to MCP tool results while the switch is on.
func Notice(s State) string {
	msg := NoticeMark + ": the operator stopped all target-facing work"
	if s.Reason != "" {
		msg += " (" + s.Reason + ")"
	}
	return msg + ". Do not send any traffic, start intents or run tools against targets. " +
		"Record what you already did (record_fact, report_finding, record_coverage, log_activity), " +
		"release the intents you hold with a resume note, then stop and wait for the operator."
}

// workTools are refused while the switch is on, besides every enrich_* tool: they send traffic
// or start new work. Record-keeping tools stay available.
var workTools = map[string]bool{
	"start_intent": true, "add_intent": true, "traffic_replay": true, "capture_command_output": true,
}

// RefusesTool reports whether the MCP tool name is refused while the switch is on.
func RefusesTool(name string) bool {
	return strings.HasPrefix(name, "enrich_") || workTools[name]
}
