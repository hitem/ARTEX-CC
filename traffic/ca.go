package traffic

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lqqyt2423/go-mitmproxy/cert"
)

// The MITM CA files under the traffic directory's _ca, in go-mitmproxy's format.
const (
	caKeyName  = "mitmproxy-ca.pem"
	caCertName = "mitmproxy-ca-cert.pem"
)

// CreateCA creates the MITM CA under dir/_ca unless its key already exists, and
// returns the path of the certificate clients trust. An existing key is not read
// here: serve's loadCA checks and restricts it.
func CreateCA(dir string) (string, error) {
	ca, err := openCADir(dir)
	if err != nil {
		return "", err
	}
	defer ca.Close()
	certPath := filepath.Join(dir, "_ca", caCertName)
	if _, err := ca.Lstat(caKeyName); err == nil {
		return certPath, nil
	}
	if _, err := ensureCA(ca); err != nil {
		return "", err
	}
	return certPath, nil
}

// loadCA creates the CA if needed and loads it for go-mitmproxy, which never gets
// the _ca path: its own loader creates the files with os.Create (0666 less the
// umask) and follows symlinks and hard links.
func loadCA(dir string) (cert.CA, error) {
	ca, err := openCADir(dir)
	if err != nil {
		return nil, err
	}
	defer ca.Close()
	c, err := ensureCA(ca)
	if err != nil {
		return nil, err
	}
	return &mitmCA{ca: c, certs: make(map[string]*tls.Certificate)}, nil
}

// openCADir creates dir/_ca if missing and opens it as a root, refusing a dir or
// _ca that is a symlink: os.OpenRoot would follow it.
func openCADir(dir string) (*os.Root, error) {
	if err := checkCADirs(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "_ca"), 0o755); err != nil {
		return nil, err
	}
	want, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	root, err := openCheckedRoot(dir, want, func() (*os.Root, error) { return os.OpenRoot(dir) })
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if want, err = root.Lstat("_ca"); err != nil {
		return nil, err
	}
	return openCheckedRoot(filepath.Join(dir, "_ca"), want, func() (*os.Root, error) { return root.OpenRoot("_ca") })
}

// checkCADirs refuses a dir or dir/_ca that exists but is a symlink or not a
// directory, before anything is created through it.
func checkCADirs(dir string) error {
	for _, d := range []string{dir, filepath.Join(dir, "_ca")} {
		fi, err := os.Lstat(d)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := realDir(d, fi); err != nil {
			return err
		}
	}
	return nil
}

func realDir(shown string, fi os.FileInfo) error {
	if fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", shown)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory (%s)", shown, fi.Mode().Type())
	}
	return nil
}

