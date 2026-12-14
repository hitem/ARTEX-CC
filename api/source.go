package api

// Fork addition: an engagement's source code (white-box material).
//
// The operator gives an engagement its source, from a GitHub or GitLab link or an uploaded
// .zip/.tar.gz. ARTEX unpacks it into the data volume as data only: no symlinks, no paths that
// leave the folder, no executable bits, no .git folder (its config can run commands), with size
// and file-count limits. Every version keeps a manifest (sha256, size, path), saved as evidence,
// and a fact records where the code came from. Run boxes of the engagement get the current
// version read-only at /src (run.sh asks with POST /api/runs {action: "source"}).
//
// Web session, scoped to the engagement (?task= or X-Artex-Task):
//   GET    /api/source                      the versions and the current one
//   POST   /api/source/link                 {url, ref, token}: fetch a GitHub or GitLab archive
//   PUT    /api/source/upload?name=<file>   a .zip, .tar.gz or .tar in the body
//   GET    /api/source/tree?path=           a folder of the current version
//   GET    /api/source/file?path=           a file (download=1: as an attachment)
//   DELETE /api/source/file?path=           delete a file or folder from the current version
//   POST   /api/source/current              {version}: make another version current
//   DELETE /api/source/versions/{version}   delete one version
//   DELETE /api/source                      delete all of the engagement's source
// An access token for a private repository is used for that one download and never stored.

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sourcesDir           = "sources"
	maxSourceArchive     = 500 << 20 // the upload or download itself
	maxSourceBytes       = 3 << 30   // unpacked
	maxSourceFiles       = 300_000
	maxSourceFileBytes   = 512 << 20
	maxSourcePreview     = 2 << 20
	maxSourceSkipNotes   = 50
	sourceIndexFile      = "index.json"
	sourceFilesDir       = "files"
	sourceManifestFile   = "manifest.tsv"
	sourceDownloadPeriod = 20 * time.Minute
)

var (
	// Hosts a source link may name, and the hosts their API may redirect a download to.
	githubAPI      = "https://api.github.com"
	gitlabAPI      = "https://gitlab.com/api/v4"
	sourceHostsOK  = map[string]bool{"api.github.com": true, "codeload.github.com": true, "github.com": true, "gitlab.com": true}
	repoSegmentRE  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	sourceRefRE    = regexp.MustCompile(`^[A-Za-z0-9_./-]{1,200}$`)
	sourceVerRE    = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)
	commitRE       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	errSourceBusy  = errors.New("a source import for this engagement is already running")
	errSourceLimit = errors.New("the source is too large")
)

type sourceState struct {
	dir    string // <data>/sources
	mu     sync.Mutex
	busy   map[int64]bool
	client *http.Client // tests replace it
}

// SourceVersion is one imported copy of the engagement's source.
type SourceVersion struct {
	Version       string   `json:"version"`
	Kind          string   `json:"kind"` // github, gitlab, upload
	Repo          string   `json:"repo,omitempty"`
	URL           string   `json:"url,omitempty"`
	Ref           string   `json:"ref,omitempty"`
	Commit        string   `json:"commit,omitempty"`
	Upload        string   `json:"upload,omitempty"`
	ArchiveSHA256 string   `json:"archive_sha256"`
	Files         int      `json:"files"`
	Bytes         int64    `json:"bytes"`
	Skipped       []string `json:"skipped,omitempty"`
	SkippedCount  int      `json:"skipped_count"`
	Deleted       []string `json:"deleted,omitempty"` // paths the operator removed since the import
	Created       string   `json:"created"`
	EvidenceID    string   `json:"evidence_id,omitempty"`
	FactID        int64    `json:"fact_id,omitempty"`
}

type sourceIndex struct {
	Current  string          `json:"current"`
	Versions []SourceVersion `json:"versions"`
}

func (a *API) registerSourceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/source", a.handleSourceGet)
	mux.HandleFunc("POST /api/source/link", a.handleSourceLink)
	mux.HandleFunc("PUT /api/source/upload", a.handleSourceUpload)
	mux.HandleFunc("GET /api/source/tree", a.handleSourceTree)
	mux.HandleFunc("GET /api/source/file", a.handleSourceFile)
	mux.HandleFunc("DELETE /api/source/file", a.handleSourceDeletePath)
	mux.HandleFunc("POST /api/source/current", a.handleSourceSetCurrent)
	mux.HandleFunc("DELETE /api/source/versions/{version}", a.handleSourceDeleteVersion)
	mux.HandleFunc("DELETE /api/source", a.handleSourceDeleteAll)
}

