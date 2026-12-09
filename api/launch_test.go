package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/tools"
)

type launchStore struct {
	mockStore
	scope       []string
	goals       []string
	constraints []string
	creds       []tools.CredentialInput
}

func (s *launchStore) SaveCredential(_ context.Context, _ int64, c tools.CredentialInput) (int64, error) {
	s.creds = append(s.creds, c)
	return int64(len(s.creds)), nil
}

func (s *launchStore) CreateEngagement(context.Context, string, string) (int64, int64, error) {
	return 7, 70, nil
}

func (s *launchStore) AddTaskScope(_ context.Context, task int64, kind, value, _, source string) (bool, error) {
	s.scope = append(s.scope, kind+":"+value+":"+source)
	return false, nil
}

func (s *launchStore) AddGoals(_ context.Context, _ int64, g []tools.GoalInput, _ bool) (*tools.GoalsResult, error) {
	for _, x := range g {
		s.goals = append(s.goals, x.Text)
	}
	return &tools.GoalsResult{}, nil
}

func (s *launchStore) AddConstraint(_ context.Context, _ int64, kind, text, _ string) (int64, error) {
	s.constraints = append(s.constraints, kind+":"+text)
	return 1, nil
}

func (s *launchStore) GetEngagement(_ context.Context, id int64) (*tools.EngagementDetail, error) {
	if id == 7 {
		return &tools.EngagementDetail{EngagementSummary: tools.EngagementSummary{ID: 7, ExplorationID: 70}}, nil
	}
	return nil, nil
}

