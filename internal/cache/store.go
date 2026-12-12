package cache

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	entryMagic = "GLIPPYCACHE\x01"
	entryVersion = "v1"
	headerSize = len(entryMagic) + sha256.Size + sha256.Size + 8
	temporaryRandomSize = 8
	// MaxEntrySize bounds one decoded cache value.
	MaxEntrySize = 16 << 20
)

// ErrConflict reports two valid values for one deterministic cache key.
var ErrConflict = errors.New("cache entry conflicts with an existing value")

// ErrStorage marks a failure of the cache's files, such as a directory that
// cannot be written, as opposed to a problem with the request.
var ErrStorage = errors.New("cache storage failed")

// markStorage marks a filesystem failure as ErrStorage.
func markStorage(err error) error {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	if (errors.As(err, &pathErr) || errors.As(err, &linkErr)) && !errors.Is(err, ErrStorage) {
		return fmt.Errorf("%w: %w", ErrStorage, err)
	}
	return err
}

type entryState uint8

const (
	entryMissing entryState = iota
	entryCorrupt
	entryValid
)

// Store is one rooted, content-verifying persistent cache.
type Store struct {
	mu sync.RWMutex
	root *os.Root
	closed bool
}

// Open creates or opens one normalized absolute cache root.
func Open(path string) (*Store, error) {
	return OpenValidated(path, nil)
}

// OpenValidated resolves a cache root, validates that immutable target, and
// then opens or creates it without following mutable path components. The
// validator runs before any directory is created.
func OpenValidated(path string, validate func(string) error) (*Store, error) {
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("cache root %q is not normalized absolute", path)
	}
	resolved, err := resolveProspectivePath(path)
	if err != nil {
		return nil, fmt.Errorf("resolve cache root: %w", err)
	}
	if validate != nil {
		if err := validate(resolved); err != nil {
			return nil, err
		}
	}
	root, err := openRootNoFollow(resolved)
	if err != nil {
		return nil, fmt.Errorf("open cache root: %w", err)
	}
	if err := root.MkdirAll(entryVersion, 0o700); err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("create cache version directory: %w", err)
	}
	return &Store{root: root}, nil
}

func resolveProspectivePath(path string) (string, error) {
	suffix := make([]string, 0)
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			for index := len(suffix) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, suffix[index])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", err
		}
		suffix = append(suffix, filepath.Base(path))
		path = parent
	}
}

func openRootNoFollow(path string) (*os.Root, error) {
	volume := filepath.VolumeName(path)
	anchor := volume + string(filepath.Separator)
	relative, err := filepath.Rel(anchor, path)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(anchor)
	if err != nil {
		return nil, err
	}
	if relative == "." {
		return root, nil
	}
	for _, component := range strings.Split(relative, string(filepath.Separator)) {
		information, statErr := root.Lstat(component)
		if errors.Is(statErr, fs.ErrNotExist) {
			if mkdirErr := root.Mkdir(component, 0o700);
				mkdirErr != nil && !errors.Is(mkdirErr, fs.ErrExist) {
				_ = root.Close()
				return nil, mkdirErr
			}
			information, statErr = root.Lstat(component)
		}
		if statErr != nil {
			_ = root.Close()
			return nil, statErr
		}
		if information.Mode() & os.ModeSymlink != 0 || !information.IsDir() {
			_ = root.Close()
			return nil, fmt.Errorf(
				"cache root component %q is not a directory",
				component,
			)
		}
		next, openErr := root.OpenRoot(component)
		if openErr != nil {
			_ = root.Close()
			return nil, openErr
		}
		opened, statErr := next.Stat(".")
		if statErr != nil || !os.SameFile(information, opened) {
			_ = next.Close()
			_ = root.Close()
			if statErr != nil {
				return nil, statErr
			}
			return nil, fmt.Errorf(
				"cache root component %q changed while opening",
				component,
			)
		}
		if closeErr := root.Close(); closeErr != nil {
			_ = next.Close()
			return nil, closeErr
		}
		root = next
	}
	return root, nil
}

// Close releases the rooted cache handle.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.root.Close()
}

