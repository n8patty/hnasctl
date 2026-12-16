package output

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// Format identifies the CLI output format.
type Format string

const (
	FormatTable       Format = "table"
	FormatWide        Format = "wide"
	FormatJSON        Format = "json"
	FormatJSONCompact Format = "json-compact"
	FormatNDJSON      Format = "ndjson"
	FormatCSV         Format = "csv"
	FormatTSV         Format = "tsv"
	FormatQuiet       Format = "quiet"
)

// ParseFormat validates and normalizes an output format string.
func ParseFormat(s string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "table":
		return FormatTable, nil
	case "wide":
		return FormatWide, nil
	case "json":
		return FormatJSON, nil
	case "json-compact", "compact":
		return FormatJSONCompact, nil
	case "ndjson", "jsonl":
		return FormatNDJSON, nil
	case "csv":
		return FormatCSV, nil
	case "tsv":
		return FormatTSV, nil
	case "quiet", "id", "ids":
		return FormatQuiet, nil
	default:
		return "", fmt.Errorf("unsupported output format %q (valid: table, wide, json, json-compact, ndjson, csv, tsv, quiet)", s)
	}
}

// Options controls formatting behavior.
type Options struct {
	Format    Format
	NoHeaders bool
	RawBytes  bool
}

// TableSpec holds tabular representation alongside raw/structured data for JSON/NDJSON modes.
type TableSpec struct {
	Headers     []string
	WideHeaders []string
	Rows        [][]string
	WideRows    [][]string
	IDs         []string
	RawJSON     []byte // Optional raw API payload for lossless -o json output
	Data        any    // Structured Go data for JSON/NDJSON fallback
}

// Write renders TableSpec to w using a 64 KiB buffered writer for high throughput.
func Write(w io.Writer, opts Options, spec TableSpec) (retErr error) {
	bw := bufio.NewWriterSize(w, 64*1024)
	defer func() {
		if flushErr := bw.Flush(); flushErr != nil && retErr == nil {
			retErr = flushErr
		}
	}()

	switch opts.Format {
	case FormatJSON:
		return writeJSON(bw, spec.RawJSON, spec.Data, true)
	case FormatJSONCompact:
		return writeJSON(bw, spec.RawJSON, spec.Data, false)
	case FormatNDJSON:
		return writeNDJSON(bw, spec.Data)
	case FormatQuiet:
		for _, id := range spec.IDs {
			if _, err := fmt.Fprintln(bw, id); err != nil {
				return err
			}
		}
		return nil
	case FormatCSV:
		headers, rows := selectColumns(spec, false)
		cw := csv.NewWriter(bw)
		if !opts.NoHeaders && len(headers) > 0 {
			if err := cw.Write(headers); err != nil {
				return err
			}
		}
		for _, row := range rows {
			if err := cw.Write(row); err != nil {
				return err
			}
		}
		cw.Flush()
		return cw.Error()
	case FormatTSV:
		headers, rows := selectColumns(spec, false)
		if !opts.NoHeaders && len(headers) > 0 {
			if _, err := fmt.Fprintln(bw, strings.Join(headers, "\t")); err != nil {
				return err
			}
		}
		for _, row := range rows {
			if _, err := fmt.Fprintln(bw, strings.Join(row, "\t")); err != nil {
				return err
			}
		}
		return nil
	case FormatWide:
		headers, rows := selectColumns(spec, true)
		return writeTable(bw, headers, rows, opts.NoHeaders)
	default:
		headers, rows := selectColumns(spec, false)
		return writeTable(bw, headers, rows, opts.NoHeaders)
	}
}

// WriteRawJSON writes a raw JSON payload formatted according to opts.Format (pretty or compact).
func WriteRawJSON(w io.Writer, raw []byte, pretty bool) (retErr error) {
	bw := bufio.NewWriterSize(w, 64*1024)
	defer func() {
		if flushErr := bw.Flush(); flushErr != nil && retErr == nil {
			retErr = flushErr
		}
	}()
	return writeJSON(bw, raw, nil, pretty)
}

