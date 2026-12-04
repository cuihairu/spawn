// Package store hosts the package files (GP-105) on local disk: channel packages
// uploaded by partners are organized by version id and served read-only by the
// controlled download endpoint. Production deployments must mount a persistent
// volume and include it in backups (integration design §4 persistence plan);
// object storage (OSS/S3) implementations are left as a later replacement, and
// callers depend only on the narrow interface exposed by this file.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	// MaxPackageBytes per-package cap: channel packages are usually hundreds of MB;
	// 2 GiB covers reasonable packages and prevents abnormal uploads from filling
	// the disk (over-limit uploads are truncated mid-stream, never fully buffered
	// in memory).
	MaxPackageBytes = int64(2) << 30

	// PackageURLScheme is the storage_url scheme for platform-hosted packages:
	// package://<versionId><ext>; controlled download only allows versions with
	// this scheme.
	PackageURLScheme = "package://"
)

var (
	ErrPackageTooLarge = errors.New("package exceeds size limit")
	ErrPackageNotFound = errors.New("package not found")
)

// LocalPackageStore is the local-disk package store; concurrency-safe (writes
// go through a temp file + atomic rename).
type LocalPackageStore struct {
	dir      string
	maxBytes int64
}

// NewLocalPackageStore creates the storage root directory (idempotent); fails
// fast when the directory is not writable.
func NewLocalPackageStore(dir string) (*LocalPackageStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("package storage directory not configured")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create package storage directory failed: %w", err)
	}
	return &LocalPackageStore{dir: dir, maxBytes: MaxPackageBytes}, nil
}

// Save streams the package body to disk and returns (size, sha256hex, sanitized
// extension). Only the extension is taken from the file name (alphanumeric,
// <=10 chars, default .bin); the stored name is <versionId><ext>. The temp file
// is written first and renamed atomically, so a half-written package is never
// visible to the download endpoint; stale files from the same version's previous
// extension are cleaned up along the way (only the latest copy is kept).
func (s *LocalPackageStore) Save(versionID, fileName string, r io.Reader) (int64, string, string, error) {
	ext := sanitizeExt(fileName)
	tmp, err := os.CreateTemp(s.dir, ".upload-*")
	if err != nil {
		return 0, "", "", fmt.Errorf("create temp file failed: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = tmp.Close(); _ = os.Remove(tmpName) }

	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(r, s.maxBytes+1))
	if copyErr == nil && n > s.maxBytes {
		copyErr = ErrPackageTooLarge
	}
	if copyErr != nil {
		cleanup()
		return 0, "", "", copyErr
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return 0, "", "", fmt.Errorf("write package failed: %w", err)
	}
	final := filepath.Join(s.dir, versionID+ext)
	if err := os.Rename(tmpName, final); err != nil {
		_ = os.Remove(tmpName)
		return 0, "", "", fmt.Errorf("persist package failed: %w", err)
	}
	// Clean up stale packages of the same version with other extensions (best
	// effort; a failure does not affect this result)
	if stale, _ := filepath.Glob(filepath.Join(s.dir, versionID+".*")); len(stale) > 0 {
		for _, p := range stale {
			if p != final {
				_ = os.Remove(p)
			}
		}
	}
	return n, hex.EncodeToString(hasher.Sum(nil)), ext, nil
}

// Open opens the hosted package for the version (read-only) and returns its size.
// versionId comes from a database record (ver-uuid format); path separators are
// still rejected defensively.
func (s *LocalPackageStore) Open(versionID string) (*os.File, int64, error) {
	if versionID == "" || strings.ContainsAny(versionID, "/\\") ||
		strings.ContainsAny(versionID, "*?[]") {
		return nil, 0, ErrPackageNotFound
	}
	matches, err := filepath.Glob(filepath.Join(s.dir, versionID+".*"))
	if err != nil || len(matches) == 0 {
		return nil, 0, ErrPackageNotFound
	}
	f, err := os.Open(matches[0])
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, ErrPackageNotFound
		}
		return nil, 0, fmt.Errorf("open package failed: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("read package size failed: %w", err)
	}
	return f, st.Size(), nil
}

// sanitizeExt extracts the extension of the uploaded file name: lowercase,
// alphanumeric, 1-10 chars (no dot); anything else falls back to .bin to keep
// odd suffixes out of Content-Disposition/Content-Type.
func sanitizeExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	body := strings.TrimPrefix(ext, ".")
	if body == "" || len(body) > 10 {
		return ".bin"
	}
	for _, ch := range body {
		if !(ch >= 'a' && ch <= 'z') && !(ch >= '0' && ch <= '9') {
			return ".bin"
		}
	}
	return ext
}