// --- storage -------------------------------------------------------------------------------------

func (s *sourceState) taskDir(task int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(task, 10))
}

func (s *sourceState) readIndexLocked(task int64) (sourceIndex, error) {
	var idx sourceIndex
	data, err := os.ReadFile(filepath.Join(s.taskDir(task), sourceIndexFile))
	if errors.Is(err, os.ErrNotExist) {
		return idx, nil
	}
	if err != nil {
		return idx, err
	}
	return idx, json.Unmarshal(data, &idx)
}

func (s *sourceState) writeIndexLocked(task int64, idx sourceIndex) error {
	dir := s.taskDir(task)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // run boxes (another uid) read the files
		return err
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, sourceIndexFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // no secrets in it
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, sourceIndexFile))
}

func (idx sourceIndex) find(version string) int {
	return slices.IndexFunc(idx.Versions, func(v SourceVersion) bool { return v.Version == version })
}

// SourceSubpath is the current version's files folder relative to the data directory, the
// volume subpath run.sh mounts at /src; "" when the engagement has no source.
func (a *API) SourceSubpath(task int64) string {
	if a.sources.dir == "" || task <= 0 {
		return ""
	}
	a.sources.mu.Lock()
	idx, err := a.sources.readIndexLocked(task)
	a.sources.mu.Unlock()
	if err != nil || idx.Current == "" || !sourceVerRE.MatchString(idx.Current) {
		return ""
	}
	if st, err := os.Stat(filepath.Join(a.sources.taskDir(task), idx.Current, sourceFilesDir)); err != nil || !st.IsDir() {
		return ""
	}
	return path.Join(sourcesDir, strconv.FormatInt(task, 10), idx.Current, sourceFilesDir)
}

func newSourceVersion() (string, error) {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b), nil
}

func (s *sourceState) claim(task int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy == nil {
		s.busy = map[int64]bool{}
	}
	if s.busy[task] {
		return false
	}
	s.busy[task] = true
	return true
}

func (s *sourceState) release(task int64) {
	s.mu.Lock()
	delete(s.busy, task)
	s.mu.Unlock()
}

func (a *API) sourceReady(w http.ResponseWriter) bool {
	if a.sources.dir == "" {
		writeError(w, http.StatusServiceUnavailable, "no data directory: source code is not available")
		return false
	}
	return true
}

// --- handlers: import ----------------------------------------------------------------------------

func (a *API) handleSourceGet(w http.ResponseWriter, r *http.Request) {
	if !a.sourceReady(w) {
		return
	}
	task := a.tid(r.Context())
	a.sources.mu.Lock()
	idx, err := a.sources.readIndexLocked(task)
	busy := a.sources.busy[task]
	a.sources.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if idx.Versions == nil {
		idx.Versions = []SourceVersion{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"current": idx.Current, "versions": idx.Versions, "importing": busy})
}

