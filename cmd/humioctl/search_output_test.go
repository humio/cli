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

func TestResolveSearchOutputFormat(t *testing.T) {
	tests := []struct {
		name         string
		flag         string
		templateSet  bool
		jsonProgress bool
		want         searchOutputFormat
		warning      string
	}{
		{"not set", "", false, false, searchOutputDefault, ""},
		{"text", "text", false, false, searchOutputDefault, ""},
		{"json", "json", false, false, searchOutputJSON, ""},
		{"ndjson", "ndjson", false, false, searchOutputNDJSON, ""},
		{"csv", "csv", false, false, searchOutputCSV, ""},
		{"tsv", "tsv", false, false, searchOutputTSV, ""},
		{"unsupported", "yaml", false, false, searchOutputDefault, `search does not support --format "yaml" (supported: json, ndjson, csv, tsv); using the default output`},
		{"--fmt", "csv", true, false, searchOutputDefault, `--fmt takes precedence over --format "csv"`},
		{"--json-progress", "json", false, true, searchOutputDefault, `--json-progress takes precedence over --format "json"`},
		{"text with --fmt", "text", true, false, searchOutputDefault, ""},
		{"unsupported with --fmt", "yaml", true, false, searchOutputDefault, `search does not support --format "yaml" (supported: json, ndjson, csv, tsv); using the default output`},
	}

	for _, tt := range tests {
		got, warnings := resolveSearchOutputFormat(tt.flag, tt.templateSet, tt.jsonProgress)
		if got != tt.want {
			t.Errorf("%s: format = %q, want %q", tt.name, got, tt.want)
		}
		var want []string
		if tt.warning != "" {
			want = []string{tt.warning}
		}
		if !reflect.DeepEqual(warnings, want) {
			t.Errorf("%s: warnings = %q, want %q", tt.name, warnings, want)
		}
	}
}

func TestSearchOutputOptionsValidateResult(t *testing.T) {
	tests := []struct {
		format      searchOutputFormat
		live        bool
		isAggregate bool
		wantErr     bool
	}{
		{searchOutputNDJSON, true, true, true},
		{searchOutputCSV, true, true, true},
		{searchOutputTSV, true, true, true},
		{searchOutputJSON, true, true, false},
		{searchOutputDefault, true, true, false},
		{searchOutputCSV, false, true, false},
		{searchOutputCSV, true, false, false},
		{searchOutputNDJSON, true, false, false},
	}

	for _, tt := range tests {
		err := searchOutputOptions{format: tt.format, live: tt.live}.validateResult(tt.isAggregate)
		if (err != nil) != tt.wantErr {
			t.Errorf("format=%q live=%v aggregate=%v: err = %v, want error: %v", tt.format, tt.live, tt.isAggregate, err, tt.wantErr)
		}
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
	p.print(aggregateResult([]string{"name", "odd\tcolumn", "n"},
		map[string]interface{}{"name": "a\tb", "n": "1"},
		map[string]interface{}{"name": "line1\nline2\r", "n": "2"},
		map[string]interface{}{"name": `{"msg":"C:\\temp"}`, "n": "3"},
		map[string]interface{}{"name": " leading space", "odd\tcolumn": "c, d", "n": "4"},
	))

	want := "name\todd\\tcolumn\tn\n" +
		"a\\tb\t\t1\n" +
		"line1\\nline2\\r\t\t2\n" +
		`{"msg":"C:\\\\temp"}` + "\t\t3\n" +
		" leading space\tc, d\t4\n"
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

func TestStructuredPrinterAggregateLiveJSON(t *testing.T) {
	var buf bytes.Buffer
	p := newStructuredPrinter(&buf, searchOutputJSON, true)
	p.print(aggregateResult([]string{"k", "_count"}, map[string]interface{}{"k": "a", "_count": "1"}))
	p.print(aggregateResult([]string{"k", "_count"}, map[string]interface{}{"k": "a", "_count": "2"}))

	want := `[{"k":"a","_count":"1"}]` + "\n" + `[{"k":"a","_count":"2"}]` + "\n"
	if got := buf.String(); got != want {
		t.Errorf("got:\n%q\nwant:\n%q", got, want)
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
