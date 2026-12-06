package api

import (
	"strings"
	"testing"
)

func TestRedactTokens(t *testing.T) {
	in := "env: CLAUDE_CODE_OAUTH_TOKEN=sk-ant-oat01-ABCDEFGHIJKLMNOPQRSTUVWX " + // leakcheck:allow (fake test value)
		"gho_ABCDEFGHIJKLMNOPQRSTUVWXYZ012345 sk-proj-ABCDEFGHIJKLMNOPQRSTUVWXYZ012345 " + // leakcheck:allow (fake test value)
		"artexrun_ABCDEFGHIJKL Authorization: Bearer ABCDEFGHIJKLMNOP http://user:pass@example.com/ " +
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.ABCDEFGHIJKLMNOP"
	out := redactTokens(in)
	for _, leak := range []string{"ABCDEFGHIJ", "user:pass", "eyJhbGci"} {
		if strings.Contains(out, leak) {
			t.Fatalf("%q left in %q", leak, out)
		}
	}
	if keep := "nuclei -l targets.txt -rl 5"; redactTokens(keep) != keep {
		t.Fatalf("changed an ordinary command: %q", redactTokens(keep))
	}
}
