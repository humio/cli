package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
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

	return "", fmt.Errorf("search does not support --format %q (supported: %s)", s, strings.Join(names, ", "))
}

// resolveSearchOutputFormat works out which output format search uses, and
// returns warnings to show the user.
//
// --format is a global flag, so it can be set by wrappers and aliases for
// every command. To keep such commands working, "text" and unsupported values
// fall back to the default output, and the search-specific --fmt and
// --json-progress flags take precedence over --format.
func resolveSearchOutputFormat(flag string, templateSet, jsonProgress bool) (searchOutputFormat, []string) {
	if flag == "text" {
		return searchOutputDefault, nil
	}

	format, err := parseSearchOutputFormat(flag)
	if err != nil {
		return searchOutputDefault, []string{err.Error() + "; using the default output"}
	}
	if format == searchOutputDefault {
		return format, nil
	}

	switch {
	case templateSet:
		return searchOutputDefault, []string{fmt.Sprintf("--fmt takes precedence over --format %q", flag)}
	case jsonProgress:
		return searchOutputDefault, []string{fmt.Sprintf("--json-progress takes precedence over --format %q", flag)}
	}
	return format, nil
}

// validateResult checks that the output format can be used for the result of
// the query. Live aggregate results are printed in full on every update, which
// only json can represent as a stream that parsers accept: one array per line.
func (o searchOutputOptions) validateResult(isAggregate bool) error {
	if !o.live || !isAggregate {
		return nil
	}
	switch o.format {
	case searchOutputNDJSON, searchOutputCSV, searchOutputTSV:
		return fmt.Errorf("--format %s can't be used for live aggregate results, because each update replaces the previous one; use --format json, which writes each update as one line", o.format)
	}
	return nil
}

// structuredPrinter writes search results as json, ndjson, csv or tsv.
//
// For aggregate results every call to print receives the complete result, so
// each one is written in full; validateResult makes sure that only json is
// used when that happens more than once. For event lists only events that have
// not been written before are written, ordered by timestamp.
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
	if !p.snapshots {
		rows = p.events.newEvents(result.Events)
		if len(rows) == 0 && p.prints > 0 {
			return
		}
		p.prints++
	}

	columns := resultColumns(result.Metadata.FieldOrder, rows)

	switch p.format {
	case searchOutputJSON:
		p.writeJSON(rows, columns)
	case searchOutputNDJSON:
		p.writeNDJSON(rows, columns)
	case searchOutputCSV, searchOutputTSV:
		p.writeDelimited(rows, columns)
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

func (p *structuredPrinter) writeDelimited(rows []map[string]interface{}, columns []string) {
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

	records := make([][]string, 0, len(rows)+1)
	if header {
		records = append(records, columns)
		p.headerWritten = true
	}
	for _, row := range rows {
		record := make([]string, len(columns))
		for i, column := range columns {
			record[i] = formatDelimitedValue(row[column])
		}
		records = append(records, record)
	}

	if p.format == searchOutputTSV {
		writeTSV(p.w, records)
		return
	}
	_ = csv.NewWriter(p.w).WriteAll(records)
}

// tsvEscaper escapes the characters that can't appear in a tsv field, the
// same way as PostgreSQL's text format and other tsv tools. Fields are never
// quoted, so the output can be read with tools such as cut and awk.
var tsvEscaper = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)

func writeTSV(w io.Writer, records [][]string) {
	var buf bytes.Buffer
	for _, record := range records {
		for i, field := range record {
			if i > 0 {
				buf.WriteByte('\t')
			}
			buf.WriteString(tsvEscaper.Replace(field))
		}
		buf.WriteByte('\n')
	}
	_, _ = w.Write(buf.Bytes())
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
