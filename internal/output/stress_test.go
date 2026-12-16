package output

import (
	"bytes"
	"errors"
	"testing"
)

type failingWriter struct{}

func (failingWriter) Write(p []byte) (int, error) {
	return 0, errors.New("broken pipe")
}

func TestWritePropagatesFlushError(t *testing.T) {
	err := Write(failingWriter{}, Options{Format: FormatTable}, TableSpec{
		Headers: []string{"ID"},
		Rows:    [][]string{{"1"}},
	})
	if err == nil {
		t.Fatal("expected broken pipe error from Write, got nil")
	}
}

func TestNDJSONEmptyNilSliceProducesZeroLines(t *testing.T) {
	var nilSlice []string
	var buf bytes.Buffer
	if err := Write(&buf, Options{Format: FormatNDJSON}, TableSpec{Data: nilSlice}); err != nil {
		t.Fatalf("Write NDJSON nil slice: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("expected 0 bytes for empty NDJSON slice, got %q", buf.String())
	}
}
