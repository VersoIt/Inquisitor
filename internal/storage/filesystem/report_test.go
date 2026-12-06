package filesystem

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func assertNoReportTemps(t *testing.T, dir string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, ".inquisitor-report-*"))
	if err != nil || len(paths) != 0 {
		t.Fatal("private report files leaked", paths, err)
	}
}

func TestReportStorePublishesExactSyncedBytesWithoutReplacement(t *testing.T) {
	for _, raw := range []string{"{\"result\":\"rejected\"}\n", strings.Repeat("x", 4096)} {
		t.Run(fmt.Sprintf("bytes_%d", len(raw)), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "report.json")
			store := NewReportStore(int64(len(raw)))
			var events []string
			original := store.ops
			store.ops.createTemp = func(dir, pattern string) (reportFile, error) {
				file, err := original.createTemp(dir, pattern)
				return &observedReportFile{reportFile: file, events: &events}, err
			}
			store.ops.link = func(from, to string) error {
				events = append(events, "link")
				if !reflect.DeepEqual(events, []string{"write", "sync", "close", "link"}) {
					t.Fatal("report published before sync/close", events)
				}
				if _, err := os.Lstat(to); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("final path visible before publication", err)
				}
				return original.link(from, to)
			}
			receipt, err := store.WriteNew(context.Background(), path, func(w io.Writer) error {
				_, err := io.WriteString(w, raw)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			digest := sha256.Sum256([]byte(raw))
			if err != nil || string(got) != raw || receipt.Path != path || receipt.Bytes != int64(len(raw)) || receipt.SHA256 != hex.EncodeToString(digest[:]) {
				t.Fatal("receipt does not bind exact file bytes", receipt, err)
			}
			called := false
			_, err = store.WriteNew(context.Background(), path, func(io.Writer) error { called = true; return nil })
			if !errors.Is(err, os.ErrExist) || called {
				t.Fatal("existing report was opened for replacement", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, after) {
				t.Fatal("existing bytes changed", err)
			}
			assertNoReportTemps(t, dir)
		})
	}
}

type observedReportFile struct {
	reportFile
	events   *[]string
	writeErr error
	syncErr  error
	closeErr error
	short    bool
}

func (f *observedReportFile) Write(p []byte) (int, error) {
	*f.events = append(*f.events, "write")
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	if f.short {
		n, _ := f.reportFile.Write(p[:len(p)/2])
		return n, nil
	}
	return f.reportFile.Write(p)
}

func (f *observedReportFile) Sync() error {
	*f.events = append(*f.events, "sync")
	if f.syncErr != nil {
		return f.syncErr
	}
	return f.reportFile.Sync()
}

func (f *observedReportFile) Close() error {
	*f.events = append(*f.events, "close")
	return errors.Join(f.reportFile.Close(), f.closeErr)
}

