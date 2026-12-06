package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestRealClaudeSignInRefusal drives the real claude CLI through the sign-in handlers with a
// wrong code. Only runs where ARTEX_REAL_CLI_TEST=1 (inside the container); a diagnostic.
func TestRealClaudeSignInRefusal(t *testing.T) {
	if os.Getenv("ARTEX_REAL_CLI_TEST") != "1" {
		t.Skip("set ARTEX_REAL_CLI_TEST=1 to run against the real claude CLI")
	}
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("no claude")
	}
	a, _ := newModelAPI(t, testModelKey, WithClaudeBin(bin))
	h := a.Handler()
	var p modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"claude-login"}`).Body.Bytes(), &p)
	rec := modelReq(t, h, "POST", "/api/models/"+p.ID+"/login", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	delay, _ := time.ParseDuration(os.Getenv("ARTEX_REAL_CLI_DELAY"))
	if delay == 0 {
		delay = 3 * time.Second
	}
	time.Sleep(delay)
	code := "bogus-code-123#state"
	if os.Getenv("ARTEX_REAL_CLI_LONG") == "1" {
		code = strings.Repeat("Ab3dE", 18) + "#" + strings.Repeat("xY9z", 11)
	}
	began := time.Now()
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/login/finish", `{"input":"`+code+`"}`)
	t.Logf("finish after %s: %d %s", time.Since(began).Round(time.Second), rec.Code, rec.Body)
	if !strings.Contains(rec.Body.String(), "did not accept the code") {
		t.Fatal("the code did not reach claude")
	}
}

// TestRealAddressSignIn drives the real codex / copilot CLI: the sign-in link must come out with
// a loopback callback, and a (wrong) final address must reach the CLI, which then refuses it.
func TestRealAddressSignIn(t *testing.T) {
	if os.Getenv("ARTEX_REAL_CLI_TEST") != "1" {
		t.Skip("set ARTEX_REAL_CLI_TEST=1 to run against the real CLIs")
	}
	for _, kind := range []string{"codex-login", "copilot-login"} {
		t.Run(kind, func(t *testing.T) {
			a, _ := newModelAPI(t, testModelKey)
			h := a.Handler()
			var p modelProfileView
			_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"`+kind+`"}`).Body.Bytes(), &p)
			rec := modelReq(t, h, "POST", "/api/models/"+p.ID+"/login", "")
			var lv modelLoginView
			_ = json.Unmarshal(rec.Body.Bytes(), &lv)
			port := callbackPort(lv.URL)
			t.Logf("start: %d paste=%s port=%s host-ok=%v", rec.Code, lv.Paste, port,
				strings.HasPrefix(lv.URL, "https://auth.openai.com/") || strings.HasPrefix(lv.URL, "https://github.com/"))
			if rec.Code != http.StatusOK {
				t.Fatalf("start failed: %s", maskModelOutput(rec.Body.String()))
			}
			if port == "" {
				t.Fatal("no loopback callback in the sign-in link")
			}
			u, _ := url.Parse(lv.URL)
			ru, _ := url.Parse(u.Query().Get("redirect_uri"))
			state := u.Query().Get("state")
			addr := "http://localhost:" + port + ru.Path + "?code=wrong-code-for-test&state=" + url.QueryEscape(state)
			began := time.Now()
			rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/login/finish", `{"input":"`+addr+`"}`)
			t.Logf("finish after %s: %d %s", time.Since(began).Round(time.Second), rec.Code, maskModelOutput(rec.Body.String()))
			if rec.Code == http.StatusOK {
				t.Fatal("a wrong code was accepted")
			}
			if strings.Contains(rec.Body.String(), "could not hand the address") {
				t.Fatal("the address did not reach the CLI")
			}
		})
	}
}