func (a *API) handleSourceLink(w http.ResponseWriter, r *http.Request) {
	if !a.sourceReady(w) {
		return
	}
	var b struct {
		URL   string `json:"url"`
		Ref   string `json:"ref"`
		Token string `json:"token"`
	}
	if err := decodeBody(r, &b); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	link, err := parseRepoLink(b.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if ref := strings.TrimSpace(b.Ref); ref != "" {
		link.Ref = ref
	}
	if link.Ref != "" && (!sourceRefRE.MatchString(link.Ref) || strings.Contains(link.Ref, "..")) {
		writeError(w, http.StatusBadRequest, "branch, tag or commit: letters, digits and . _ / - only")
		return
	}
	token := strings.TrimSpace(b.Token)
	if len(token) > 500 || strings.ContainsAny(token, "\r\n") {
		writeError(w, http.StatusBadRequest, "invalid token")
		return
	}
	task := a.tid(r.Context())
	if !a.sources.claim(task) {
		writeError(w, http.StatusConflict, errSourceBusy.Error())
		return
	}
	defer a.sources.release(task)

	ctx, cancel := context.WithTimeout(r.Context(), sourceDownloadPeriod)
	defer cancel()
	commit, err := a.resolveCommit(ctx, &link, token)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	body, err := a.openArchive(ctx, link, commit, token)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer body.Close()
	meta := SourceVersion{Kind: link.Kind, Repo: link.Repo, URL: link.webURL(), Ref: link.Ref, Commit: commit}
	a.importSource(w, r.Context(), task, body, meta)
}

func (a *API) handleSourceUpload(w http.ResponseWriter, r *http.Request) {
	if !a.sourceReady(w) {
		return
	}
	name := sanitizeUploadName(r.URL.Query().Get("name"))
	task := a.tid(r.Context())
	if !a.sources.claim(task) {
		writeError(w, http.StatusConflict, errSourceBusy.Error())
		return
	}
	defer a.sources.release(task)
	a.importSource(w, r.Context(), task, r.Body, SourceVersion{Kind: "upload", Upload: name})
}

func sanitizeUploadName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	n = strings.Map(func(c rune) rune {
		if c < 32 || c == 127 || c == '"' {
			return -1
		}
		return c
	}, n)
	if n == "." || n == "/" || n == "" {
		n = "upload"
	}
	if len(n) > 120 {
		n = n[:120]
	}
	return n
}

// importSource spools the archive, unpacks it into a new version, writes the manifest, makes
// the version current and records the evidence and the fact.
func (a *API) importSource(w http.ResponseWriter, ctx context.Context, task int64, archive io.Reader, meta SourceVersion) {
	version, err := newSourceVersion()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tdir := a.sources.taskDir(task)
	if err := os.MkdirAll(tdir, 0o755); err != nil { //nolint:gosec // run boxes read it
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	spool, err := os.CreateTemp(tdir, ".incoming-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { spool.Close(); os.Remove(spool.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(spool, h), io.LimitReader(archive, maxSourceArchive+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "reading the archive: "+err.Error())
		return
	}
	if n > maxSourceArchive {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the archive is larger than %d MB", maxSourceArchive>>20))
		return
	}
	if n == 0 {
		writeError(w, http.StatusBadRequest, "the archive is empty")
		return
	}
	meta.ArchiveSHA256 = hex.EncodeToString(h.Sum(nil))

	vdir := filepath.Join(tdir, version)
	if err := os.MkdirAll(filepath.Join(vdir, sourceFilesDir), 0o755); err != nil { //nolint:gosec // run boxes read it
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(vdir)
		}
	}()
	res, err := unpackSource(ctx, spool, n, filepath.Join(vdir, sourceFilesDir))
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errSourceLimit) {
			status = http.StatusRequestEntityTooLarge
		}
		writeError(w, status, err.Error())
		return
	}
	if res.files == 0 {
		writeError(w, http.StatusBadRequest, "the archive holds no files that could be kept")
		return
	}
	manifest := res.manifest()
	if err := os.WriteFile(filepath.Join(vdir, sourceManifestFile), manifest, 0o644); err != nil { //nolint:gosec // hashes and paths
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	meta.Version = version
	meta.Files, meta.Bytes = res.files, res.bytes
	meta.Skipped, meta.SkippedCount = res.skipped, res.skippedCount
	meta.Created = time.Now().UTC().Format(time.RFC3339)
	a.recordSource(ctx, task, &meta, manifest)

	a.sources.mu.Lock()
	idx, err := a.sources.readIndexLocked(task)
	if err == nil {
		idx.Versions = append(idx.Versions, meta)
		idx.Current = version
		err = a.sources.writeIndexLocked(task, idx)
	}
	a.sources.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	ok = true
	writeJSON(w, http.StatusCreated, meta)
}