func TestReportStoreFailureMatrixNeverPublishesPartialEvidence(t *testing.T) {
	failure := errors.New("injected file failure")
	for _, stage := range []string{"create", "encode", "empty", "write", "ignored_write", "short_write", "size", "ignored_size", "sync", "close", "link", "cancel_before", "cancel_during_encode", "cancel_before_link"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "report.json")
			store := NewReportStore(1024)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var events []string
			original := store.ops
			store.ops.createTemp = func(dir, pattern string) (reportFile, error) {
				if stage == "create" {
					return nil, failure
				}
				file, err := original.createTemp(dir, pattern)
				if err != nil {
					return nil, err
				}
				observed := &observedReportFile{reportFile: file, events: &events}
				switch stage {
				case "write", "ignored_write":
					observed.writeErr = failure
				case "short_write":
					observed.short = true
				case "sync":
					observed.syncErr = failure
				case "close":
					observed.closeErr = failure
				}
				if stage == "cancel_before_link" {
					return &cancelOnClose{reportFile: observed, cancel: cancel}, nil
				}
				return observed, nil
			}
			store.ops.link = func(from, to string) error {
				events = append(events, "link")
				return failure
			}
			if stage == "size" || stage == "ignored_size" {
				store.maxBytes = 2
			}
			if stage == "cancel_before" {
				cancel()
			}
			receipt, err := store.WriteNew(ctx, path, func(w io.Writer) error {
				if stage == "encode" {
					_, _ = io.WriteString(w, "partial")
					return failure
				}
				if stage == "empty" {
					return nil
				}
				_, err := io.WriteString(w, "complete")
				if stage == "cancel_during_encode" {
					cancel()
					_, err = io.WriteString(w, "after cancellation")
				}
				if strings.HasPrefix(stage, "ignored_") {
					// An encoder ignoring writer errors still cannot publish.
					_, _ = io.WriteString(w, "another write")
					return nil
				}
				return err
			})
			if err == nil || receipt != (ReportReceipt{}) {
				t.Fatal("failure returned a success receipt", receipt, err)
			}
			if stage == "size" || stage == "ignored_size" {
				if !errors.Is(err, ErrReportTooLarge) {
					t.Fatal("size error lost", err)
				}
			} else if strings.HasPrefix(stage, "cancel_") {
				if !errors.Is(err, context.Canceled) {
					t.Fatal("context error lost", err)
				}
			} else if stage == "short_write" {
				if !errors.Is(err, io.ErrShortWrite) {
					t.Fatal("short write hidden", err)
				}
			} else if stage != "empty" && !errors.Is(err, failure) {
				t.Fatal("original I/O error lost", err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("incomplete report published", err)
			}
			for _, event := range events {
				if event == "link" && stage != "link" {
					t.Fatal("publication attempted after earlier failure", stage, events)
				}
			}
			assertNoReportTemps(t, dir)
		})
	}
}

func TestReportStoreRefusesDestinationCreatedAfterPreflight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	receipt, err := NewReportStore(1024).WriteNew(context.Background(), path, func(w io.Writer) error {
		if err := os.WriteFile(path, []byte("concurrent winner"), 0600); err != nil {
			return err
		}
		_, err := io.WriteString(w, "must not replace winner")
		return err
	})
	if !errors.Is(err, os.ErrExist) || receipt != (ReportReceipt{}) {
		t.Fatal("preflight race allowed replacement", receipt, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "concurrent winner" {
		t.Fatal("concurrent destination was changed", err)
	}
	assertNoReportTemps(t, dir)
}

func TestReportStoreEnforcesCumulativeByteLimit(t *testing.T) {
	for _, limit := range []int64{2, 3} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "report.json")
			receipt, err := NewReportStore(limit).WriteNew(context.Background(), path, func(w io.Writer) error {
				for _, chunk := range []string{"a", "b", "c"} {
					if _, err := io.WriteString(w, chunk); err != nil {
						return err
					}
				}
				return nil
			})
			if limit == 2 {
				if !errors.Is(err, ErrReportTooLarge) || receipt != (ReportReceipt{}) {
					t.Fatal("chunked encoding bypassed size limit", receipt, err)
				}
			} else if err != nil || receipt.Bytes != 3 {
				t.Fatal("exact size limit rejected", receipt, err)
			}
			assertNoReportTemps(t, dir)
		})
	}
}

func TestReportStorePreservesEncodeErrorAndReportsIncompleteFileCleanupFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	store := NewReportStore(1024)
	encodeErr, removeErr := errors.New("encode failed"), errors.New("cleanup denied")
	var private string
	store.ops.remove = func(path string) error { private = path; return removeErr }
	receipt, err := store.WriteNew(context.Background(), path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "incomplete")
		return encodeErr
	})
	if receipt != (ReportReceipt{}) || !errors.Is(err, encodeErr) || !errors.Is(err, removeErr) {
		t.Fatal("cleanup failure hid failed encoding", receipt, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("incomplete report published", err)
	}
	if err := os.Remove(private); err != nil {
		t.Fatal(err)
	}
	assertNoReportTemps(t, dir)
}

type cancelOnClose struct {
	reportFile
	cancel context.CancelFunc
}

func (f *cancelOnClose) Close() error {
	err := f.reportFile.Close()
	f.cancel()
	return err
}

