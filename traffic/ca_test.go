//go:build unix

package traffic

import (
	"bytes"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestOpenCreatesCAOwnerOnly(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := t.TempDir()
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tr.Close()
	assertMode(t, filepath.Join(dir, "_ca", caKeyName), 0o600)
	assertMode(t, filepath.Join(dir, "_ca", caCertName), 0o644)
	entries, err := os.ReadDir(filepath.Join(dir, "_ca"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("_ca holds %d entries, want the key and the certificate", len(entries))
	}
}

func TestOpenKeepsExistingCA(t *testing.T) {
	dir := t.TempDir()
	certPath, err := CreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "_ca", caKeyName)
	before, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	certBefore, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0o644); err != nil {
		t.Fatal(err)
	}
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if tr.CACertPath() != certPath {
		t.Fatalf("CACertPath = %q, want %q", tr.CACertPath(), certPath)
	}
	tr.Close()
	assertMode(t, key, 0o600)
	after, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}
	certAfter, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || !bytes.Equal(certBefore, certAfter) {
		t.Fatal("the existing CA was changed")
	}
}

func TestCreateCAConcurrentFirstStarts(t *testing.T) {
	dir := t.TempDir()
	const n = 4
	errs := make(chan error, n)
	for range n {
		go func() {
			_, err := CreateCA(dir)
			errs <- err
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "_ca"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("_ca holds %v, want the key and the certificate", entries)
	}
	data, err := os.ReadFile(filepath.Join(dir, "_ca", caKeyName))
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseCA(data)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, err := os.ReadFile(filepath.Join(dir, "_ca", caCertName))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil || !bytes.Equal(block.Bytes, c.RootCert.Raw) {
		t.Fatal("certificate does not match the key")
	}
}

func TestOpenCleansKeyTempLeftovers(t *testing.T) {
	dir := t.TempDir()
	if _, err := CreateCA(dir); err != nil {
		t.Fatal(err)
	}
	caDir := filepath.Join(dir, "_ca")
	key := filepath.Join(caDir, caKeyName)
	linked := filepath.Join(caDir, "."+caKeyName+".0123456789abcdef.tmp")
	if err := os.Link(key, linked); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(caDir, "."+caKeyName+".fedcba9876543210.tmp")
	if err := os.WriteFile(stale, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleTempAge)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(caDir, "."+caKeyName+".aaaaaaaaaaaaaaaa.tmp")
	if err := os.WriteFile(fresh, []byte("in progress"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tr.Close()
	for _, p := range []string{linked, stale} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left behind: %v", filepath.Base(p), err)
		}
	}
	if _, err := os.Lstat(fresh); err != nil {
		t.Fatalf("a recent temp was removed: %v", err)
	}
}

func TestOpenRefusesOtherKeyHardLink(t *testing.T) {
	dir := t.TempDir()
	if _, err := CreateCA(dir); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "_ca", "backup.pem")
	if err := os.Link(filepath.Join(dir, "_ca", caKeyName), other); err != nil {
		t.Fatal(err)
	}
	tr, err := Open(dir, "127.0.0.1:0")
	if err == nil {
		tr.Close()
		t.Fatal("Open accepted a key with another hard link")
	}
	if !strings.Contains(err.Error(), "2 links") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(other); err != nil {
		t.Fatalf("the other link was removed: %v", err)
	}
}

func TestCreateCALeavesExistingKeyAlone(t *testing.T) {
	dir := t.TempDir()
	caDir := filepath.Join(dir, "_ca")
	if err := os.MkdirAll(caDir, 0o755); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(caDir, caKeyName)
	if err := os.WriteFile(key, []byte("unreadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(key, 0o600) })
	certPath, err := CreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	if certPath != filepath.Join(caDir, caCertName) {
		t.Fatalf("cert path = %q", certPath)
	}
	assertMode(t, key, 0)
	if err := os.Chmod(key, 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(key); err != nil || string(data) != "unreadable" {
		t.Fatalf("key changed: %q, %v", data, err)
	}
}

func TestOpenRestoresMissingCACert(t *testing.T) {
	dir := t.TempDir()
	certPath, err := CreateCA(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(certPath); err != nil {
		t.Fatal(err)
	}
	tr, err := Open(dir, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tr.Close()
	got, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("restored certificate differs from the key's")
	}
}

func TestOpenRefusesUnsafeCAKey(t *testing.T) {
	cases := map[string]func(t *testing.T, ca, outside string){
		"symlink": func(t *testing.T, ca, outside string) {
			if err := os.Symlink(outside, filepath.Join(ca, caKeyName)); err != nil {
				t.Fatal(err)
			}
		},
		"dangling symlink": func(t *testing.T, ca, outside string) {
			if err := os.Remove(outside); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(ca, caKeyName)); err != nil {
				t.Fatal(err)
			}
		},
		"hard link": func(t *testing.T, ca, outside string) {
			if err := os.Link(outside, filepath.Join(ca, caKeyName)); err != nil {
				t.Fatal(err)
			}
		},
		"directory": func(t *testing.T, ca, outside string) {
			if err := os.Mkdir(filepath.Join(ca, caKeyName), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"cert without key": func(t *testing.T, ca, outside string) {
			if err := os.WriteFile(filepath.Join(ca, caCertName), []byte("cert"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, plant := range cases {
		t.Run(name, func(t *testing.T) {
			src := t.TempDir()
			if _, err := CreateCA(src); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(src, "_ca", caKeyName))
			if err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(t.TempDir(), "host-file")
			if err := os.WriteFile(outside, data, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(outside, 0o644); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "_ca"), 0o755); err != nil {
				t.Fatal(err)
			}
			plant(t, filepath.Join(dir, "_ca"), outside)
			if tr, err := Open(dir, "127.0.0.1:0"); err == nil {
				tr.Close()
				t.Fatal("Open accepted the planted key")
			}
			fi, err := os.Lstat(outside)
			if name == "dangling symlink" {
				if !os.IsNotExist(err) {
					t.Fatalf("symlink target created: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := fi.Mode().Perm(); got != 0o644 {
				t.Fatalf("outside file mode = %o, want 644", got)
			}
		})
	}
}

func TestOpenRefusesSymlinkedCADir(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "_ca")); err != nil {
		t.Fatal(err)
	}
	tr, err := Open(dir, "127.0.0.1:0")
	if err == nil {
		tr.Close()
		t.Fatal("Open accepted a symlinked _ca")
	}
	if !strings.Contains(err.Error(), "is a symlink") {
		t.Fatalf("err = %v", err)
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("files written outside: %v", entries)
	}
}

func TestOpenRefusesSymlinkedTrafficDir(t *testing.T) {
	outside := t.TempDir()
	if err := os.Chmod(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "traffic")
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	tr, err := Open(dir, "127.0.0.1:0")
	if err == nil {
		tr.Close()
		t.Fatal("Open accepted a symlinked traffic directory")
	}
	if !strings.Contains(err.Error(), "is a symlink") {
		t.Fatalf("err = %v", err)
	}
	if _, err := CreateCA(dir); err == nil || !strings.Contains(err.Error(), "is a symlink") {
		t.Fatalf("CreateCA err = %v", err)
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("files written outside: %v", entries)
	}
	assertMode(t, outside, 0o755)
}
