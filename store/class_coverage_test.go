package store

import (
	"reflect"
	"sort"
	"testing"
)

func dimKeys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestClassDimsIn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text string
		want []string
	}{
		{"", []string{}},
		{"Tested login form for SQL injection, nothing found", []string{"auth", "injection"}},
		{"sql-injection on /search", []string{"injection"}},
		{"sql_injection", []string{"injection"}},
		{"Reviewed the source code of the page", []string{}}, // "rce" must not hit "source"
		{"IDOR on /api/orders/{id}", []string{"authz"}},
		{"missing-security-headers", []string{"exposure"}},
		{"Reflected XSS in q parameter", []string{"xss"}},
		{"open redirect via next=", []string{"ssrf"}},
		{"file upload accepts .php", []string{"files"}},
		{"TLS 1.0 enabled; DMARC p=none", []string{"service"}},
		{"CSRF token not checked", []string{"logic"}},
		{"auth", []string{"auth"}},
	}
	for _, tt := range tests {
		got := dimKeys(classDimsIn(tt.text))
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("classDimsIn(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestClassHostOf(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"https://App.Example.com:8443/login?x=1": "app.example.com",
		"app.example.com/login":                  "app.example.com",
		"app.example.com:443":                    "app.example.com",
		"GET https://example.com/api":            "example.com",
		"203.0.113.5":                            "203.0.113.5",
		"example.com.":                           "example.com",
		"":                                       "",
	}
	for in, want := range tests {
		if got := classHostOf(in); got != want {
			t.Errorf("classHostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClassApplicable(t *testing.T) {
	t.Parallel()
	code := 200
	web := Asset{Type: AssetSubdomain, Domain: "www.example.com", StatusCode: &code}
	if got := classApplicable(web, nil); !reflect.DeepEqual(got, classWebDims) {
		t.Errorf("web subdomain dims = %v", got)
	}
	bare := Asset{Type: AssetSubdomain, Domain: "mail.example.com"}
	if got := classApplicable(bare, nil); !reflect.DeepEqual(got, classHostDims) {
		t.Errorf("non-web subdomain dims = %v", got)
	}
	if got := classApplicable(bare, map[string]bool{"mail.example.com": true}); !reflect.DeepEqual(got, classWebDims) {
		t.Errorf("subdomain with http service dims = %v", got)
	}
	ssh := Asset{Type: AssetService, ServiceType: "other", URL: "ssh://example.com:22"}
	if got := classApplicable(ssh, nil); !reflect.DeepEqual(got, classServiceDims) {
		t.Errorf("ssh service dims = %v", got)
	}
	if got := classApplicable(Asset{Type: AssetEndpoint}, nil); got != nil {
		t.Errorf("endpoint dims = %v, want none", got)
	}
}