func launcherReq(t *testing.T, h http.Handler, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var switched []int64

func newLaunchAPI(t *testing.T, s tools.Store, token string) *API {
	t.Helper()
	switched = nil
	opts := []Option{WithDataDir(t.TempDir()), WithModelKey(testModelKey),
		WithEngagementSwitcher(func(_ context.Context, id int64) error { switched = append(switched, id); return nil })}
	if token != "" {
		opts = append(opts, WithLauncherToken(token))
	}
	return New(s, nil, 1, 10, opts...)
}

func TestCreateEngagementFromBrowser(t *testing.T) {
	s := &launchStore{}
	a := newLaunchAPI(t, s, "launch-tok")
	h := a.Handler()
	for _, bad := range []string{
		`{"goal":"x","scope":[{"kind":"ip","value":"10.0.0.5"}]}`,
		`{"goal":"x","scope":[{"kind":"cidr","value":"192.168.1.0/24"}]}`,
		`{"goal":"x","scope":[{"kind":"subdomain","value":"app.127.0.0.1.nip.io"}]}`,
		`{"goal":"x","scope":[{"kind":"root_domain","value":"localhost"}]}`,
		`{"goal":"x","scope":[]}`,
		`{"goal":"","scope":[{"kind":"root_domain","value":"example.com"}]}`,
		`{"goal":"x","scope":[{"kind":"url","value":"https://example.com"}]}`,
	} {
		if rec := modelReq(t, h, "POST", "/api/engagements", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d (want 400)", bad, rec.Code)
		}
	}
	var p modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","secret":"sk-ant-api03-aaaaaaaaaaaaaaaa"}`).Body.Bytes(), &p)
	rec := modelReq(t, h, "POST", "/api/engagements", `{"goal":"Web test of example.com","scope":[{"kind":"root_domain","value":"example.com"},{"kind":"ip","value":"203.0.113.10"}],
		"goals":["find auth flaws"],"constraints":[{"type":"deny","text":"no DoS"}],"profile_id":"`+p.ID+`",
		"credentials":[{"type":"login","domain":"app.example.com","username":"tester@example.com","secret":"pw-1"},{"type":"api_key","domain":"api.example.com","secret":"key-1","note":"read only"}]}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"task_id":7`) {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if strings.Join(s.scope, ",") != "root_domain:example.com:manual,ip:203.0.113.10:manual" {
		t.Fatalf("scope = %v (operator scope must be source manual, approved)", s.scope)
	}
	if len(s.goals) != 1 || s.constraints[0] != "deny:no DoS" {
		t.Fatalf("goals %v constraints %v", s.goals, s.constraints)
	}
	if len(s.creds) != 2 || s.creds[0].Username != "tester@example.com" || s.creds[1].Username != "(API key)" ||
		s.creds[1].Note != "[API key] given by the operator: read only" || s.creds[0].Source != "operator" {
		t.Fatalf("credentials = %+v", s.creds)
	}
	if rec := modelReq(t, h, "POST", "/api/engagements", `{"goal":"x","scope":[{"kind":"root_domain","value":"example.com"}],"credentials":[{"type":"cookie","domain":"a","secret":"b"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown credential type: %d", rec.Code)
	}
	if m := a.ModelForTask(7); m == nil || m.ID != p.ID {
		t.Fatal("model choice not stored for the new engagement")
	}
}

func TestLaunchQueueAndLauncher(t *testing.T) {
	s := &launchStore{}
	if rec := modelReq(t, newLaunchAPI(t, s, "").Handler(), "POST", "/api/launch", `{"task_id":7}`); rec.Code != http.StatusConflict {
		t.Fatalf("without a launcher token: %d", rec.Code)
	}
	a := newLaunchAPI(t, s, "launch-tok")
	h := a.Handler()
	if rec := modelReq(t, h, "POST", "/api/launch", `{"task_id":7}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("without a model: %d %s", rec.Code, rec.Body)
	}
	var p modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","model":"claude-sonnet-5-5","secret":"sk-ant-api03-SECRETSECRETSECRET"}`).Body.Bytes(), &p) // leakcheck:allow (fake test value)
	if rec := modelReq(t, h, "POST", "/api/launch", `{"task_id":99}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown engagement: %d", rec.Code)
	}
	rec := modelReq(t, h, "POST", "/api/launch", `{"task_id":7,"minutes":9999,"instructions":"look at the login page"}`)
	var q LaunchRequest
	_ = json.Unmarshal(rec.Body.Bytes(), &q)
	if rec.Code != http.StatusCreated || q.Status != "queued" || q.Minutes != maxLaunchMinutes || q.MaxCommands != 500 {
		t.Fatalf("queue: %d %s", rec.Code, rec.Body)
	}

	// only the launcher's token reaches its routes
	for _, tok := range []string{"", "wrong"} {
		if rec := launcherReq(t, h, "/api/launcher/claim", `{}`, tok); rec.Code != http.StatusUnauthorized {
			t.Fatalf("claim with token %q: %d", tok, rec.Code)
		}
	}
	rec = launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	var job LaunchJob
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if len(switched) != 1 || switched[0] != 7 {
		t.Fatalf("the run did not make its engagement active: %v", switched)
	}
	if job.Action != "start" || job.Runtime != "claude" || job.Model != "claude-sonnet-5-5" || job.Instructions != "look at the login page" || job.Label != "e7-claude" {
		t.Fatalf("claim: %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "SECRET") {
		t.Fatal("the job carries the secret")
	}
	if rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok"); !strings.Contains(rec.Body.String(), `"action":"none"`) {
		t.Fatalf("second claim: %s", rec.Body)
	}
	rec = launcherReq(t, h, "/api/launcher/secret", `{"id":"`+job.ID+`"}`, "launch-tok")
	if !strings.Contains(rec.Body.String(), "SECRETSECRETSECRET") || !strings.Contains(rec.Body.String(), `"secret_kind":"key"`) {
		t.Fatalf("secret: %s", rec.Body)
	}
	if rec := launcherReq(t, h, "/api/launcher/secret", `{"id":"`+job.ID+`"}`, "launch-tok"); rec.Code != http.StatusConflict {
		t.Fatalf("secret handed out twice: %d", rec.Code)
	}
	if rec := launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"running","run":"../../etc"}`, "launch-tok"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad run id accepted: %d", rec.Code)
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"running","run":"20261206-150000-e7-claude"}`, "launch-tok")
	list := modelReq(t, h, "GET", "/api/launch?task=7", "")
	if !strings.Contains(list.Body.String(), `"status":"running"`) || !strings.Contains(list.Body.String(), `"launcher_online":true`) {
		t.Fatalf("list: %s", list.Body)
	}
	if rec := launcherReq(t, h, "/api/launcher/secret-update", `{"id":"`+job.ID+`","secret":"x"}`, "launch-tok"); rec.Code != http.StatusConflict {
		t.Fatalf("a key profile was overwritten by a run: %d", rec.Code)
	}
	modelReq(t, h, "POST", "/api/launch/"+job.ID+"/stop", "")
	rec = launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	if !strings.Contains(rec.Body.String(), `"action":"stop"`) || !strings.Contains(rec.Body.String(), "20261206-150000-e7-claude") {
		t.Fatalf("stop claim: %s", rec.Body)
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"done","message":"collected"}`, "launch-tok")
	if rec := modelReq(t, h, "POST", "/api/launch/"+job.ID+"/stop", ""); rec.Code != http.StatusConflict {
		t.Fatalf("stop after done: %d", rec.Code)
	}
}

func TestLaunchLocalModelException(t *testing.T) {
	a := newLaunchAPI(t, &launchStore{}, "launch-tok")
	h := a.Handler()
	var p modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"openai-compatible","base_url":"http://10.1.2.3:11434/v1","model":"llama3.3:70b"}`).Body.Bytes(), &p)
	modelReq(t, h, "POST", "/api/launch", `{"task_id":7}`)
	rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	if !strings.Contains(rec.Body.String(), `"allow":"10.1.2.3:11434"`) || !strings.Contains(rec.Body.String(), `"runtime":"codex"`) {
		t.Fatalf("local model job: %s", rec.Body)
	}
}

type twoEngStore struct{ launchStore }

func (s *twoEngStore) GetEngagement(_ context.Context, id int64) (*tools.EngagementDetail, error) {
	if id == 7 || id == 8 {
		return &tools.EngagementDetail{EngagementSummary: tools.EngagementSummary{ID: id, ExplorationID: id * 10}}, nil
	}
	return nil, nil
}

func TestLaunchOneActiveEngagement(t *testing.T) {
	t.Setenv("ARTEX_PARALLEL_ENGAGEMENTS", "1")
	a := newLaunchAPI(t, &twoEngStore{}, "launch-tok")
	h := a.Handler()
	modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","secret":"sk-ant-api03-aaaaaaaaaaaaaaaa"}`)
	modelReq(t, h, "POST", "/api/launch", `{"task_id":7}`)
	var job LaunchJob
	_ = json.Unmarshal(launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok").Body.Bytes(), &job)
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"running","run":"20261206-150000-e7-claude"}`, "launch-tok")
	modelReq(t, h, "POST", "/api/launch", `{"task_id":8}`)
	if rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok"); !strings.Contains(rec.Body.String(), `"action":"none"`) {
		t.Fatalf("engagement 8 started while 7 was live: %s", rec.Body)
	}
	if list := modelReq(t, h, "GET", "/api/launch?task=8", ""); !strings.Contains(list.Body.String(), "waiting: 1 other engagement(s) have a live run (limit 1") {
		t.Fatalf("no waiting message: %s", list.Body)
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"done"}`, "launch-tok")
	rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	if !strings.Contains(rec.Body.String(), `"task_id":8`) || len(switched) != 2 || switched[1] != 8 {
		t.Fatalf("engagement 8 did not start after 7 ended: %s %v", rec.Body, switched)
	}
}

