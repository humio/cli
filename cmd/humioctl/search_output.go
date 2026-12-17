package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/humio/cli/internal/api"
)

type searchOutputFormat string

const (
	searchOutputDefault searchOutputFormat = ""
	searchOutputJSON    searchOutputFormat = "json"
	searchOutputNDJSON  searchOutputFormat = "ndjson"
	searchOutputCSV     searchOutputFormat = "csv"
	searchOutputTSV     searchOutputFormat = "tsv"
)

var searchOutputFormats = []searchOutputFormat{
	searchOutputJSON,
	searchOutputNDJSON,
	searchOutputCSV,
	searchOutputTSV,
}

func parseSearchOutputFormat(s string) (searchOutputFormat, error) {
	if s == "" {
		return searchOutputDefault, nil
	}

	names := make([]string, 0, len(searchOutputFormats))
	for _, f := range searchOutputFormats {
		if string(f) == s {
			return f, nil
		}
		names = append(names, string(f))
	}

	return "", fmt.Errorf("search does not support format %q, valid formats: %s", s, strings.Join(names, ", "))
}

func (o searchOutputOptions) validate() error {
	if o.format != searchOutputDefault && o.templateSet {
		return errors.New("--fmt and --format cannot be used together")
	}
	return nil
}

// structuredPrinter writes search results as json, ndjson, csv or tsv.
//
// For aggregate results every call to print receives the complete result, so
// each one is written in full. For event lists only events that have not been
// written before are written, ordered by timestamp.
type structuredPrinter struct {
	w         io.Writer
	format    searchOutputFormat
	snapshots bool
	events    *eventTracker
	prints    int

	// columns and headerWritten are used for csv and tsv output of event
	// lists, where the columns are fixed by the first events written.
	columns       []string
	headerWritten bool
}

func newStructuredPrinter(w io.Writer, format searchOutputFormat, isAggregate bool) *structuredPrinter {
	p := &structuredPrinter{
		w:         w,
		format:    format,
		snapshots: isAggregate,
	}
	if !isAggregate {
		p.events = newEventTracker()
	}
	return p
}

func (p *structuredPrinter) print(result api.QueryResult) {
	rows := result.Events
	if p.snapshots {
		if p.prints > 0 && p.format != searchOutputJSON {
			fmt.Fprintln(p.w)
		}
	} else {
		rows = p.events.newEvents(result.Events)
		if len(rows) == 0 && p.prints > 0 {
			return
		}
	}
	p.prints++

	columns := resultColumns(result.Metadata.FieldOrder, rows)

	switch p.format {
	case searchOutputJSON:
		p.writeJSON(rows, columns)
	case searchOutputNDJSON:
		p.writeNDJSON(rows, columns)
	case searchOutputCSV:
		p.writeDelimited(',', rows, columns)
	case searchOutputTSV:
		p.writeDelimited('\t', rows, columns)
	}
}

func (p *structuredPrinter) writeJSON(rows []map[string]interface{}, columns []string) {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, row := range rows {
		if i > 0 {
			buf.WriteByte(',')
		}
		writeJSONObject(&buf, row, columns)
	}
	buf.WriteString("]\n")
	_, _ = p.w.Write(buf.Bytes())
}

func (p *structuredPrinter) writeNDJSON(rows []map[string]interface{}, columns []string) {
	var buf bytes.Buffer
	for _, row := range rows {
		writeJSONObject(&buf, row, columns)
		buf.WriteByte('\n')
	}
	_, _ = p.w.Write(buf.Bytes())
}

func (p *structuredPrinter) writeDelimited(comma rune, rows []map[string]interface{}, columns []string) {
	header := true
	if !p.snapshots {
		if p.columns == nil && len(columns) > 0 {
			p.columns = columns
		}
		columns = p.columns
		header = !p.headerWritten
	}

	if len(columns) == 0 {
		return
	}

	cw := csv.NewWriter(p.w)
	cw.Comma = comma

	if header {
		_ = cw.Write(columns)
		p.headerWritten = true
	}

	record := make([]string, len(columns))
	for _, row := range rows {
		for i, column := range columns {
			record[i] = formatDelimitedValue(row[column])
		}
		_ = cw.Write(record)
	}

	cw.Flush()
}

// resultColumns returns the columns for a set of rows: the fields in
// fieldOrder first, then any other fields in the rows, sorted by name.
func resultColumns(fieldOrder []string, rows []map[string]interface{}) []string {
	seen := make(map[string]bool, len(fieldOrder))
	var columns []string
	for _, f := range fieldOrder {
		if !seen[f] {
			seen[f] = true
			columns = append(columns, f)
		}
	}

	var extra []string
	for _, row := range rows {
		for k := range row {
			if !seen[k] {
				seen[k] = true
				extra = append(extra, k)
			}
		}
	}
	sort.Strings(extra)

	return append(columns, extra...)
}

// writeJSONObject writes row as a JSON object with its keys in the order of
// columns. Fields missing from the row are left out.
func writeJSONObject(buf *bytes.Buffer, row map[string]interface{}, columns []string) {
	buf.WriteByte('{')
	first := true
	for _, column := range columns {
		v, ok := row[column]
		if !ok {
			continue
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		writeJSONValue(buf, column)
		buf.WriteByte(':')
		writeJSONValue(buf, v)
	}
	buf.WriteByte('}')
}

func writeJSONValue(buf *bytes.Buffer, v interface{}) {
	b, err := marshalJSON(v)
	if err != nil {
		buf.WriteString("null")
		return
	}
	buf.Write(b)
}

// marshalJSON is json.Marshal without escaping <, > and &, which would make
// values such as URLs harder to read.
func marshalJSON(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// formatDelimitedValue formats a value for csv and tsv output. Numbers are
// written in full rather than in exponent form, so timestamps stay readable
// by other tools.
func formatDelimitedValue(v interface{}) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		b, err := marshalJSON(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(b)
	}
}