// recordSource saves the manifest as evidence and records a fact, so the report and every
// finding can name the exact code version. Failures are noted, not fatal: the files are in place.
func (a *API) recordSource(ctx context.Context, task int64, meta *SourceVersion, manifest []byte) {
	what := meta.Upload
	if meta.Kind != "upload" {
		what = meta.Kind + " " + meta.Repo + " @ " + meta.Commit
		if meta.Ref != "" {
			what += " (" + meta.Ref + ")"
		}
	} else {
		what = "uploaded archive " + what
	}
	if a.evidence != nil {
		if ev, err := a.evidence.Save(ctx, task, 0, "other", "source-manifest-"+meta.Version+".tsv", bytes.NewReader(manifest)); err == nil {
			meta.EvidenceID = ev.ID
		}
	}
	if a.store == nil {
		return
	}
	eng, err := a.store.GetEngagement(ctx, task)
	if err != nil || eng == nil {
		return
	}
	payload := map[string]any{
		"summary": fmt.Sprintf("Source code for white-box review: %s, %d files (version %s, read-only at /src in run boxes)", what, meta.Files, meta.Version),
		"source":  "operator_input",
		"detail": fmt.Sprintf("archive sha256 %s; %d files, %d bytes unpacked; %d entries skipped (symlinks, .git, unsafe paths); manifest evidence %s",
			meta.ArchiveSHA256, meta.Files, meta.Bytes, meta.SkippedCount, meta.EvidenceID),
	}
	if id, err := a.store.AddFact(ctx, eng.ExplorationID, 0, payload, nil); err == nil {
		meta.FactID = id
	}
}

// --- unpacking -----------------------------------------------------------------------------------

type unpackResult struct {
	files        int
	bytes        int64
	skipped      []string
	skippedCount int
	entries      map[string]manifestEntry
}

type manifestEntry struct {
	sha  string
	size int64
}

func (u *unpackResult) skip(name, why string) {
	u.skippedCount++
	if len(u.skipped) < maxSourceSkipNotes {
		u.skipped = append(u.skipped, why+": "+clip(name, 200))
	}
}

func (u *unpackResult) manifest() []byte {
	paths := make([]string, 0, len(u.entries))
	for p := range u.entries {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var b bytes.Buffer
	b.WriteString("sha256\tsize\tpath\n")
	for _, p := range paths {
		e := u.entries[p]
		fmt.Fprintf(&b, "%s\t%d\t%s\n", e.sha, e.size, p)
	}
	return b.Bytes()
}

// cleanEntryName turns an archive entry name into a safe relative path, or "" with a reason.
func cleanEntryName(name string) (string, string) {
	n := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(n, "/") || (len(n) > 1 && n[1] == ':') {
		return "", "absolute path"
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".." {
			return "", "path leaves the folder"
		}
	}
	n = path.Clean(n)
	if n == "." || n == "" {
		return "", ""
	}
	if !filepath.IsLocal(filepath.FromSlash(n)) || strings.ContainsAny(n, "\x00") {
		return "", "unsafe path"
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".git" {
			return "", ".git (not kept: its config can run commands)"
		}
	}
	return n, ""
}

func unpackSource(ctx context.Context, f *os.File, size int64, dest string) (*unpackResult, error) {
	head := make([]byte, 512)
	m, _ := f.ReadAt(head, 0)
	head = head[:m]
	root, err := os.OpenRoot(dest)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	res := &unpackResult{entries: map[string]manifestEntry{}}
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06")):
		err = unpackZip(ctx, f, size, root, res)
	case bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			var gz *gzip.Reader
			if gz, err = gzip.NewReader(bufio.NewReader(f)); err == nil {
				err = unpackTar(ctx, tar.NewReader(gz), root, res)
				gz.Close()
			}
		}
	case len(head) >= 262 && string(head[257:262]) == "ustar":
		if _, err = f.Seek(0, io.SeekStart); err == nil {
			err = unpackTar(ctx, tar.NewReader(bufio.NewReader(f)), root, res)
		}
	default:
		return nil, errors.New("not a .zip, .tar.gz or .tar archive")
	}
	if err != nil {
		return nil, err
	}
	if err := flattenSingleTop(root, res); err != nil {
		return nil, err
	}
	return res, fixModes(root)
}

