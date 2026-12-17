package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/humio/cli/internal/api"
)

func tableResult(fieldOrder []string, rows ...map[string]interface{}) api.QueryResult {
	return api.QueryResult{
		Done:     true,
		Events:   rows,
		Metadata: api.QueryResultMetadata{IsAggregate: true, FieldOrder: fieldOrder},
	}
}

func TestFormatFieldValue(t *testing.T) {
	ts := float64(1797412345678)
	wantTs := time.UnixMilli(1797412345678).Format(time.RFC3339Nano)

	tests := []struct {
		field string
		in    interface{}
		want  string
	}{
		{"@timestamp", ts, wantTs},
		{"@timestamp", "not a number", "not a number"},
		{"_sum", float64(2000000), "2000000"},
		{"_avg", 1.25, "1.25"},
		{"_count", "42", "42"},
	}

	for _, tt := range tests {
		if got := formatFieldValue(tt.field, tt.in); got != tt.want {
			t.Errorf("formatFieldValue(%q, %#v) = %q, want %q", tt.field, tt.in, got, tt.want)
		}
	}
}

func TestAggregatePrinterFormatsTimestamps(t *testing.T) {
	var buf bytes.Buffer
	p := newAggregatePrinter(&buf, true)
	p.print(tableResult([]string{"@timestamp", "status"},
		map[string]interface{}{"@timestamp": float64(1797412345678), "status": "200"},
		map[string]interface{}{"@timestamp": float64(1797412345999), "status": "500"},
	))

	got := buf.String()
	for _, ms := range []int64{1797412345678, 1797412345999} {
		want := time.UnixMilli(ms).Format(time.RFC3339Nano)
		if !strings.Contains(got, want) {
			t.Errorf("table should contain %q, got:\n%s", want, got)
		}
	}
	if strings.Contains(got, "e+12") {
		t.Errorf("table should not contain exponent-form timestamps, got:\n%s", got)
	}
}

func TestAggregatePrinterSingleValue(t *testing.T) {
	tests := []struct {
		field string
		value interface{}
		want  string
	}{
		{"@timestamp", float64(1797412345678), time.UnixMilli(1797412345678).Format(time.RFC3339Nano) + "\n"},
		{"_sum", float64(2000000), "2000000\n"},
		{"_count", "42", "42\n"},
	}

	for _, tt := range tests {
		var buf bytes.Buffer
		newAggregatePrinter(&buf, false).print(tableResult([]string{tt.field},
			map[string]interface{}{tt.field: tt.value},
		))
		if got := buf.String(); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.field, got, tt.want)
		}
	}
}
