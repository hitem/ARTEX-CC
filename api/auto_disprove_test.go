package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDisproveVerdict(t *testing.T) {
	for body, want := range map[string]string{
		"Verdict: survives\n\nclaim...":                   "survives",
		"## Disprove\n**Verdict:** refuted (control 200)": "refuted",
		"verdict: **Open proof gap**":                     "open proof gap",
		"Retest result: still present":                    "",
		"":                                                "",
	} {
		if got := DisproveVerdict(body); got != want {
			t.Errorf("%q: got %q want %q", body, got, want)
		}
	}
}

func TestDisprovePending(t *testing.T) {
	a := newLaunchAPI(t, &launchStore{}, "launch-tok")
	a.launch.mu.Lock()
	a.loadLaunchesLocked()
	a.launch.reqs["q1"] = &LaunchRequest{ID: "q1", Purpose: "disprove", Status: "queued", FindingIDs: []int64{3, 4}}
	a.launch.reqs["q2"] = &LaunchRequest{ID: "q2", Purpose: "disprove", Status: "done", FindingIDs: []int64{5}}
	a.launch.reqs["q3"] = &LaunchRequest{ID: "q3", Purpose: "retest", Status: "running", FindingIDs: []int64{6}}
	a.launch.mu.Unlock()
	p := a.disprovePending()
	if !p[3] || !p[4] || p[5] || p[6] {
		t.Fatalf("pending: %v", p)
	}
}

func TestAutoDisproveTrigger(t *testing.T) {
	calls := make(chan LaunchRequest, 4)
	old := autoDisproveRun
	autoDisproveRun = func(_ *API, q LaunchRequest) { calls <- q }
	defer func() { autoDisproveRun = old }()

	a := newLaunchAPI(t, &launchStore{}, "launch-tok")
	h := a.Handler()
	modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","model":"claude-sonnet-5-5","secret":"sk-ant-api03-SECRETSECRETSECRET"}`) // leakcheck:allow (fake test value)

	start := func(body string) LaunchRequest {
		t.Helper()
		rec := modelReq(t, h, "POST", "/api/launch", body)
		var q LaunchRequest
		_ = json.Unmarshal(rec.Body.Bytes(), &q)
		if rec.Code != http.StatusCreated {
			t.Fatalf("queue: %d %s", rec.Code, rec.Body)
		}
		var job LaunchJob
		_ = json.Unmarshal(launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok").Body.Bytes(), &job)
		if job.ID != q.ID {
			t.Fatalf("claimed %q, want %q", job.ID, q.ID)
		}
		launcherReq(t, h, "/api/launcher/report", `{"id":"`+q.ID+`","status":"running","run":"20261206-150000-e7-claude"}`, "launch-tok")
		return q
	}
	none := func(why string) {
		t.Helper()
		select {
		case q := <-calls:
			t.Fatalf("%s: auto-disprove ran for %s", why, q.ID)
		case <-time.After(50 * time.Millisecond):
		}
	}

	// asked for, finished by itself: one Disprove pass, not two
	q := start(`{"task_id":7,"auto_disprove":true}`)
	if !q.AutoDisprove {
		t.Fatal("auto_disprove not kept on a full run")
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+q.ID+`","status":"done"}`, "launch-tok")
	select {
	case got := <-calls:
		if got.ID != q.ID || got.TaskID != 7 {
			t.Fatalf("auto-disprove for %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("auto-disprove did not run after the run was done")
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+q.ID+`","status":"done"}`, "launch-tok")
	none("a repeated done report")

	// stopped by the operator: no Disprove pass
	q = start(`{"task_id":7,"auto_disprove":true}`)
	modelReq(t, h, "POST", "/api/launch/"+q.ID+"/stop", "")
	launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+q.ID+`","status":"done"}`, "launch-tok")
	none("a run the operator stopped")

	// not asked for, or failed
	q = start(`{"task_id":7}`)
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+q.ID+`","status":"done"}`, "launch-tok")
	none("a run without auto_disprove")
	q = start(`{"task_id":7,"auto_disprove":true}`)
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+q.ID+`","status":"failed"}`, "launch-tok")
	none("a failed run")

	// focused runs never carry it
	rec := modelReq(t, h, "POST", "/api/launch", `{"task_id":7,"purpose":"retest","auto_disprove":true}`)
	if strings.Contains(rec.Body.String(), `"auto_disprove":true`) {
		t.Fatalf("a retest run kept auto_disprove: %s", rec.Body)
	}
}