func unpackTar(ctx context.Context, tr *tar.Reader, root *os.Root, res *unpackResult) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeRegA: //nolint:staticcheck // old archives use TypeRegA
			if err := writeEntry(root, res, hdr.Name, hdr.Size, tr); err != nil {
				return err
			}
		case tar.TypeDir:
			if n, _ := cleanEntryName(hdr.Name); n != "" {
				if err := root.MkdirAll(filepath.FromSlash(n), 0o755); err != nil {
					return err
				}
			}
		case tar.TypeXGlobalHeader, tar.TypeXHeader:
		case tar.TypeSymlink, tar.TypeLink:
			res.skip(hdr.Name, "link")
		default:
			res.skip(hdr.Name, "special file")
		}
	}
}

func unpackZip(ctx context.Context, f *os.File, size int64, root *os.Root, res *unpackResult) error {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return fmt.Errorf("reading the archive: %w", err)
	}
	for _, zf := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		mode := zf.Mode()
		switch {
		case mode&fs.ModeSymlink != 0:
			res.skip(zf.Name, "link")
			continue
		case mode.IsDir() || strings.HasSuffix(zf.Name, "/"):
			if n, _ := cleanEntryName(zf.Name); n != "" {
				if err := root.MkdirAll(filepath.FromSlash(n), 0o755); err != nil {
					return err
				}
			}
			continue
		case !mode.IsRegular():
			res.skip(zf.Name, "special file")
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			res.skip(zf.Name, "unreadable ("+err.Error()+")")
			continue
		}
		err = writeEntry(root, res, zf.Name, int64(zf.UncompressedSize64), rc) //nolint:gosec // only a hint; the copy counts real bytes
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// writeEntry stores one regular file. The declared size is only a hint: the copy itself counts
// the bytes, so a lying header cannot get past the limits.
func writeEntry(root *os.Root, res *unpackResult, name string, declared int64, r io.Reader) error {
	n, why := cleanEntryName(name)
	if n == "" {
		if why != "" {
			res.skip(name, why)
		}
		return nil
	}
	if _, dup := res.entries[n]; dup {
		res.skip(name, "duplicate entry")
		return nil
	}
	if declared > maxSourceFileBytes {
		res.skip(name, fmt.Sprintf("file larger than %d MB", maxSourceFileBytes>>20))
		return nil
	}
	if res.files >= maxSourceFiles {
		return fmt.Errorf("%w: more than %d files", errSourceLimit, maxSourceFiles)
	}
	local := filepath.FromSlash(n)
	if dir := filepath.Dir(local); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			res.skip(name, "folder could not be created ("+err.Error()+")")
			return nil
		}
	}
	out, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		res.skip(name, "could not be written ("+err.Error()+")")
		return nil
	}
	h := sha256.New()
	limit := min(int64(maxSourceFileBytes), maxSourceBytes-res.bytes)
	written, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(r, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("unpacking %s: %w", clip(n, 200), err)
	}
	if written > limit {
		root.Remove(local)
		if limit < maxSourceFileBytes {
			return fmt.Errorf("%w: more than %d MB unpacked", errSourceLimit, maxSourceBytes>>20)
		}
		res.skip(name, fmt.Sprintf("file larger than %d MB", maxSourceFileBytes>>20))
		return nil
	}
	res.files++
	res.bytes += written
	res.entries[n] = manifestEntry{sha: hex.EncodeToString(h.Sum(nil)), size: written}
	return nil
}

// flattenSingleTop drops the one top folder that GitHub, GitLab and most zipped folders have.
func flattenSingleTop(root *os.Root, res *unpackResult) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	d.Close()
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return err
	}
	top := entries[0].Name()
	sub, err := root.OpenRoot(top)
	if err != nil {
		return err
	}
	defer sub.Close()
	sd, err := sub.Open(".")
	if err != nil {
		return err
	}
	inner, err := sd.ReadDir(-1)
	sd.Close()
	if err != nil {
		return err
	}
	for _, e := range inner {
		if e.Name() == top {
			return nil // would collide with the folder being moved; keep the layout as it is
		}
	}
	for _, e := range inner {
		if err := root.Rename(filepath.Join(top, e.Name()), e.Name()); err != nil {
			return err
		}
	}
	if err := root.Remove(top); err != nil {
		return err
	}
	moved := make(map[string]manifestEntry, len(res.entries))
	for p, e := range res.entries {
		moved[strings.TrimPrefix(p, top+"/")] = e
	}
	res.entries = moved
	return nil
}

