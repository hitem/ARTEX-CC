package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func planAPI(t *testing.T) *API {
	t.Helper()
	a := &API{authRequired: true}
	WithDataDir(t.TempDir())(a)
	WithPlanUsageToken("s3cret-token")(a)
	return a
}

func planDo(t *testing.T, h http.Handler, method, body, bearer string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/usage/plan", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestPlanUsageBearerOnlyForReports(t *testing.T) {
	t.Parallel()
	a := planAPI(t)
	h := a.Handler()
	good := `{"source":"claude-cli","model":"Opus 5.5","five_hour":{"used_percentage":42.5,"resets_at":1800000000},"seven_day":{"used_percentage":18},"month":{"used_percentage":30},"detail":"210 of 300 left"}`

	if code, _ := planDo(t, h, http.MethodPost, good, ""); code != http.StatusUnauthorized {
		t.Fatalf("report without token: %d, want 401", code)
	}
	if code, _ := planDo(t, h, http.MethodPost, good, "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("report with a wrong token: %d, want 401", code)
	}
	if code, body := planDo(t, h, http.MethodPost, good, "s3cret-token"); code != http.StatusOK {
		t.Fatalf("report with the token: %d %s", code, body)
	}
	// the token opens nothing else: not even reading the reports back
	if code, _ := planDo(t, h, http.MethodGet, "", "s3cret-token"); code != http.StatusUnauthorized {
		t.Fatalf("GET with the bearer: %d, want 401 (web session only)", code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/findings", nil)
	req.Header.Set("Authorization", "Bearer s3cret-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("other route with the bearer: %d, want 401", rec.Code)
	}

	// stored and returned (handler called directly, as a logged-in session would reach it)
	rec = httptest.NewRecorder()
	a.handlePlanUsageGet(rec, httptest.NewRequest(http.MethodGet, "/api/usage/plan", nil))
	var got []PlanUsage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 1 {
		t.Fatalf("GET: %v %s", err, rec.Body.String())
	}
	if got[0].Source != "claude-cli" || got[0].FiveHour == nil || got[0].FiveHour.UsedPercentage != 42.5 || got[0].ReportedAt == 0 ||
		got[0].Month == nil || got[0].Month.UsedPercentage != 30 || got[0].Detail == "" {
		t.Fatalf("stored report: %+v", got[0])
	}
}

func TestPlanUsageValidation(t *testing.T) {
	t.Parallel()
	h := planAPI(t).Handler()
	for _, body := range []string{
		`{"source":""}`,
		`{"source":"Bad Source!"}`,
		`{"source":"x","five_hour":{"used_percentage":101}}`,
		`{"source":"x","seven_day":{"used_percentage":-1}}`,
		`{"source":"x","session_cost_usd":-5}`,
		`{"source":"x","month":{"used_percentage":120}}`,
		`{"source":"x","detail":"` + strings.Repeat("d", 81) + `"}`,
		`{"source":"x","detail":"line\nbreak"}`,
		`{"source":"x","model":"` + strings.Repeat("m", 65) + `"}`,
		`{"source":"x","pad":"` + strings.Repeat("a", 5000) + `"}`,
	} {
		if code, _ := planDo(t, h, http.MethodPost, body, "s3cret-token"); code != http.StatusBadRequest {
			t.Errorf("%.60s: %d, want 400", body, code)
		}
	}
}

func TestPlanUsageNoTokenConfigured(t *testing.T) {
	t.Parallel()
	a := &API{authRequired: true}
	WithDataDir(t.TempDir())(a)
	if code, _ := planDo(t, a.Handler(), http.MethodPost, `{"source":"x"}`, ""); code != http.StatusUnauthorized {
		t.Fatalf("no token configured, no session: %d, want 401", code)
	}
	if a.planUsageBearer(httptest.NewRequest(http.MethodPost, "/api/usage/plan", nil)) {
		t.Fatal("an empty token must never match")
	}
}
