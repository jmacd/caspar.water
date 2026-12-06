package fileexporter

import (
	"bytes"
	"errors"
	"os"
	"syscall"
	"testing"

	"go.uber.org/zap"
)

type faultedArchive struct {
	bytes.Buffer
	writeErr, afterClose, closeErr error
	partial, writes, closes        int
}

func (w *faultedArchive) Write(p []byte) (int, error) {
	w.writes++
	if w.writes > 2 {
		return 0, errors.New("unexpected third write")
	}
	if w.writeErr != nil {
		n, _ := w.Buffer.Write(p[:w.partial])
		return n, w.writeErr
	}
	return w.Buffer.Write(p)
}

func (w *faultedArchive) Close() error {
	w.closes++
	w.writeErr = w.afterClose
	return w.closeErr
}

func TestArchiveWriteRecovery(t *testing.T) {
	stale := &os.PathError{Op: "write", Path: "archive.json", Err: syscall.ESTALE}
	const record = `{"sample":1}`
	for _, tc := range []struct {
		name           string
		archive        *faultedArchive
		wantErr        error
		writes, closes int
		wantData       string
	}{
		{"reopen and replay", &faultedArchive{writeErr: stale}, nil, 2, 1, record + "\n"},
		{"stale close", &faultedArchive{writeErr: stale, closeErr: syscall.ESTALE}, nil, 2, 1, record + "\n"},
		{"still stale", &faultedArchive{writeErr: stale, afterClose: stale}, syscall.ESTALE, 2, 2, ""},
		{"partial record", &faultedArchive{writeErr: stale, partial: 3}, syscall.ESTALE, 1, 1, record[:3]},
		{"close failed", &faultedArchive{writeErr: stale, closeErr: syscall.EIO}, syscall.EIO, 1, 1, ""},
		{"disk full", &faultedArchive{writeErr: syscall.ENOSPC}, syscall.ENOSPC, 1, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &fileExporter{writer: tc.archive, logger: zap.NewNop()}
			err := exportMessageAsLine(e, []byte(record))
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("write error = %v, want %v", err, tc.wantErr)
			}
			if tc.archive.writes != tc.writes || tc.archive.closes != tc.closes || tc.archive.String() != tc.wantData {
				t.Errorf("got %d writes, %d closes, data %q; want %d, %d, %q",
					tc.archive.writes, tc.archive.closes, tc.archive.String(), tc.writes, tc.closes, tc.wantData)
			}
		})
	}
}