// WriteKeyValues writes a single-resource detail view (KEY   VALUE) or JSON/CSV/TSV.
func WriteKeyValues(w io.Writer, opts Options, pairs [][2]string, rawJSON []byte, data any) (retErr error) {
	bw := bufio.NewWriterSize(w, 64*1024)
	defer func() {
		if flushErr := bw.Flush(); flushErr != nil && retErr == nil {
			retErr = flushErr
		}
	}()

	switch opts.Format {
	case FormatJSON:
		return writeJSON(bw, rawJSON, data, true)
	case FormatJSONCompact:
		return writeJSON(bw, rawJSON, data, false)
	case FormatNDJSON:
		return writeJSON(bw, rawJSON, data, false)
	case FormatCSV:
		cw := csv.NewWriter(bw)
		if !opts.NoHeaders {
			_ = cw.Write([]string{"FIELD", "VALUE"})
		}
		for _, p := range pairs {
			_ = cw.Write([]string{p[0], p[1]})
		}
		cw.Flush()
		return cw.Error()
	case FormatTSV:
		if !opts.NoHeaders {
			_, _ = fmt.Fprintln(bw, "FIELD\tVALUE")
		}
		for _, p := range pairs {
			_, _ = fmt.Fprintf(bw, "%s\t%s\n", p[0], p[1])
		}
		return nil
	case FormatQuiet:
		if len(pairs) > 0 {
			_, err := fmt.Fprintln(bw, pairs[0][1])
			return err
		}
		return nil
	default:
		tw := tabwriter.NewWriter(bw, 0, 0, 2, ' ', 0)
		for _, p := range pairs {
			fmt.Fprintf(tw, "%s:\t%s\n", p[0], p[1])
		}
		return tw.Flush()
	}
}

func selectColumns(spec TableSpec, wide bool) ([]string, [][]string) {
	if wide && len(spec.WideHeaders) > 0 {
		return spec.WideHeaders, spec.WideRows
	}
	return spec.Headers, spec.Rows
}

func writeTable(w io.Writer, headers []string, rows [][]string, noHeaders bool) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if !noHeaders && len(headers) > 0 {
		if _, err := fmt.Fprintln(tw, strings.Join(headers, "\t")); err != nil {
			return err
		}
	}
	for _, row := range rows {
		if _, err := fmt.Fprintln(tw, strings.Join(row, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

func writeJSON(w io.Writer, raw []byte, data any, pretty bool) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && json.Valid(trimmed) {
		if pretty {
			var buf bytes.Buffer
			buf.Grow(len(trimmed) + len(trimmed)/4)
			if err := json.Indent(&buf, trimmed, "", "  "); err != nil {
				return err
			}
			buf.WriteByte('\n')
			_, err := w.Write(buf.Bytes())
			return err
		}
		var buf bytes.Buffer
		buf.Grow(len(trimmed) + 1)
		if err := json.Compact(&buf, trimmed); err != nil {
			return err
		}
		buf.WriteByte('\n')
		_, err := w.Write(buf.Bytes())
		return err
	}

	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(data)
}

func writeNDJSON(w io.Writer, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err == nil {
			var buf bytes.Buffer
			for _, item := range items {
				buf.Reset()
				if err := json.Compact(&buf, item); err != nil {
					return err
				}
				buf.WriteByte('\n')
				if _, err := w.Write(buf.Bytes()); err != nil {
					return err
				}
			}
			return nil
		}
	}
	_, err = fmt.Fprintf(w, "%s\n", trimmed)
	return err
}

// FormatBytes formats a byte count into binary units (KiB, MiB, GiB, TiB, PiB) or raw integer string.
func FormatBytes(n int64, raw bool) string {
	if raw {
		return fmt.Sprintf("%d", n)
	}
	if n == 0 {
		return "0 B"
	}
	neg := ""
	v := float64(n)
	if v < 0 {
		neg = "-"
		v = -v
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	u := 0
	for v >= 1024 && u < len(units)-1 {
		v /= 1024
		u++
	}
	if u == 0 {
		return fmt.Sprintf("%s%d B", neg, n)
	}
	if v >= 100 {
		return fmt.Sprintf("%s%.1f %s", neg, v, units[u])
	}
	return fmt.Sprintf("%s%.2f %s", neg, v, units[u])
}

// FormatPercent formats a percentage value cleanly.
func FormatPercent(p float64) string {
	if p <= 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", p)
}

// Dash replaces empty strings with "-" for readable tables.
func Dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// BoolYN formats a boolean as yes/no.
func BoolYN(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
