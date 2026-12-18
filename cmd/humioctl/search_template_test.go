package main

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/humio/cli/internal/api"
)

func aggregateResult(fieldOrder []string, rows ...map[string]interface{}) api.QueryResult {
	return api.QueryResult{
		Done:     true,
		Events:   rows,
		Metadata: api.QueryResultMetadata{IsAggregate: true, FieldOrder: fieldOrder},
	}
}

func eventResult(events ...map[string]interface{}) api.QueryResult {
	return api.QueryResult{Done: true, Events: events}
}

func event(id string, timestamp float64, rawstring string) map[string]interface{} {
	return map[string]interface{}{"@id": id, "@timestamp": timestamp, "@rawstring": rawstring}
}

func TestNewSearchPrinter(t *testing.T) {
	var buf bytes.Buffer
	tests := []struct {
		name        string
		isAggregate bool
		opts        searchOutputOptions
		want        interface{}
	}{
		{"event list", false, searchOutputOptions{}, &eventListPrinter{}},
		{"aggregate", true, searchOutputOptions{}, &aggregatePrinter{}},
		{"aggregate with --fmt", true, searchOutputOptions{template: "{a}", templateSet: true}, &eventListPrinter{}},
	}

	for _, tt := range tests {
		got := newSearchPrinter(&buf, tt.isAggregate, tt.opts)
		if reflect.TypeOf(got) != reflect.TypeOf(tt.want) {
			t.Errorf("%s: got %T, want %T", tt.name, got, tt.want)
		}
	}

	// The default --fmt value must not be applied to aggregate results.
	p := newSearchPrinter(&buf, true, searchOutputOptions{template: "{@timestamp} {@rawstring}"})
	if _, ok := p.(*aggregatePrinter); !ok {
		t.Errorf("aggregate results without an explicit --fmt should use the table printer, got %T", p)
	}
}

func TestAggregateTemplatePrinterKeepsOrderAndSnapshots(t *testing.T) {
	var buf bytes.Buffer
	p := newSearchPrinter(&buf, true, searchOutputOptions{template: "{status} {_count}", templateSet: true})

	// Rows carry @id and descending timestamps, as sort() results do. They
	// must be printed in the order given and in full on every snapshot.
	result := aggregateResult([]string{"status", "_count"},
		map[string]interface{}{"@id": "x", "@timestamp": float64(2), "status": "500", "_count": "9"},
		map[string]interface{}{"@id": "y", "@timestamp": float64(1), "status": "200", "_count": "3"},
	)
	p.print(result)
	p.print(result)

	want := "500 9\n200 3\n\n500 9\n200 3\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEventListPrinterSortsAndDeduplicates(t *testing.T) {
	var buf bytes.Buffer
	p := newEventListPrinter(&buf, "{@rawstring}")

	p.print(eventResult(event("b", 2, "second"), event("a", 1, "first")))
	p.print(eventResult(event("b", 2, "second"), event("c", 3, "third")))

	want := "first\nsecond\nthird\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}
