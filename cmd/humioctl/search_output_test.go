package main

import (
	"bytes"
	"reflect"
	"testing"
)

func TestParseSearchOutputFormat(t *testing.T) {
	for _, valid := range []string{"", "json", "ndjson", "csv", "tsv"} {
		if _, err := parseSearchOutputFormat(valid); err != nil {
			t.Errorf("parseSearchOutputFormat(%q) returned error: %v", valid, err)
		}
	}

	if _, err := parseSearchOutputFormat("yaml"); err == nil {
		t.Error("parseSearchOutputFormat(\"yaml\") should return an error")
	}
}

func TestSearchOutputOptionsValidate(t *testing.T) {
	if err := (searchOutputOptions{format: searchOutputCSV, templateSet: true}).validate(); err == nil {
		t.Error("--fmt together with --format should be rejected")
	}
	if err := (searchOutputOptions{format: searchOutputCSV}).validate(); err != nil {
		t.Errorf("--format alone should be accepted: %v", err)
	}
	if err := (searchOutputOptions{templateSet: true}).validate(); err != nil {
		t.Errorf("--fmt alone should be accepted: %v", err)
	}
}

func TestNewSearchPrinterWithFormat(t *testing.T) {
	var buf bytes.Buffer
	for _, isAggregate := range []bool{false, true} {
		got := newSearchPrinter(&buf, isAggregate, searchOutputOptions{format: searchOutputJSON})
		if _, ok := got.(*structuredPrinter); !ok {
			t.Errorf("isAggregate=%v with --format: got %T, want *structuredPrinter", isAggregate, got)
		}
	}
}

func TestResultColumns(t *testing.T) {
	rows := []map[string]interface{}{
		{"status": "200", "_count": "1", "zeta": "z"},
		{"status": "500", "alpha": "a"},
	}

	got := resultColumns([]string{"status", "_count", "missing"}, rows)
	want := []string{"status", "_count", "missing", "alpha", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resultColumns() = %v, want %v", got, want)
	}

	got = resultColumns(nil, rows)
	want = []string{"_count", "alpha", "status", "zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("resultColumns() without fieldOrder = %v, want %v", got, want)
	}
}

func TestStructuredPrinterAggregateCSV(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputCSV, true)
	p.print(aggregateResult([]string{"status", "_count", "note"},
		map[string]interface{}{"status": "200", "_count": "1234", "note": "a, \"b\"\nc", "@timestamp": float64(1797412345678)},
		map[string]interface{}{"status": "500", "_count": "2"},
	))

	want := "status,_count,note,@timestamp\n" +
		"200,1234,\"a, \"\"b\"\"\nc\",1797412345678\n" +
		"500,2,,\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStructuredPrinterAggregateTSV(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputTSV, true)
	p.print(aggregateResult([]string{"name", "n"},
		map[string]interface{}{"name": "a\tb", "n": "1"},
		map[string]interface{}{"name": "c, d", "n": "2"},
	))

	want := "name\tn\n" +
		"\"a\tb\"\t1\n" +
		"c, d\t2\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestStructuredPrinterAggregateJSON(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputJSON, true)
	p.print(aggregateResult([]string{"status", "_count"},
		map[string]interface{}{"_count": "5", "status": "<200>"},
		map[string]interface{}{"status": "x", "@timestamp": float64(1797412345678)},
	))

	want := `[{"status":"<200>","_count":"5"},{"status":"x","@timestamp":1797412345678}]` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStructuredPrinterAggregateEmpty(t *testing.T) {
	var buf bytes.Buffer
	newStructuredPrinter(&buf, searchOutputJSON, true).print(aggregateResult(nil))
	if got := buf.String(); got != "[]\n" {
		t.Errorf("empty json result = %q, want %q", got, "[]\n")
	}
}

func TestStructuredPrinterAggregateLiveSnapshots(t *testing.T) {
	first := aggregateResult([]string{"k", "_count"}, map[string]interface{}{"k": "a", "_count": "1"})
	second := aggregateResult([]string{"k", "_count"}, map[string]interface{}{"k": "a", "_count": "2"})

	tests := []struct {
		format searchOutputFormat
		want   string
	}{
		{searchOutputJSON, `[{"k":"a","_count":"1"}]` + "\n" + `[{"k":"a","_count":"2"}]` + "\n"},
		{searchOutputNDJSON, `{"k":"a","_count":"1"}` + "\n\n" + `{"k":"a","_count":"2"}` + "\n"},
		{searchOutputCSV, "k,_count\na,1\n\nk,_count\na,2\n"},
	}

	for _, tt := range tests {
		var buf bytes.Buffer
		p := newStructuredPrinter(&buf, tt.format, true)
		p.print(first)
		p.print(second)
		if got := buf.String(); got != tt.want {
			t.Errorf("%s: got:\n%q\nwant:\n%q", tt.format, got, tt.want)
		}
	}
}

func TestStructuredPrinterEventListNDJSON(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputNDJSON, false)

	p.print(eventResult(event("b", 2, "second"), event("a", 1, "first")))
	p.print(eventResult(event("b", 2, "second"), event("c", 3, "third")))

	want := `{"@id":"a","@rawstring":"first","@timestamp":1}` + "\n" +
		`{"@id":"b","@rawstring":"second","@timestamp":2}` + "\n" +
		`{"@id":"c","@rawstring":"third","@timestamp":3}` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStructuredPrinterEventListJSON(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputJSON, false)

	p.print(eventResult())
	p.print(eventResult(event("a", 1, "first")))
	p.print(eventResult(event("a", 1, "first")))

	want := "[]\n" + `[{"@id":"a","@rawstring":"first","@timestamp":1}]` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestStructuredPrinterEventListCSVKeepsFirstColumns(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputCSV, false)

	p.print(eventResult(map[string]interface{}{"@id": "a", "@timestamp": float64(1), "x": "1"}))
	p.print(eventResult(map[string]interface{}{"@id": "b", "@timestamp": float64(2), "x": "2", "y": "new"}))

	want := "@id,@timestamp,x\na,1,1\nb,2,2\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatDelimitedValue(t *testing.T) {
	tests := []struct {
		in   interface{}
		want string
	}{
		{nil, ""},
		{"text", "text"},
		{float64(1797412345678), "1797412345678"},
		{float64(2000000), "2000000"},
		{1.5, "1.5"},
		{true, "true"},
		{[]interface{}{"a", "b"}, `["a","b"]`},
	}

	for _, tt := range tests {
		if got := formatDelimitedValue(tt.in); got != tt.want {
			t.Errorf("formatDelimitedValue(%#v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