// refreshInterval bounds how often a hit refreshes an entry's modification
// time, which Prune reads as its age, so a read stays a read nearly always.
const refreshInterval = time.Hour

// Get returns an independently owned verified payload. Missing and corrupt
// entries are cache misses so callers can recompute them. A hit on an entry
// older than an hour refreshes its modification time, so Prune keeps the
// entries runs still read.
func (s *Store) Get(ctx context.Context, key Key) (payload []byte, found bool, resultErr error) {
	defer func() {
		resultErr = markStorage(resultErr)
	}()
	if ctx == nil {
		return nil, false, fmt.Errorf("cache get requires a context")
	}
	if key == (Key{}) {
		return nil, false, fmt.Errorf("cache get requires a non-zero key")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if s == nil {
		return nil, false, fmt.Errorf("cache get requires a store")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, false, fmt.Errorf("cache store is closed")
	}
	payload, state, modified, err := s.load(key)
	if err != nil {
		return nil, false, err
	}
	if state != entryValid {
		return nil, false, nil
	}
	if err := s.refresh(key, modified); err != nil {
		return nil, false, err
	}
	return payload, true, nil
}

// refresh sets an entry's modification time to now when it is older than
// refreshInterval. An entry removed meanwhile needs no refresh.
func (s *Store) refresh(key Key, modified time.Time) error {
	now := time.Now()
	if now.Sub(modified) < refreshInterval {
		return nil
	}
	err := s.root.Chtimes(entryName(key), now, now)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("refresh cache entry: %w", err)
	}
	return nil
}

// Put atomically publishes one verified payload. A valid different value for
// the same key fails instead of hiding nondeterministic computation. Writing
// the value already stored refreshes it as a hit does.
func (s *Store) Put(ctx context.Context, key Key, payload []byte) (resultErr error) {
	return s.publish(ctx, key, payload, false)
}

// Replace atomically publishes one verified payload in place of whatever the
// key holds. It is for a caller that read the stored value and found it
// unusable, such as one that no longer decodes; without it such an entry
// would conflict with every later Put and miss on every run.
func (s *Store) Replace(ctx context.Context, key Key, payload []byte) (resultErr error) {
	return s.publish(ctx, key, payload, true)
}

