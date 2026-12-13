package output

import (
	"bytes"
	"strings"
	"testing"
)

func TestFormats(t *testing.T) {
	spec := TableSpec{
		Headers:     []string{"ID", "NAME"},
		WideHeaders: []string{"ID", "NAME", "EXTRA"},
		Rows:        [][]string{{"1", "alpha"}, {"2", "beta"}},
		WideRows:    [][]string{{"1", "alpha", "x"}, {"2", "beta", "y"}},
		IDs:         []string{"1", "2"},
		Data:        []map[string]string{{"id": "1", "name": "alpha"}, {"id": "2", "name": "beta"}},
	}

	for _, tc := range []struct {
		fmt  Format
		want string
	}{
		{FormatTable, "ID  NAME\n1   alpha\n2   beta\n"},
		{FormatWide, "ID  NAME   EXTRA\n1   alpha  x\n2   beta   y\n"},
		{FormatCSV, "ID,NAME\n1,alpha\n2,beta\n"},
		{FormatTSV, "ID\tNAME\n1\talpha\n2\tbeta\n"},
		{FormatQuiet, "1\n2\n"},
		{FormatNDJSON, "{\"id\":\"1\",\"name\":\"alpha\"}\n{\"id\":\"2\",\"name\":\"beta\"}\n"},
	} {
		var buf bytes.Buffer
		if err := Write(&buf, Options{Format: tc.fmt}, spec); err != nil {
			t.Fatalf("Write(%s): %v", tc.fmt, err)
		}
		if buf.String() != tc.want {
			t.Fatalf("Write(%s) =\n%q\nwant:\n%q", tc.fmt, buf.String(), tc.want)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	if got := FormatBytes(0, false); got != "0 B" {
		t.Fatalf("got %q", got)
	}
	if got := FormatBytes(1024*1024*1024, false); got != "1.00 GiB" {
		t.Fatalf("got %q", got)
	}
	if got := FormatBytes(1024, true); got != "1024" {
		t.Fatalf("got %q", got)
	}
}

func BenchmarkWriteLargeTable(b *testing.B) {
	rows := make([][]string, 1000)
	ids := make([]string, 1000)
	for i := range rows {
		rows[i] = []string{"fs-100", "production-finance-filesystem", "evs-1", "span-0", "MOUNTED", "2.00 TiB", "1.10 TiB", "55.0%"}
		ids[i] = "fs-100"
	}
	spec := TableSpec{
		Headers: []string{"ID", "LABEL", "EVS", "POOL", "STATUS", "CAPACITY", "USED", "USE%"},
		Rows:    rows,
		IDs:     ids,
	}
	var buf bytes.Buffer
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := Write(&buf, Options{Format: FormatTable}, spec); err != nil {
			b.Fatal(err)
		}
		if !strings.HasPrefix(buf.String(), "ID") {
			b.Fatal("bad output")
		}
	}
}