// openCheckedRoot opens a root and makes sure it is the directory want described.
func openCheckedRoot(shown string, want os.FileInfo, open func() (*os.Root, error)) (*os.Root, error) {
	if err := realDir(shown, want); err != nil {
		return nil, err
	}
	root, err := open()
	if err != nil {
		return nil, err
	}
	got, err := root.Stat(".")
	if err == nil && !os.SameFile(want, got) {
		err = fmt.Errorf("%s changed while it was opened", shown)
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// ensureCA creates the key under ca unless it exists, loads it, and writes its
// certificate if missing. The key is written under a temporary name and linked
// into place, so a crash never leaves a partial key and of two concurrent first
// starts the one that links second uses the other's key. A certificate without
// its key is refused rather than left beside a new key it does not match.
func ensureCA(ca *os.Root) (*cert.SelfSignCA, error) {
	_, certErr := ca.Lstat(caCertName)
	if _, err := ca.Lstat(caKeyName); errors.Is(err, fs.ErrNotExist) {
		if certErr == nil {
			return nil, fmt.Errorf("%s exists without %s: remove it, or restore the key", caCertName, caKeyName)
		}
		if err := createKey(ca); err != nil {
			return nil, fmt.Errorf("write CA key: %w", err)
		}
	} else if err != nil {
		return nil, err
	}
	if err := cleanKeyTemps(ca); err != nil {
		return nil, err
	}
	data, err := readCAKey(ca)
	if err != nil {
		return nil, err
	}
	c, err := parseCA(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", caKeyName, err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.RootCert.Raw})
	if err := createFile(ca, caCertName, certPEM, 0o644, nil); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("write CA cert: %w", err)
	}
	return c, nil
}

func createKey(ca *os.Root) error {
	key, certPEM, err := newCA()
	if err != nil {
		return err
	}
	tmp, err := tempName()
	if err != nil {
		return err
	}
	if err := createFile(ca, tmp, append(key, certPEM...), 0o600, nil); err != nil {
		return err
	}
	err = ca.Link(tmp, caKeyName)
	_ = ca.Remove(tmp)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

// staleTempAge is how old a single-link key temp must be before it counts as a
// crash leftover rather than another start's key still being written.
const staleTempAge = time.Minute

// cleanKeyTemps removes key temps a crash left behind: one still hard-linked to
// the key, which the key's single-link check would refuse forever, and one never
// linked. Any other hard link to the key is left for readCAKey to refuse.
func cleanKeyTemps(ca *os.Root) error {
	entries, err := fs.ReadDir(ca.FS(), ".")
	if err != nil {
		return err
	}
	key, err := ca.Lstat(caKeyName)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "."+caKeyName+".") || !strings.HasSuffix(name, ".tmp") {
			continue
		}
		fi, err := ca.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if os.SameFile(key, fi) || (linkCount(fi) == 1 && time.Since(fi.ModTime()) > staleTempAge) {
			if err := ca.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func tempName() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "." + caKeyName + "." + hex.EncodeToString(b[:]) + ".tmp", nil
}

// createFile creates ca/name at perm, owned like owner when it is not nil, and
// writes data to it. O_EXCL fails on any existing name, symlinks included, so
// the only file written is the new one.
func createFile(ca *os.Root, name string, data []byte, perm os.FileMode, owner os.FileInfo) error {
	f, err := ca.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, perm)
	if err != nil {
		return err
	}
	err = f.Chmod(perm) // the umask may have masked bits off perm
	if err == nil && owner != nil {
		err = keepOwner(f, owner)
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = ca.Remove(name)
	}
	return err
}

// readCAKey reads the key through a descriptor that must be the regular,
// single-link file the name pointed at. A key with group or other access, left
// by a version that let go-mitmproxy write it, is replaced by an owner-only copy
// renamed over its name: a chmod in place could reach another file through a
// hard link whose other name is unlinked mid-check.
func readCAKey(ca *os.Root) ([]byte, error) {
	want, err := ca.Lstat(caKeyName)
	if err != nil {
		return nil, err
	}
	if err := checkKeyFile(want); err != nil {
		return nil, err
	}
	f, err := ca.OpenFile(caKeyName, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(want, fi) {
		return nil, fmt.Errorf("%s changed while it was opened", caKeyName)
	}
	if err := checkKeyFile(fi); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 && restrictModes {
		if err := replaceKey(ca, fi, data); err != nil {
			return nil, fmt.Errorf("restrict the MITM CA key: %w", err)
		}
	}
	return data, nil
}

func replaceKey(ca *os.Root, fi os.FileInfo, data []byte) error {
	tmp, err := tempName()
	if err != nil {
		return err
	}
	if err := createFile(ca, tmp, data, 0o600, fi); err != nil {
		return err
	}
	if err := ca.Rename(tmp, caKeyName); err != nil {
		_ = ca.Remove(tmp)
		return err
	}
	return nil
}

func newCA() (keyPEM, certPEM []byte, err error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("generate CA key: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano() / 100000),
		Subject: pkix.Name{
			CommonName:   "artex CA",
			Organization: []string{"artex"},
		},
		NotBefore:             time.Now().Add(-48 * time.Hour),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  true,
		SignatureAlgorithm:    x509.SHA256WithRSA,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		ExtKeyUsage: []x509.ExtKeyUsage{
			x509.ExtKeyUsageServerAuth,
			x509.ExtKeyUsageClientAuth,
		},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create CA certificate: %w", err)
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal CA key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

// parseCA reads a key file as go-mitmproxy does: an RSA key (PKCS#8 or PKCS#1),
// then the certificate.
func parseCA(data []byte) (*cert.SelfSignCA, error) {
	keyBlock, rest := pem.Decode(data)
	if keyBlock == nil {
		return nil, errors.New("no private key")
	}
	certBlock, _ := pem.Decode(rest)
	if certBlock == nil {
		return nil, errors.New("no certificate")
	}
	var key *rsa.PrivateKey
	k, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		if key, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes); err != nil {
			return nil, err
		}
	} else if key, _ = k.(*rsa.PrivateKey); key == nil {
		return nil, errors.New("not an RSA private key")
	}
	crt, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, err
	}
	return &cert.SelfSignCA{PrivateKey: *key, RootCert: *crt}, nil
}

// maxHostCerts bounds the host certificates mitmCA keeps, as go-mitmproxy's own
// cache of 100 does.
const maxHostCerts = 100

// mitmCA signs host certificates with the loaded CA. cert.SelfSignCA's own cache
// is set up only by its constructors, which read or create the files by path.
type mitmCA struct {
	ca    *cert.SelfSignCA
	mu    sync.Mutex
	certs map[string]*tls.Certificate
}

func (m *mitmCA) GetRootCA() *x509.Certificate { return &m.ca.RootCert }

func (m *mitmCA) GetCert(host string) (*tls.Certificate, error) {
	m.mu.Lock()
	c := m.certs[host]
	m.mu.Unlock()
	if c != nil {
		return c, nil
	}
	c, err := m.ca.DummyCert(host)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if len(m.certs) >= maxHostCerts {
		clear(m.certs)
	}
	m.certs[host] = c
	m.mu.Unlock()
	return c, nil
}