func (s *Store) publish(
	ctx context.Context,
	key Key,
	payload []byte,
	replace bool,
) (resultErr error) {
	defer func() {
		resultErr = markStorage(resultErr)
	}()
	if ctx == nil {
		return fmt.Errorf("cache put requires a context")
	}
	if key == (Key{}) {
		return fmt.Errorf("cache put requires a non-zero key")
	}
	if len(payload) > MaxEntrySize {
		return fmt.Errorf(
			"cache payload is %d bytes; maximum is %d",
			len(payload),
			MaxEntrySize,
		)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return fmt.Errorf("cache put requires a store")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("cache store is closed")
	}
	existing, state, modified, err := s.load(key)
	if err != nil {
		return err
	}
	switch state {
	case entryValid:
		if bytes.Equal(existing, payload) {
			return s.refresh(key, modified)
		}
		if !replace {
			return fmt.Errorf("%w for key %s", ErrConflict, key)
		}
	case entryCorrupt:
		if err := s.root.Remove(entryName(key));
			err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove corrupt cache entry: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	shard := entryShard(key)
	if err := s.root.MkdirAll(shard, 0o700); err != nil {
		return fmt.Errorf("create cache shard: %w", err)
	}
	temporary, err := temporaryName(key)
	if err != nil {
		return err
	}
	file, err := s.root.OpenFile(temporary, os.O_WRONLY | os.O_CREATE | os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create cache temporary entry: %w", err)
	}
	defer func() {
		if err := s.root.Remove(temporary); err != nil && !errors.Is(err, fs.ErrNotExist) {
			resultErr = errors.Join(
				resultErr,
				fmt.Errorf("remove cache temporary entry: %w", err),
			)
		}
	}()
	encoded := encodeEntry(key, payload)
	// The entry is not synced: its envelope carries a digest of the
	// payload, so one a crash leaves torn reads as corrupt, which is a miss
	// that the next Put replaces. Syncing every small entry dominated runs
	// that write many of them.
	if _, err := file.Write(encoded); err != nil {
		_ = file.Close()
		return fmt.Errorf("write cache temporary entry: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close cache temporary entry: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if replace {
		// Rename replaces the entry atomically, so a concurrent reader sees
		// either the old entry or the new one.
		if err := s.root.Rename(temporary, entryName(key)); err != nil {
			return fmt.Errorf("publish cache entry: %w", err)
		}
		return nil
	}
	if err := s.root.Link(temporary, entryName(key)); err != nil {
		current, currentState, _, loadErr := s.load(key)
		if loadErr == nil && currentState == entryValid && bytes.Equal(current, payload) {
			return nil
		}
		if loadErr == nil && currentState == entryValid {
			return fmt.Errorf("%w for key %s", ErrConflict, key)
		}
		return fmt.Errorf("publish cache entry: %w", err)
	}
	return nil
}

func (s *Store) load(key Key) ([]byte, entryState, time.Time, error) {
	file, err := s.root.Open(entryName(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, entryMissing, time.Time{}, nil
	}
	if err != nil {
		return nil, entryMissing, time.Time{}, fmt.Errorf("open cache entry: %w", err)
	}
	defer file.Close()
	information, err := file.Stat()
	if err != nil {
		return nil, entryMissing, time.Time{}, fmt.Errorf("stat cache entry: %w", err)
	}
	if !information.Mode().IsRegular() ||
		information.Size() < int64(headerSize) ||
		information.Size() > int64(headerSize + MaxEntrySize) {
		return nil, entryCorrupt, time.Time{}, nil
	}
	encoded, err := io.ReadAll(io.LimitReader(file, int64(headerSize + MaxEntrySize + 1)))
	if err != nil {
		return nil, entryMissing, time.Time{}, fmt.Errorf("read cache entry: %w", err)
	}
	payload, valid := decodeEntry(key, encoded)
	if !valid {
		return nil, entryCorrupt, time.Time{}, nil
	}
	return payload, entryValid, information.ModTime(), nil
}

func encodeEntry(key Key, payload []byte) []byte {
	encoded := make([]byte, headerSize + len(payload))
	copy(encoded, entryMagic)
	offset := len(entryMagic)
	copy(encoded[offset:], key[:])
	offset += len(key)
	digest := sha256.Sum256(payload)
	copy(encoded[offset:], digest[:])
	offset += len(digest)
	binary.BigEndian.PutUint64(encoded[offset:], uint64(len(payload)))
	copy(encoded[headerSize:], payload)
	return encoded
}

func decodeEntry(key Key, encoded []byte) ([]byte, bool) {
	if len(encoded) < headerSize || string(encoded[:len(entryMagic)]) != entryMagic {
		return nil, false
	}
	offset := len(entryMagic)
	if !bytes.Equal(encoded[offset:offset + len(key)], key[:]) {
		return nil, false
	}
	offset += len(key)
	wantDigest := encoded[offset:offset + sha256.Size]
	offset += sha256.Size
	length := binary.BigEndian.Uint64(encoded[offset:offset + 8])
	if length > MaxEntrySize || length != uint64(len(encoded) - headerSize) {
		return nil, false
	}
	payload := encoded[headerSize:]
	gotDigest := sha256.Sum256(payload)
	if !bytes.Equal(gotDigest[:], wantDigest) {
		return nil, false
	}
	return bytes.Clone(payload), true
}

func entryShard(key Key) string {
	return filepath.Join(entryVersion, key.String()[:2])
}

func entryName(key Key) string {
	return filepath.Join(entryShard(key), key.String() + ".cache")
}

func temporaryName(key Key) (string, error) {
	var suffix [temporaryRandomSize]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", fmt.Errorf("create cache temporary name: %w", err)
	}
	return filepath.Join(
		entryShard(key),
		"." + key.String() + "." + hex.EncodeToString(suffix[:]) + ".tmp",
	), nil
}