func TestLaunchParallelEngagements(t *testing.T) {
	a := newLaunchAPI(t, &twoEngStore{}, "launch-tok")
	h := a.Handler()
	modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","secret":"sk-ant-api03-aaaaaaaaaaaaaaaa"}`)
	modelReq(t, h, "POST", "/api/launch", `{"task_id":7}`)
	var job LaunchJob
	_ = json.Unmarshal(launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok").Body.Bytes(), &job)
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"running","run":"20261206-150000-e7-claude"}`, "launch-tok")
	before := len(switched)
	modelReq(t, h, "POST", "/api/launch", `{"task_id":8}`)
	rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	if !strings.Contains(rec.Body.String(), `"task_id":8`) {
		t.Fatalf("engagement 8 did not start beside 7: %s", rec.Body)
	}
	if len(switched) != before {
		t.Fatalf("a second engagement's run moved the active engagement: %v", switched)
	}
}

func TestLaunchPauseResume(t *testing.T) {
	a := newLaunchAPI(t, &launchStore{}, "launch-tok")
	h := a.Handler()
	modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","secret":"sk-ant-api03-aaaaaaaaaaaaaaaa"}`)
	modelReq(t, h, "POST", "/api/launch", `{"task_id":7}`)
	var job LaunchJob
	_ = json.Unmarshal(launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok").Body.Bytes(), &job)
	if rec := modelReq(t, h, "POST", "/api/launch/"+job.ID+"/pause", ""); rec.Code != http.StatusConflict {
		t.Fatalf("paused a run that was still starting: %d", rec.Code)
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"running","run":"20261206-150000-e7-claude"}`, "launch-tok")
	modelReq(t, h, "POST", "/api/launch/"+job.ID+"/pause", "")
	rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok")
	if !strings.Contains(rec.Body.String(), `"action":"pause"`) || !strings.Contains(rec.Body.String(), "20261206-150000-e7-claude") {
		t.Fatalf("pause claim: %s", rec.Body)
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"paused"}`, "launch-tok")
	if rec := modelReq(t, h, "POST", "/api/launch/"+job.ID+"/pause", ""); rec.Code != http.StatusConflict {
		t.Fatalf("paused twice: %d", rec.Code)
	}
	modelReq(t, h, "POST", "/api/launch/"+job.ID+"/resume", "")
	if rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok"); !strings.Contains(rec.Body.String(), `"action":"resume"`) {
		t.Fatalf("resume claim: %s", rec.Body)
	}
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"paused"}`, "launch-tok")
	// stop works from paused, and a late report does not undo it
	modelReq(t, h, "POST", "/api/launch/"+job.ID+"/stop", "")
	launcherReq(t, h, "/api/launcher/report", `{"id":"`+job.ID+`","status":"running"}`, "launch-tok")
	if rec := launcherReq(t, h, "/api/launcher/claim", `{}`, "launch-tok"); !strings.Contains(rec.Body.String(), `"action":"stop"`) {
		t.Fatalf("stop from paused: %s", rec.Body)
	}
}
