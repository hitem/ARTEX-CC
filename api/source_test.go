package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tarEntry struct {
	name string
	typ  byte
	body string
	mode int64
	link string
}

func makeTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: mode, Size: int64(len(e.body)), Linkname: e.link}
		if e.typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func sourceTestAPI(t *testing.T) (*API, *http.ServeMux, string) {
	t.Helper()
	dir := t.TempDir()
	a := New(nil, nil, 1, 1, WithDataDir(dir))
	mux := http.NewServeMux()
	a.registerSourceRoutes(mux)
	return a, mux, dir
}

func doSource(mux *http.ServeMux, method, url string, body []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, url, bytes.NewReader(body)))
	return rec
}

func TestSourceUploadTarGz(t *testing.T) {
	a, mux, dir := sourceTestAPI(t)
	archive := makeTarGz(t, []tarEntry{
		{name: "proj-abc/", typ: tar.TypeDir},
		{name: "proj-abc/main.go", typ: tar.TypeReg, body: "package main\n"},
		{name: "proj-abc/run.sh", typ: tar.TypeReg, body: "echo hi\n", mode: 0o755},
		{name: "proj-abc/sub/deep.txt", typ: tar.TypeReg, body: "deep"},
		{name: "proj-abc/../escape.txt", typ: tar.TypeReg, body: "x"},
		{name: "/abs.txt", typ: tar.TypeReg, body: "x"},
		{name: "proj-abc/link", typ: tar.TypeSymlink, link: "/etc/passwd"},
		{name: "proj-abc/.git/config", typ: tar.TypeReg, body: "[core]\n\tfsmonitor = evil\n"},
	})
	rec := doSource(mux, "PUT", "/api/source/upload?name=..%2Fmy%20code.tar.gz", archive)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var v SourceVersion
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Files != 3 || v.Upload != "my code.tar.gz" || v.SkippedCount != 4 || len(v.ArchiveSHA256) != 64 {
		t.Fatalf("meta: %+v", v)
	}
	files := filepath.Join(dir, "sources", "1", v.Version, "files")
	if b, err := os.ReadFile(filepath.Join(files, "main.go")); err != nil || string(b) != "package main\n" {
		t.Fatalf("main.go not flattened to the top: %v %q", err, b)
	}
	st, err := os.Stat(filepath.Join(files, "run.sh"))
	if err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("run.sh mode: %v %v", err, st)
	}
	for _, bad := range []string{"link", ".git", "../escape.txt"} {
		if _, err := os.Lstat(filepath.Join(files, bad)); err == nil {
			t.Fatalf("%s must not be unpacked", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "sources", "1", "escape.txt")); err == nil {
		t.Fatal("path traversal escaped the folder")
	}
	man, _ := os.ReadFile(filepath.Join(dir, "sources", "1", v.Version, "manifest.tsv"))
	if !strings.Contains(string(man), "\tsub/deep.txt\n") || strings.Contains(string(man), "proj-abc") {
		t.Fatalf("manifest: %s", man)
	}
	if got := a.SourceSubpath(1); got != "sources/1/"+v.Version+"/files" {
		t.Fatalf("subpath %q", got)
	}
	if a.SourceSubpath(2) != "" {
		t.Fatal("engagement 2 has no source")
	}

	// browse, read, delete
	if rec := doSource(mux, "GET", "/api/source/tree?path=", nil); !strings.Contains(rec.Body.String(), `"sub"`) {
		t.Fatalf("tree: %s", rec.Body.String())
	}
	rec = doSource(mux, "GET", "/api/source/file?path=sub/deep.txt", nil)
	if rec.Body.String() != "deep" || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("file: %q %s", rec.Body.String(), rec.Header().Get("Content-Type"))
	}
	if c := doSource(mux, "GET", "/api/source/file?path=../index.json", nil).Code; c != http.StatusBadRequest {
		t.Fatalf("traversal read: %d", c)
	}
	if c := doSource(mux, "DELETE", "/api/source/file?path=sub", nil).Code; c != http.StatusNoContent {
		t.Fatalf("delete: %d", c)
	}
	if _, err := os.Stat(filepath.Join(files, "sub")); err == nil {
		t.Fatal("sub still there")
	}
	rec = doSource(mux, "GET", "/api/source", nil)
	if !strings.Contains(rec.Body.String(), `"deleted":["sub"]`) {
		t.Fatalf("deletion not noted: %s", rec.Body.String())
	}
	if c := doSource(mux, "DELETE", "/api/source", nil).Code; c != http.StatusNoContent {
		t.Fatalf("delete all: %d", c)
	}
	if a.SourceSubpath(1) != "" {
		t.Fatal("source still current after delete all")
	}
}

