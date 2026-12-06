package traffic

import (
	"net/http"
	"net/url"
	"testing"
)

func recordFrom(t *testing.T, tr *Traffic, client, rawURL string, status int) {
	t.Helper()
	u, _ := url.Parse(rawURL)
	tr.recordViews(
		requestView{method: "GET", url: u, proto: "HTTP/1.1", header: http.Header{}, client: client},
		responseView{status: status, header: http.Header{"Content-Type": {"text/html"}}},
		nil,
	)
}

func TestTagsByClient(t *testing.T) {
	tr := openTestTraffic(t)
	recordFrom(t, tr, "203.0.113.9", "https://before.example.com/", 200) // before a tagger: untagged
	if err := tr.SetTagger(func(ip string) (int64, string) {
		if ip == "203.0.113.5" {
			return 7, "20261206-120000-run-a"
		}
		return 7, ""
	}); err != nil {
		t.Fatal(err)
	}
	recordFrom(t, tr, "203.0.113.5", "https://a.example.com/x", 200)
	recordFrom(t, tr, "203.0.113.5", "https://a.example.com/y", 404)
	recordFrom(t, tr, "203.0.113.5", "https://b.example.com/", 200)
	recordFrom(t, tr, "203.0.113.6", "https://c.example.com/", 500)

	groups, err := tr.TagSummary()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]TagGroup{}
	for _, g := range groups {
		got[g.Run] = g
		if g.Run == "" && g.TaskID == 7 {
			got["task7"] = g
		}
	}
	run := got["20261206-120000-run-a"]
	if run.TaskID != 7 || run.Requests != 3 || run.Hosts != 2 || run.Errors != 1 {
		t.Fatalf("run group = %+v", run)
	}
	if g := got["task7"]; g.Requests != 1 || g.Errors != 1 {
		t.Fatalf("engagement-only group = %+v", g)
	}
	untagged := 0
	for _, g := range groups {
		if g.TaskID == 0 && g.Run == "" {
			untagged = g.Requests
		}
	}
	if untagged != 1 {
		t.Fatalf("untagged = %d, want 1", untagged)
	}

	hosts, err := tr.TaggedHosts(0, "20261206-120000-run-a", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 || hosts[0].Host != "a.example.com" || hosts[0].Requests != 2 || hosts[0].Errors != 1 {
		t.Fatalf("hosts = %+v", hosts)
	}
	byTask, err := tr.TaggedHosts(7, "", 10)
	if err != nil || len(byTask) != 3 {
		t.Fatalf("engagement hosts = %+v, %v", byTask, err)
	}
}

func TestClientIP(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.5:4433": "203.0.113.5",
		"[2001:db8::1]:80": "2001:db8::1",
		"203.0.113.5":      "203.0.113.5",
		"not-an-ip:80":     "",
		"":                 "",
	} {
		if got := clientIP(in); got != want {
			t.Errorf("clientIP(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNilTrafficTagQueries(t *testing.T) {
	var tr *Traffic
	if g, err := tr.TagSummary(); g != nil || err != nil {
		t.Fatal("nil traffic should answer nothing")
	}
	if h, err := tr.TaggedHosts(1, "", 5); h != nil || err != nil {
		t.Fatal("nil traffic should answer nothing")
	}
	if err := tr.SetTagger(nil); err != nil {
		t.Fatal(err)
	}
}
