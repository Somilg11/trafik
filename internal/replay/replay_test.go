package replay

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestReproducible(t *testing.T) {
	f, err := os.Open("../../testdata/boundary-burst.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	events, err := Read(f, "csv")
	if err != nil {
		t.Fatal(err)
	}
	first, err := Run(events, 10, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Run(events, 10, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(second)
	if string(a) != string(b) {
		t.Fatal("non-deterministic results")
	}
	if first[0].Allowed != 20 || first[1].Allowed != 10 || first[1].PeakEntries != 11 {
		t.Fatalf("boundary behavior: %+v", first)
	}
}
func TestInputValidation(t *testing.T) {
	for _, tc := range []struct{ format, input string }{
		{"csv", "wrong,key,cost\n"}, {"csv", "at_us,key,cost\n-1,a,1\n"},
		{"csv", "at_us,key,cost\n2,a,1\n1,a,1\n"}, {"csv", "at_us,key,cost\nx,a,1\n"},
		{"json", `[{"at_us":0,"key":"a","cost":0}]`},
		{"json", `[{"at_us":0,"key":"a","cost":1,"unknown":1}]`},
		{"json", `[] []`}, {"xml", `[]`},
	} {
		if _, err := Read(strings.NewReader(tc.input), tc.format); err == nil {
			t.Fatalf("accepted %q", tc.input)
		}
	}
}
func TestFormatsEquivalent(t *testing.T) {
	var parsed [][]Event
	for _, format := range []string{"csv", "json"} {
		f, err := os.Open("../../testdata/multi-user." + format)
		if err != nil {
			t.Fatal(err)
		}
		events, err := Read(f, format)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, events)
	}
	if !reflect.DeepEqual(parsed[0], parsed[1]) {
		t.Fatal("different traces")
	}
}

func TestRequiredJSONShape(t *testing.T) {
	for _, input := range []string{`null`, `{}`, `[{"key":"a","cost":1}]`, `[{"at_us":null,"key":"a","cost":1}]`} {
		if _, err := Read(strings.NewReader(input), "json"); err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
	for _, input := range []string{`[]`, `[{"at_us":0,"key":"a","cost":1}]`} {
		if _, err := Read(strings.NewReader(input), "json"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunRejectsUnvalidatedEvents(t *testing.T) {
	for _, events := range [][]Event{
		{{AtUS: -1, Key: "a", Cost: 1}},
		{{AtUS: 2, Key: "a", Cost: 1}, {AtUS: 1, Key: "a", Cost: 1}},
		{{AtUS: 0, Key: "", Cost: 1}},
	} {
		if _, err := Run(events, 10, time.Second); err == nil {
			t.Fatal("invalid events replayed")
		}
	}
}
