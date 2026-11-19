// Package localfs is the blob.Store provider for a local directory, used by
// the desktop and single-process forms.
//
// Layout under Config.Root:
//
//	lock      exclusive lock held for the life of the Store
//	sign.key  HMAC key for signed URLs, created once
//	tmp/      in-flight writes, emptied on start
//	obj/      one file per object, named by keyPath
//
// A Put writes and verifies a temp file, then hard-links it to the object
// name: link never replaces an existing name, so concurrent creates have
// exactly one winner across processes without any lock. Every path is
// resolved through os.Root, which walks one component at a time, so the long
// escaped paths of the longest keys never hit PATH_MAX.
package localfs

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/mochyai/mochy/internal/blob"
)

// ErrLocked means another Store holds the root directory.
var ErrLocked = errors.New("localfs: root is locked by another store")

const (
	lockName  = "lock"
	keyName   = "sign.key"
	tmpDir    = "tmp"
	objDir    = "obj"
	secretLen = 32
)

// Config configures a Store.
type Config struct {
	// Root is the directory that holds everything; it is created if absent.
	Root string
	// BaseURL is where Handler is mounted, absolute ("https://h/blob") or
	// path-only ("/blob"). Signed URLs are BaseURL + "/" + escaped key.
	BaseURL string
}

// Store is a blob.Store on a local directory. Close releases it.
type Store struct {
	root     *os.Root
	lock     io.Closer
	secret   []byte
	baseURL  string
	basePath string
}

// New opens the store at cfg.Root, taking its exclusive lock. It returns
// ErrLocked when another Store holds the root, and an error when the file
// system cannot hard-link.
func New(cfg Config) (*Store, error) {
	baseURL, basePath, err := parseBase(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.Root, 0o700); err != nil {
		return nil, fmt.Errorf("localfs: create root: %w", err)
	}
	lock, err := lockFile(filepath.Join(cfg.Root, lockName))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(cfg.Root)
	if err != nil {
		lock.Close()
		return nil, fmt.Errorf("localfs: open root: %w", err)
	}
	s := &Store{root: root, lock: lock, baseURL: baseURL, basePath: basePath}
	if err := s.prepare(); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the root lock. Readers already open keep working.
func (s *Store) Close() error {
	return errors.Join(s.root.Close(), s.lock.Close())
}

// Capabilities reports that signed URLs point at this host, which a model
// vendor on the public internet cannot reach.
func (s *Store) Capabilities() blob.Caps { return blob.Caps{PublicURLReachable: false} }

func parseBase(raw string) (baseURL, basePath string, err error) {
	raw = strings.TrimSuffix(raw, "/")
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && !strings.HasPrefix(u.Path, "/")) {
		return "", "", fmt.Errorf("localfs: BaseURL %q must be an absolute URL or a path without query", raw)
	}
	return raw, u.Path, nil
}

// prepare empties tmp, ensures obj, checks hard links and loads the key.
func (s *Store) prepare() error {
	if err := s.root.RemoveAll(tmpDir); err != nil {
		return fmt.Errorf("localfs: clear tmp: %w", err)
	}
	for _, d := range []string{tmpDir, objDir} {
		if err := s.root.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("localfs: create %s: %w", d, err)
		}
	}
	if err := s.probeLink(); err != nil {
		return err
	}
	secret, err := s.loadSecret()
	if err != nil {
		return err
	}
	s.secret = secret
	return nil
}

func (s *Store) probeLink() error {
	a, b := tmpDir+"/probe", tmpDir+"/probe.link"
	if err := s.root.WriteFile(a, nil, 0o600); err != nil {
		return fmt.Errorf("localfs: probe: %w", err)
	}
	if err := s.root.Link(a, b); err != nil {
		return fmt.Errorf("localfs: file system cannot hard-link: %w", err)
	}
	return errors.Join(s.root.Remove(a), s.root.Remove(b))
}

// loadSecret reads the signing key, creating it on first start so signed
// URLs survive a restart. The root lock rules out a concurrent creator.
func (s *Store) loadSecret() ([]byte, error) {
	b, err := s.root.ReadFile(keyName)
	switch {
	case err == nil && len(b) == secretLen:
		return b, nil
	case err == nil:
		return nil, fmt.Errorf("localfs: %s holds %d bytes, want %d", keyName, len(b), secretLen)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("localfs: read %s: %w", keyName, err)
	}
	b = make([]byte, secretLen)
	rand.Read(b)
	tmp := tmpDir + "/" + keyName
	if err := s.writeSynced(tmp, b); err != nil {
		return nil, err
	}
	if err := s.root.Rename(tmp, keyName); err != nil {
		return nil, fmt.Errorf("localfs: install %s: %w", keyName, err)
	}
	return b, s.syncDir(".")
}
