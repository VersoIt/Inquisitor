package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
)

func TestWalkForwardFlagsRejectUnsafeInputBeforeConfigOrDatabase(t *testing.T) {
	valid := []string{"-run-id", "source_run_001", "-train-bars", "200", "-test-bars", "100", "-holdings", "1,2,4"}
	for _, extra := range [][]string{{"-train-bars", "0"}, {"-test-bars", "0"}, {"-holdings", "2,1"}, {"-holdings", "1,1"}, {"-holdings", "1,101"}, {"-holdings", "1"}, {"-min-train-trades", "201"}, {"-timeout", "0s"}, {"-timeout", "31m"}, {"-feature-lookback", "-1s"}, {"-quantity", "1e2147483647"}, {"-quantity", "NaN"}, {"-quantity", "0"}, {"-unknown"}, {"positional"}} {
		args := append(append([]string(nil), valid...), extra...)
		if _, err := parseOptions(args); err == nil {
			t.Fatal("unsafe flags accepted", extra)
		}
	}
	if _, err := parseOptions(valid); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-config", "must-not-be-opened.yaml"}, &out); err == nil || out.Len() != 0 || !strings.Contains(err.Error(), "run-id") {
		t.Fatal("invalid flags reached config I/O", err)
	}
}

type fakeHoldingRunner struct{ err error }

func (r fakeHoldingRunner) EvaluateHoldingWalkForward(context.Context, app.HoldingWalkForwardRequest) (app.HoldingWalkForwardResult, error) {
	return app.HoldingWalkForwardResult{}, r.err
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWalkForwardCommandPreservesReadAndOutputErrors(t *testing.T) {
	want := errors.New("source read failed")
	var out bytes.Buffer
	if err := execute(context.Background(), fakeHoldingRunner{err: want}, app.HoldingWalkForwardRequest{}, &out); !errors.Is(err, want) || out.Len() != 0 {
		t.Fatal("read failure became a report", err)
	}
	if err := execute(context.Background(), fakeHoldingRunner{}, app.HoldingWalkForwardRequest{}, failingWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("output failure hidden", err)
	}
}

func TestWalkForwardHelpDoesNotReadConfigOrDatabase(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-help"}, &out); err != nil || !strings.Contains(out.String(), "train-bars") || !strings.Contains(out.String(), "holdings") {
		t.Fatal("help unavailable", err)
	}
}