// fixModes leaves folders 0755 and files 0644: readable by the run box, executable by nobody.
func fixModes(root *os.Root) error {
	return fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if d.IsDir() {
			mode = 0o755
		}
		return root.Chmod(filepath.FromSlash(p), mode)
	})
}

// --- links ---------------------------------------------------------------------------------------

type repoLink struct {
	Kind string // github, gitlab
	Repo string // owner/name or group/sub/project
	Ref  string
}

func (l repoLink) webURL() string {
	if l.Kind == "gitlab" {
		return "https://gitlab.com/" + l.Repo
	}
	return "https://github.com/" + l.Repo
}

// parseRepoLink accepts github.com/<owner>/<repo>[.git][/tree/<ref>] and
// gitlab.com/<group>[/<subgroup>...]/<project>[.git][/-/tree/<ref>], with or without https://.
func parseRepoLink(raw string) (repoLink, error) {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.RawQuery != "" {
		return repoLink{}, errors.New("give an https link to a GitHub or GitLab repository")
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	var l repoLink
	switch host {
	case "github.com":
		if len(parts) < 2 {
			return l, errors.New("a GitHub link needs the owner and the repository: github.com/<owner>/<repo>")
		}
		l = repoLink{Kind: "github", Repo: parts[0] + "/" + strings.TrimSuffix(parts[1], ".git")}
		if len(parts) > 3 && parts[2] == "tree" {
			l.Ref = strings.Join(parts[3:], "/")
		} else if len(parts) > 2 {
			return l, errors.New("link to the repository itself (or a /tree/<branch> page), not to a file")
		}
	case "gitlab.com":
		repo := parts
		if i := slices.Index(parts, "-"); i >= 0 {
			repo = parts[:i]
			if len(parts) > i+2 && parts[i+1] == "tree" {
				l.Ref = strings.Join(parts[i+2:], "/")
			} else {
				return l, errors.New("link to the project itself (or a /-/tree/<branch> page), not to a file")
			}
		}
		if len(repo) < 2 {
			return l, errors.New("a GitLab link needs the group and the project: gitlab.com/<group>/<project>")
		}
		repo[len(repo)-1] = strings.TrimSuffix(repo[len(repo)-1], ".git")
		l.Kind, l.Repo = "gitlab", strings.Join(repo, "/")
	default:
		return l, errors.New("only github.com and gitlab.com links are supported; for other hosts upload a .zip or .tar.gz")
	}
	for _, seg := range strings.Split(l.Repo, "/") {
		if !repoSegmentRE.MatchString(seg) || seg == "." || seg == ".." {
			return l, fmt.Errorf("%q is not a valid repository name", l.Repo)
		}
	}
	return l, nil
}

func (a *API) sourceClient() *http.Client {
	if a.sources.client != nil {
		return a.sources.client
	}
	return &http.Client{
		Timeout: sourceDownloadPeriod,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" || !sourceHostsOK[strings.ToLower(req.URL.Hostname())] {
				return fmt.Errorf("redirect to %s refused", req.URL.Hostname())
			}
			return nil
		},
	}
}

func (a *API) sourceRequest(ctx context.Context, link repoLink, u, token string, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "source-fetch")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		if link.Kind == "gitlab" {
			req.Header.Set("PRIVATE-TOKEN", token)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	if link.Kind == "github" {
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	}
	resp, err := a.sourceClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s could not be reached: %v", link.Kind, err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden:
			hint := "check the link and the branch"
			if token == "" {
				hint += "; a private repository needs a read-only access token"
			} else {
				hint += " and that the token can read the repository"
			}
			return nil, fmt.Errorf("%s answered %d for %s (%s)", link.Kind, resp.StatusCode, link.Repo, hint)
		default:
			return nil, fmt.Errorf("%s answered %d for %s", link.Kind, resp.StatusCode, link.Repo)
		}
	}
	return resp, nil
}

