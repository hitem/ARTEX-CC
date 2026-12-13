package traffic

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SREsAreHumanToo/ARTEX-CC/estop"
	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

// Not parallel: the emergency stop is process-wide. Parallel tests in this package only resume
// after the sequential ones have finished, so they never see it on.
func TestEmergencyStopRefusesEverything(t *testing.T) {
	estop.Configure(t.TempDir())
	defer estop.Configure("")
	tr := &Traffic{dest: newDestGuard("")}

	pub := func() *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://93.184.215.14/", nil)
		req.RemoteAddr = "127.0.0.1:50000"
		return req
	}
	if ok, err := tr.authorizeAndGuard(httptest.NewRecorder(), pub()); !ok {
		t.Fatalf("switch off: public target refused: %v", err)
	}

	if _, err := estop.Set(true, "self-test", "test"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	ok, err := tr.authorizeAndGuard(rec, pub())
	if ok || !errors.Is(err, errEmergencyStop) {
		t.Fatalf("switch on: want refusal, got ok=%v err=%v", ok, err)
	}
	if rec.Code != http.StatusForbidden || rec.Header().Get("X-Artex-Blocked") != estop.BlockedHeader ||
		!strings.Contains(rec.Body.String(), "self-test") {
		t.Fatalf("switch on: got %d %v %q", rec.Code, rec.Header(), rec.Body.String())
	}

	// Inside an intercepted tunnel too, even with no other guard configured.
	f := &mproxy.Flow{Request: &mproxy.Request{Method: http.MethodGet, URL: pub().URL}}
	if !(&Traffic{}).guardFlow(f) || f.Response == nil || f.Response.StatusCode != http.StatusForbidden {
		t.Fatalf("switch on: tunnel flow not refused: %+v", f.Response)
	}

	if _, err := estop.Set(false, "", "test"); err != nil {
		t.Fatal(err)
	}
	if ok, err := tr.authorizeAndGuard(httptest.NewRecorder(), pub()); !ok {
		t.Fatalf("switch off again: public target refused: %v", err)
	}
}