func TestSourceUploadZipAndVersions(t *testing.T) {
	a, mux, _ := sourceTestAPI(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("a.txt")
	w.Write([]byte("A"))
	w, _ = zw.Create(`win\path.txt`)
	w.Write([]byte("B"))
	zw.Close()
	first := doSource(mux, "PUT", "/api/source/upload?name=x.zip", buf.Bytes())
	if first.Code != http.StatusCreated {
		t.Fatalf("zip: %d %s", first.Code, first.Body.String())
	}
	var v1 SourceVersion
	json.Unmarshal(first.Body.Bytes(), &v1)
	if v1.Files != 2 {
		t.Fatalf("zip files: %+v", v1)
	}
	if rec := doSource(mux, "GET", "/api/source/file?path=win/path.txt", nil); rec.Body.String() != "B" {
		t.Fatalf("backslash name: %d %q", rec.Code, rec.Body.String())
	}
	second := doSource(mux, "PUT", "/api/source/upload?name=y.tar.gz", makeTarGz(t, []tarEntry{{name: "b.txt", typ: tar.TypeReg, body: "b"}}))
	var v2 SourceVersion
	json.Unmarshal(second.Body.Bytes(), &v2)
	if !strings.HasSuffix(a.SourceSubpath(1), v2.Version+"/files") {
		t.Fatal("newest upload must be current")
	}
	body, _ := json.Marshal(map[string]string{"version": v1.Version})
	if c := doSource(mux, "POST", "/api/source/current", body).Code; c != http.StatusOK {
		t.Fatalf("set current: %d", c)
	}
	if !strings.HasSuffix(a.SourceSubpath(1), v1.Version+"/files") {
		t.Fatal("current not switched")
	}
	if c := doSource(mux, "DELETE", "/api/source/versions/"+v1.Version, nil).Code; c != http.StatusNoContent {
		t.Fatalf("delete version: %d", c)
	}
	if !strings.HasSuffix(a.SourceSubpath(1), v2.Version+"/files") {
		t.Fatal("deleting the current version must fall back to the newest left")
	}
}

func TestSourceRejects(t *testing.T) {
	_, mux, _ := sourceTestAPI(t)
	if c := doSource(mux, "PUT", "/api/source/upload?name=x", []byte("just text, not an archive")).Code; c != http.StatusBadRequest {
		t.Fatalf("not an archive: %d", c)
	}
	if c := doSource(mux, "PUT", "/api/source/upload?name=x", nil).Code; c != http.StatusBadRequest {
		t.Fatalf("empty: %d", c)
	}
	only := makeTarGz(t, []tarEntry{{name: "l", typ: tar.TypeSymlink, link: "/"}})
	if c := doSource(mux, "PUT", "/api/source/upload?name=x", only).Code; c != http.StatusBadRequest {
		t.Fatalf("nothing kept: %d", c)
	}
	if c := doSource(mux, "GET", "/api/source/tree", nil).Code; c != http.StatusNotFound {
		t.Fatalf("tree without source: %d", c)
	}
}

func TestParseRepoLink(t *testing.T) {
	ok := map[string]repoLink{
		"https://github.com/acme/app":             {Kind: "github", Repo: "acme/app"},
		"github.com/acme/app.git":                 {Kind: "github", Repo: "acme/app"},
		"https://github.com/acme/app/tree/dev/x":  {Kind: "github", Repo: "acme/app", Ref: "dev/x"},
		"https://gitlab.com/grp/sub/proj":         {Kind: "gitlab", Repo: "grp/sub/proj"},
		"https://gitlab.com/grp/proj/-/tree/v1.2": {Kind: "gitlab", Repo: "grp/proj", Ref: "v1.2"},
		"https://www.github.com/acme/app/":        {Kind: "github", Repo: "acme/app"},
	}
	for in, want := range ok {
		got, err := parseRepoLink(in)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, bad := range []string{
		"http://github.com/acme/app", "https://example.com/acme/app", "https://github.com/acme",
		"https://user:pw@github.com/acme/app", "https://github.com/acme/app/blob/main/x.go",
		"https://github.com:8443/acme/app", "https://github.com/acme/app?x=1", "file:///etc",
		"https://github.com/ac me/app",
	} {
		if _, err := parseRepoLink(bad); err == nil {
			t.Errorf("%s should be refused", bad)
		}
	}
}

func TestSourceLinkGitHub(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	archive := makeTarGz(t, []tarEntry{{name: "acme-app-0123456/README.md", typ: tar.TypeReg, body: "hello"}})
	var sawToken string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawToken = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/repos/acme/app/commits/main":
			w.Write([]byte(sha))
		case "/repos/acme/app/tarball/" + sha:
			w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = old }()

	a, mux, _ := sourceTestAPI(t)
	a.sources.client = srv.Client()
	body, _ := json.Marshal(map[string]string{"url": "https://github.com/acme/app/tree/main", "token": "tok"})
	rec := doSource(mux, "POST", "/api/source/link", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("link: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "tok") {
		t.Fatal("the token must never be stored or echoed")
	}
	var v SourceVersion
	json.Unmarshal(rec.Body.Bytes(), &v)
	if v.Commit != sha || v.Repo != "acme/app" || v.Ref != "main" || v.Files != 1 || sawToken != "Bearer tok" {
		t.Fatalf("meta %+v token %q", v, sawToken)
	}
	body, _ = json.Marshal(map[string]string{"url": "https://github.com/acme/missing"})
	if rec := doSource(mux, "POST", "/api/source/link", body); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "private repository") {
		t.Fatalf("missing repo: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCleanEntryName(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.txt": "a/b.txt", "./a": "a", `x\y`: "x/y", "../a": "", "/a": "", "C:/a": "", "a/.git/x": "", "a/../../b": "",
	} {
		if got, _ := cleanEntryName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
