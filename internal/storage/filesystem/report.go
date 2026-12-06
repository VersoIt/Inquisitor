package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var ErrReportTooLarge = errors.New("report exceeds byte limit")

type ReportReceipt struct {
	Path   string
	Bytes  int64
	SHA256 string
}

type reportFile interface {
	io.Writer
	Name() string
	Sync() error
	Close() error
}

type reportFileOps struct {
	createTemp func(string, string) (reportFile, error)
	link       func(string, string) error
	remove     func(string) error
}

// ReportStore publishes completed files without replacing any destination. Its
// directory must be operator-controlled and support same-filesystem hard links.
type ReportStore struct {
	maxBytes int64
	ops      reportFileOps
}

func NewReportStore(maxBytes int64) *ReportStore {
	return &ReportStore{maxBytes: maxBytes, ops: reportFileOps{
		createTemp: func(dir, pattern string) (reportFile, error) { return os.CreateTemp(dir, pattern) },
		link:       os.Link,
		remove:     os.Remove,
	}}
}

// CheckReportDestination is an early failure check, not a reservation. The atomic
// link at publication still rejects a destination created by a concurrent writer.
func CheckReportDestination(path string) (string, error) {
	if path == "" || path != strings.TrimSpace(path) || strings.ContainsRune(path, 0) {
		return "", fmt.Errorf("report path must be nonempty and have no surrounding whitespace or NUL")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(abs); err == nil {
		return "", fmt.Errorf("report destination already exists: %w", os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect report destination: %w", err)
	}
	parent, err := os.Stat(filepath.Dir(abs))
	if err != nil {
		return "", fmt.Errorf("report parent must already exist: %w", err)
	}
	if !parent.IsDir() {
		return "", fmt.Errorf("report parent must be a directory")
	}
	return abs, nil
}

// WriteNew syncs and closes a private temporary file before publishing its name.
// On errors before the link, no final report is created. After the link, the
// receipt remains nonzero even on cleanup errors; a published report is never
// deleted to disguise an output error or a cancellation racing publication.
func (s *ReportStore) WriteNew(ctx context.Context, path string, encode func(io.Writer) error) (receipt ReportReceipt, err error) {
	if err := ctx.Err(); err != nil {
		return ReportReceipt{}, err
	}
	if s == nil || s.maxBytes <= 0 || encode == nil || s.ops.createTemp == nil || s.ops.link == nil || s.ops.remove == nil {
		return ReportReceipt{}, fmt.Errorf("report store requires a positive byte limit, encoder and file operations")
	}
	destination, err := CheckReportDestination(path)
	if err != nil {
		return ReportReceipt{}, err
	}
	f, err := s.ops.createTemp(filepath.Dir(destination), ".inquisitor-report-*")
	if err != nil {
		return ReportReceipt{}, fmt.Errorf("create private report: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, f.Close())
		}
		if cleanupErr := s.ops.remove(f.Name()); cleanupErr != nil {
			if receipt.Path != "" {
				err = errors.Join(err, fmt.Errorf("report published at %q, but private file cleanup failed: %w", receipt.Path, cleanupErr))
			} else {
				err = errors.Join(err, fmt.Errorf("remove incomplete private report: %w", cleanupErr))
			}
		}
	}()
	writer := &reportWriter{ctx: ctx, out: f, limit: s.maxBytes, digest: sha256.New()}
	encodeErr := encode(writer)
	if err := errors.Join(encodeErr, writer.err, ctx.Err()); err != nil {
		return ReportReceipt{}, err
	}
	if writer.written == 0 {
		return ReportReceipt{}, fmt.Errorf("empty report cannot be published")
	}
	if err := f.Sync(); err != nil {
		return ReportReceipt{}, fmt.Errorf("sync private report: %w", err)
	}
	closeErr := f.Close()
	closed = true
	if closeErr != nil {
		return ReportReceipt{}, fmt.Errorf("close private report: %w", closeErr)
	}
	if err := ctx.Err(); err != nil {
		return ReportReceipt{}, err
	}
	// Rename replaces existing files on some platforms. Link provides atomic
	// no-replace publication; unsupported filesystems fail without a fallback.
	if err := s.ops.link(f.Name(), destination); err != nil {
		return ReportReceipt{}, fmt.Errorf("publish new report: %w", err)
	}
	return ReportReceipt{Path: destination, Bytes: writer.written, SHA256: hex.EncodeToString(writer.digest.Sum(nil))}, nil
}

type reportWriter struct {
	ctx     context.Context
	out     io.Writer
	limit   int64
	written int64
	digest  hash.Hash
	err     error
}

func (w *reportWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.err = w.ctx.Err(); w.err != nil {
		return 0, w.err
	}
	if int64(len(p)) > w.limit-w.written {
		w.err = ErrReportTooLarge
		return 0, w.err
	}
	n, err := w.out.Write(p)
	if n < 0 || n > len(p) {
		w.err = fmt.Errorf("invalid report writer count")
		return 0, w.err
	}
	_, _ = w.digest.Write(p[:n])
	w.written += int64(n)
	if n != len(p) && err == nil {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}