// resolveCommit pins the branch, tag or commit to a full commit id, so the version is exact.
func (a *API) resolveCommit(ctx context.Context, link *repoLink, token string) (string, error) {
	switch link.Kind {
	case "github":
		ref := link.Ref
		if ref == "" {
			ref = "HEAD"
		}
		resp, err := a.sourceRequest(ctx, *link, githubAPI+"/repos/"+link.Repo+"/commits/"+url.PathEscape(ref), token, "application/vnd.github.sha")
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		sha := strings.TrimSpace(string(b))
		if !commitRE.MatchString(sha) {
			return "", errors.New("github did not return a commit id")
		}
		return sha, nil
	case "gitlab":
		project := gitlabProject(link.Repo)
		if link.Ref == "" {
			resp, err := a.sourceRequest(ctx, *link, gitlabAPI+"/projects/"+project, token, "application/json")
			if err != nil {
				return "", err
			}
			var p struct {
				DefaultBranch string `json:"default_branch"`
			}
			err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p)
			resp.Body.Close()
			if err != nil || p.DefaultBranch == "" {
				return "", errors.New("gitlab did not name the default branch")
			}
			link.Ref = p.DefaultBranch
		}
		resp, err := a.sourceRequest(ctx, *link, gitlabAPI+"/projects/"+project+"/repository/commits/"+url.PathEscape(link.Ref), token, "application/json")
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		var c struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&c); err != nil || !commitRE.MatchString(c.ID) {
			return "", errors.New("gitlab did not return a commit id")
		}
		return c.ID, nil
	}
	return "", errors.New("unknown source kind")
}

// gitlabProject escapes a GitLab project path as one path segment (group%2Fproject).
func gitlabProject(p string) string { return url.PathEscape(p) }

func (a *API) openArchive(ctx context.Context, link repoLink, commit, token string) (io.ReadCloser, error) {
	var u string
	switch link.Kind {
	case "github":
		u = githubAPI + "/repos/" + link.Repo + "/tarball/" + commit
	case "gitlab":
		u = gitlabAPI + "/projects/" + gitlabProject(link.Repo) + "/repository/archive.tar.gz?sha=" + commit
	default:
		return nil, errors.New("unknown source kind")
	}
	resp, err := a.sourceRequest(ctx, link, u, token, "")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// --- handlers: browse and delete -----------------------------------------------------------------

// sourceRoot opens the current version's files folder, confined with os.Root.
func (a *API) sourceRoot(w http.ResponseWriter, r *http.Request) (*os.Root, *SourceVersion, bool) {
	if !a.sourceReady(w) {
		return nil, nil, false
	}
	task := a.tid(r.Context())
	a.sources.mu.Lock()
	idx, err := a.sources.readIndexLocked(task)
	a.sources.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil, nil, false
	}
	i := idx.find(idx.Current)
	if i < 0 || !sourceVerRE.MatchString(idx.Current) {
		writeError(w, http.StatusNotFound, "this engagement has no source code")
		return nil, nil, false
	}
	root, err := os.OpenRoot(filepath.Join(a.sources.taskDir(task), idx.Current, sourceFilesDir))
	if err != nil {
		workspaceError(w, err)
		return nil, nil, false
	}
	return root, &idx.Versions[i], true
}

func sourceRel(w http.ResponseWriter, r *http.Request, allowRoot bool) (string, bool) {
	rel := r.URL.Query().Get("path")
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		writeError(w, http.StatusBadRequest, "invalid path")
		return "", false
	}
	rel = path.Clean(filepath.ToSlash(rel))
	if rel == "." {
		if !allowRoot {
			writeError(w, http.StatusBadRequest, "path required")
			return "", false
		}
		return ".", true
	}
	if !filepath.IsLocal(filepath.FromSlash(rel)) {
		writeError(w, http.StatusBadRequest, "invalid path")
		return "", false
	}
	return filepath.FromSlash(rel), true
}

