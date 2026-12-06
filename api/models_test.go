package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var testModelKey = bytes.Repeat([]byte{7}, 32)

func modelReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newModelAPI(t *testing.T, key []byte, opts ...Option) (*API, string) {
	t.Helper()
	dir := t.TempDir()
	all := append([]Option{WithDataDir(dir)}, opts...)
	if key != nil {
		all = append(all, WithModelKey(key))
	}
	return New(&mockStore{}, nil, 1, 10, all...), dir
}

func TestModelsNeedKey(t *testing.T) {
	a, _ := newModelAPI(t, nil)
	rec := modelReq(t, a.Handler(), "POST", "/api/models", `{"kind":"anthropic-api","secret":"sk-ant-api03-abcdefghijklmnop"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("without a key: %d %s (want 409)", rec.Code, rec.Body)
	}
}

func TestModelsSecretNeverLeaves(t *testing.T) {
	a, dir := newModelAPI(t, testModelKey)
	h := a.Handler()
	const secret = "sk-ant-api03-SECRETSECRETSECRET" // leakcheck:allow (fake test value)
	rec := modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","name":"Work key","secret":"`+secret+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), `"secret"`) {
		t.Fatalf("create answer carries the secret: %s", rec.Body)
	}
	list := modelReq(t, h, "GET", "/api/models", "")
	if strings.Contains(list.Body.String(), secret) || !strings.Contains(list.Body.String(), `"has_secret":true`) {
		t.Fatalf("list: %s", list.Body)
	}
	if !strings.Contains(list.Body.String(), `"default":true`) {
		t.Fatalf("first model is not the default: %s", list.Body)
	}
	disk, err := os.ReadFile(filepath.Join(dir, modelsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(disk), secret) {
		t.Fatal("models.json holds the key in plain text")
	}
	info, _ := os.Stat(filepath.Join(dir, modelsFile))
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("models.json mode %o", info.Mode().Perm())
	}
	// a key kind without a key, a sign-in kind with a pasted key, and a bad base URL are refused
	for _, body := range []string{
		`{"kind":"openai-api"}`,
		`{"kind":"claude-login","secret":"sk-ant-oat01-xxxxxxxxxxxxxxxxxxxxxxxx"}`,
		`{"kind":"openai-compatible","base_url":"http://user:pw@10.0.0.5:11434/v1","model":"llama3"}`,
		`{"kind":"openai-compatible","base_url":"file:///etc/passwd","model":"llama3"}`,
		`{"kind":"codex-login","base_url":"https://example.com"}`,
	} {
		if rec := modelReq(t, h, "POST", "/api/models", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d (want 400)", body, rec.Code)
		}
	}
}

func TestModelEngagementChoice(t *testing.T) {
	a, _ := newModelAPI(t, testModelKey)
	h := a.Handler()
	var first, second modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"anthropic-api","secret":"sk-ant-api03-aaaaaaaaaaaaaaaa"}`).Body.Bytes(), &first)
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"openai-compatible","base_url":"http://10.1.2.3:11434/v1","model":"llama3.3:70b"}`).Body.Bytes(), &second)
	if second.Exception != "10.1.2.3:11434" {
		t.Fatalf("local model exception = %q", second.Exception)
	}
	if p := a.ModelForTask(5); p == nil || p.ID != first.ID {
		t.Fatalf("default for engagement 5 = %+v", p)
	}
	if rec := modelReq(t, h, "PUT", "/api/models/engagement", `{"task_id":5,"profile_id":"`+second.ID+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("choose: %d %s", rec.Code, rec.Body)
	}
	if p := a.ModelForTask(5); p == nil || p.ID != second.ID {
		t.Fatal("engagement 5 does not use its own choice")
	}
	if p := a.ModelForTask(6); p == nil || p.ID != first.ID {
		t.Fatal("engagement 6 does not use the default")
	}
	modelReq(t, h, "DELETE", "/api/models/"+second.ID, "")
	if p := a.ModelForTask(5); p == nil || p.ID != first.ID {
		t.Fatal("after deleting its model, engagement 5 does not fall back to the default")
	}
}