func TestReportStoreConcurrentWritersHaveExactlyOneCompleteWinner(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	store := NewReportStore(1024)
	const writers = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	type result struct {
		receipt ReportReceipt
		err     error
		raw     string
	}
	results := make(chan result, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			raw := fmt.Sprintf("complete report from writer %d\n", i)
			receipt, err := store.WriteNew(context.Background(), path, func(w io.Writer) error {
				_, err := io.WriteString(w, raw)
				return err
			})
			results <- result{receipt, err, raw}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	var winner result
	for r := range results {
		if r.err == nil {
			winners++
			winner = r
		} else if !errors.Is(r.err, os.ErrExist) || r.receipt != (ReportReceipt{}) {
			t.Fatal("losing writer did not fail closed", r.err)
		}
	}
	raw, err := os.ReadFile(path)
	if winners != 1 || err != nil || string(raw) != winner.raw || winner.receipt.Bytes != int64(len(raw)) {
		t.Fatal("concurrent writers replaced or mixed reports", winners, string(raw), err)
	}
	assertNoReportTemps(t, dir)
}

func TestReportStoreKeepsPublishedReceiptOnCleanupFailureOrLateCancellation(t *testing.T) {
	for _, stage := range []string{"cleanup", "late_cancel", "both"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "report.json")
			store := NewReportStore(1024)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			original := store.ops
			failure := errors.New("private cleanup failed")
			store.ops.link = func(from, to string) error {
				if err := original.link(from, to); err != nil {
					return err
				}
				if stage != "cleanup" {
					cancel()
				}
				return nil
			}
			var private string
			store.ops.remove = func(path string) error {
				private = path
				if stage != "late_cancel" {
					return failure
				}
				return original.remove(path)
			}
			receipt, err := store.WriteNew(ctx, path, func(w io.Writer) error { _, err := io.WriteString(w, "complete"); return err })
			if receipt.Path != path || receipt.Bytes != 8 || (stage == "late_cancel" && err != nil) || (stage != "late_cancel" && !errors.Is(err, failure)) {
				t.Fatal("publication state hidden", receipt, err)
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil || string(raw) != "complete" {
				t.Fatal("published evidence deleted", readErr)
			}
			if stage != "late_cancel" {
				if !strings.Contains(err.Error(), "published") {
					t.Fatal("cleanup error hid successful publication", err)
				}
				if err := os.Remove(private); err != nil {
					t.Fatal(err)
				}
			}
			assertNoReportTemps(t, dir)
		})
	}
}

func TestReportStoreRejectsUnsafeDestinationsAndConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", " ", " leading.json", "trailing.json ", "bad\x00.json", dir, path, filepath.Join(dir, "missing", "report.json"), filepath.Join(path, "report.json")} {
		if _, err := CheckReportDestination(path); err == nil {
			t.Fatal("unsafe destination accepted", path)
		}
	}
	for _, store := range []*ReportStore{nil, {}, NewReportStore(0), NewReportStore(-1)} {
		receipt, err := store.WriteNew(context.Background(), filepath.Join(dir, "new.json"), func(io.Writer) error { return nil })
		if err == nil || receipt != (ReportReceipt{}) {
			t.Fatal("invalid store used", err)
		}
	}
	if _, err := NewReportStore(100).WriteNew(context.Background(), filepath.Join(dir, "new.json"), nil); err == nil {
		t.Fatal("nil encoder accepted")
	}
	assertNoReportTemps(t, dir)
}

func TestReportStoreDoesNotFollowExistingSymlinkDestinations(t *testing.T) {
	dir := t.TempDir()
	for _, dangling := range []bool{false, true} {
		t.Run(fmt.Sprint(dangling), func(t *testing.T) {
			target := filepath.Join(dir, fmt.Sprintf("target-%t", dangling))
			if !dangling {
				if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			link := filepath.Join(dir, fmt.Sprintf("link-%t", dangling))
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink creation unavailable: %v", err)
			}
			if _, err := CheckReportDestination(link); !errors.Is(err, os.ErrExist) {
				t.Fatal("symlink accepted as a fresh destination", err)
			}
			if !dangling {
				raw, err := os.ReadFile(target)
				if err != nil || string(raw) != "original" {
					t.Fatal("symlink target changed", err)
				}
			}
		})
	}
}