func (a *API) handleSourceTree(w http.ResponseWriter, r *http.Request) {
	rel, ok := sourceRel(w, r, true)
	if !ok {
		return
	}
	root, _, ok := a.sourceRoot(w, r)
	if !ok {
		return
	}
	defer root.Close()
	dir, err := root.Open(rel)
	if err != nil {
		workspaceError(w, err)
		return
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		workspaceError(w, err)
		return
	}
	out := make([]workspaceEntry, 0, len(entries))
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
			continue
		}
		entry := workspaceEntry{Name: e.Name(), Type: "file", Size: info.Size(), Modified: info.ModTime()}
		if info.IsDir() {
			entry.Type, entry.Size = "dir", 0
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleSourceFile(w http.ResponseWriter, r *http.Request) {
	rel, ok := sourceRel(w, r, false)
	if !ok {
		return
	}
	root, _, ok := a.sourceRoot(w, r)
	if !ok {
		return
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		workspaceError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		workspaceError(w, err)
		return
	}
	if !info.Mode().IsRegular() {
		writeError(w, http.StatusBadRequest, "not a file")
		return
	}
	// Always plain text (never rendered as HTML): the code is the client's, and untrusted.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.URL.Query().Get("download") != "" {
		name := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(info.Name())
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
		_, _ = io.Copy(w, f)
		return
	}
	size := min(info.Size(), int64(maxSourcePreview))
	if info.Size() > maxSourcePreview {
		w.Header().Set("X-Artex-Truncated", "1")
	}
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.CopyN(w, f, size)
}

func (a *API) handleSourceDeletePath(w http.ResponseWriter, r *http.Request) {
	rel, ok := sourceRel(w, r, false)
	if !ok {
		return
	}
	root, cur, ok := a.sourceRoot(w, r)
	if !ok {
		return
	}
	defer root.Close()
	if _, err := root.Lstat(rel); err != nil {
		workspaceError(w, err)
		return
	}
	if err := root.RemoveAll(rel); err != nil {
		workspaceError(w, err)
		return
	}
	// Note the removal on the version, so the manifest (the import) and what is left can differ
	// visibly rather than silently.
	task := a.tid(r.Context())
	a.sources.mu.Lock()
	idx, err := a.sources.readIndexLocked(task)
	if err == nil {
		if i := idx.find(cur.Version); i >= 0 {
			idx.Versions[i].Deleted = append(idx.Versions[i].Deleted, filepath.ToSlash(rel))
			err = a.sources.writeIndexLocked(task, idx)
		}
	}
	a.sources.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSourceSetCurrent(w http.ResponseWriter, r *http.Request) {
	if !a.sourceReady(w) {
		return
	}
	var b struct {
		Version string `json:"version"`
	}
	if err := decodeBody(r, &b); err != nil || !sourceVerRE.MatchString(b.Version) {
		writeError(w, http.StatusBadRequest, "version required")
		return
	}
	task := a.tid(r.Context())
	a.sources.mu.Lock()
	defer a.sources.mu.Unlock()
	idx, err := a.sources.readIndexLocked(task)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if idx.find(b.Version) < 0 {
		writeError(w, http.StatusNotFound, "no such version")
		return
	}
	idx.Current = b.Version
	if err := a.sources.writeIndexLocked(task, idx); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"current": idx.Current})
}

func (a *API) handleSourceDeleteVersion(w http.ResponseWriter, r *http.Request) {
	if !a.sourceReady(w) {
		return
	}
	v := r.PathValue("version")
	if !sourceVerRE.MatchString(v) {
		writeError(w, http.StatusBadRequest, "invalid version")
		return
	}
	task := a.tid(r.Context())
	a.sources.mu.Lock()
	defer a.sources.mu.Unlock()
	if a.sources.busy[task] {
		writeError(w, http.StatusConflict, errSourceBusy.Error())
		return
	}
	idx, err := a.sources.readIndexLocked(task)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	i := idx.find(v)
	if i < 0 {
		writeError(w, http.StatusNotFound, "no such version")
		return
	}
	if err := os.RemoveAll(filepath.Join(a.sources.taskDir(task), v)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	idx.Versions = slices.Delete(idx.Versions, i, i+1)
	if idx.Current == v {
		idx.Current = ""
		if n := len(idx.Versions); n > 0 {
			idx.Current = idx.Versions[n-1].Version
		}
	}
	if err := a.sources.writeIndexLocked(task, idx); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleSourceDeleteAll(w http.ResponseWriter, r *http.Request) {
	if !a.sourceReady(w) {
		return
	}
	task := a.tid(r.Context())
	a.sources.mu.Lock()
	defer a.sources.mu.Unlock()
	if a.sources.busy[task] {
		writeError(w, http.StatusConflict, errSourceBusy.Error())
		return
	}
	if err := os.RemoveAll(a.sources.taskDir(task)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