func TestSignInLinkAndCallback(t *testing.T) {
	claudeOut := []byte("Browser didn't open?\x1b]8;id=a;https://claude.ai/oauth/authorize?code=true&client_id=x&state=s\x07https://claude.ai/oauth/authorize?code=true\x1b]8;;\x07\r\nPaste code here")
	if u := signInURL("claude-login", claudeOut); !strings.HasPrefix(u, "https://claude.ai/oauth/authorize?code=true&client_id=x") {
		t.Fatalf("claude link = %q", u)
	}
	codexOut := []byte("Starting local login server on http://localhost:1455.\r\nIf your browser did not open, navigate to this URL to authenticate:\r\n\r\nhttps://auth.openai.com/oauth/authorize?response_type=code&client_id=app&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback&state=abc\r\n")
	u := signInURL("codex-login", codexOut)
	if callbackPort(u) != "1455" {
		t.Fatalf("codex link %q, port %q", u, callbackPort(u))
	}
	if signInURL("claude-login", []byte("https://claude.ai.example.com/oauth/authorize?x=1")) != "" {
		t.Fatal("lookalike host accepted")
	}
	if signInURL("codex-login", []byte("https://auth.openai.com/other")) != "" {
		t.Fatal("non-authorize link accepted")
	}
	good := "http://localhost:1455/auth/callback?code=abc&state=xyz"
	if target, err := checkCallbackAddress(good, "1455"); err != nil || target != "http://127.0.0.1:1455/auth/callback?code=abc&state=xyz" {
		t.Fatalf("good address: %q %v", target, err)
	}
	for _, bad := range []string{
		"http://localhost:9400/api/models?code=abc",           // another port (artex itself)
		"https://localhost:1455/auth/callback?code=abc",       // scheme
		"http://example.com:1455/auth/callback?code=abc",      // host
		"http://localhost:1455/auth/callback?state=only",      // no code
		"http://user:pw@localhost:1455/auth/callback?code=ab", // credentials
	} {
		if _, err := checkCallbackAddress(bad, "1455"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := checkCallbackAddress(good, ""); err == nil {
		t.Error("accepted an address with no expected port")
	}
}

func TestMaskModelOutput(t *testing.T) {
	out := maskModelOutput("token sk-ant-oat01-ABCDEFGHIJKLMNOPQRSTUV and ghp_ABCDEFGHIJKLMNOPQRSTUV and mine-secret-value", "mine-secret-value")
	if strings.Contains(out, "ABCDEFGH") || strings.Contains(out, "mine-secret") {
		t.Fatalf("not masked: %s", out)
	}
}

// fakeCLI writes a stand-in for a vendor CLI into dir.
func fakeCLI(t *testing.T, dir, name, script string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestClaudeSignInFlow(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("pseudo-terminal sign-in is Linux only")
	}
	bin := fakeCLI(t, t.TempDir(), "claude", `#!/bin/sh
if [ "$1" = setup-token ]; then
  [ -t 0 ] || { echo "not a terminal"; exit 3; }
  printf 'Use the URL below to sign in\r\n\033]8;id=1;https://claude.ai/oauth/authorize?code=true&state=s\007link\033]8;;\007\r\nPaste code here if prompted\r\n'
  read code
  if [ "$code" != "good-code#state" ]; then
    printf 'OAuth error: That code was not accepted. Press Enter to retry\r\n'; sleep 30; exit 1
  fi
  # a TUI redraws its spinner over and over before the token appears (well over the 64 KB buffer)
  i=0; while [ $i -lt 2000 ]; do printf '\033[2K\r* Finishing sign-in %050d' $i; i=$((i+1)); done
  printf '\r\nYour OAuth token: sk-ant-oat01-FAKEFAKEFAKEFAKEFAKEFAKE_1234\r\n' # leakcheck:allow (fake test value)
  sleep 30
fi
if [ "$1" = -p ]; then
  [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ] && [ -z "$ARTEX_MCP_TOKEN" ] && echo OK || echo "no token"
fi
`)
	t.Setenv("ARTEX_MCP_TOKEN", "must-not-reach-the-cli")
	a, _ := newModelAPI(t, testModelKey, WithClaudeBin(bin))
	h := a.Handler()
	var p modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"claude-login"}`).Body.Bytes(), &p)
	if p.ID == "" {
		t.Fatal("create failed")
	}
	rec := modelReq(t, h, "POST", "/api/models/"+p.ID+"/login", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "https://claude.ai/oauth/authorize") || !strings.Contains(rec.Body.String(), `"paste":"code"`) {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	if rec := modelReq(t, h, "POST", "/api/models/"+p.ID+"/login/finish", `{"input":"evil\ncode"}`); rec.Code == http.StatusOK {
		t.Fatal("multi-line input accepted")
	}
	// a code Claude refuses fails at once, with a clear message
	modelReq(t, h, "POST", "/api/models/"+p.ID+"/login", "")
	began := time.Now()
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/login/finish", `{"input":"wrong-code#state"}`)
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "did not accept the code") || time.Since(began) > 10*time.Second {
		t.Fatalf("refused code: %d %s after %s", rec.Code, rec.Body, time.Since(began))
	}
	// the failed attempts ended their sessions; a fresh one works, even after lots of output
	modelReq(t, h, "POST", "/api/models/"+p.ID+"/login", "")
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/login/finish", `{"input":"good-code#state"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"done"`) {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "FAKEFAKE") {
		t.Fatal("token in the answer")
	}
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/test", "")
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test: %s", rec.Body)
	}
	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "artex-model-*"))
	for _, m := range matches {
		if info, err := os.Stat(m); err == nil && info.ModTime().After(time.Now().Add(-60*time.Second)) {
			t.Errorf("throwaway home left behind: %s", m)
		}
	}
}

func TestCodexSignInFlow(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("pseudo-terminal sign-in is Linux only")
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not available for the fake CLI")
	}
	dir := t.TempDir()
	fakeCLI(t, dir, "codex", `#!`+py+` -I
import http.server, os, socket, sys
if sys.argv[1:2] == ["login"]:
    s = socket.socket(); s.bind(("127.0.0.1", 0)); port = s.getsockname()[1]; s.close()
    print("Starting local login server on http://localhost:%d." % port)
    print("navigate to this URL to authenticate:\n\nhttps://auth.openai.com/oauth/authorize?response_type=code&redirect_uri=http%%3A%%2F%%2Flocalhost%%3A%d%%2Fauth%%2Fcallback&state=st" % port, flush=True)
    class H(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            ok = "code=thecode" in self.path and "state=st" in self.path
            self.send_response(200 if ok else 400); self.end_headers()
            if ok:
                with open(os.path.join(os.environ["CODEX_HOME"], "auth.json"), "w") as f:
                    f.write('{"tokens":{"refresh_token":"rt-1"}}')
                raise SystemExit(0)
        def log_message(self, *a): pass
    srv = http.server.HTTPServer(("127.0.0.1", port), H)
    try:
        srv.serve_forever()
    except SystemExit:
        pass
elif sys.argv[1:2] == ["exec"]:
    p = os.path.join(os.environ["CODEX_HOME"], "auth.json")
    if "rt-1" in open(p).read():
        open(p, "w").write('{"tokens":{"refresh_token":"rt-2"}}')
        print("OK")
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	a, _ := newModelAPI(t, testModelKey)
	h := a.Handler()
	var p modelProfileView
	_ = json.Unmarshal(modelReq(t, h, "POST", "/api/models", `{"kind":"codex-login"}`).Body.Bytes(), &p)
	rec := modelReq(t, h, "POST", "/api/models/"+p.ID+"/login", "")
	var lv modelLoginView
	_ = json.Unmarshal(rec.Body.Bytes(), &lv)
	port := callbackPort(lv.URL)
	if rec.Code != http.StatusOK || port == "" || lv.Paste != "address" {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/login/finish", `{"input":"http://localhost:`+port+`/auth/callback?code=thecode&state=st"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body)
	}
	rec = modelReq(t, h, "POST", "/api/models/"+p.ID+"/test", "")
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test: %s", rec.Body)
	}
	// the refreshed sign-in was kept
	stored := a.ModelForTask(1)
	plain, err := a.openModelSecret(stored)
	if err != nil || !strings.Contains(plain, "rt-2") {
		t.Fatalf("refreshed sign-in not stored: %q %v", plain, err)
	}
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
