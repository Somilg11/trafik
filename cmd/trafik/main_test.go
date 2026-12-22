package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestRun(t *testing.T) {
	for _, format := range []string{"table", "json"} {
		var out, errOut bytes.Buffer
		args := []string{"-input", "../../testdata/burst.csv"}
		if format == "json" {
			args = append(args, "-json")
		}
		if err := run(args, &out, &errOut); err != nil {
			t.Fatal(err)
		}
		if format == "json" && !json.Valid(out.Bytes()) {
			t.Fatal("invalid JSON")
		}
		if format == "table" && !bytes.Contains(out.Bytes(), []byte("ALGORITHM")) {
			t.Fatal("missing table")
		}
	}
	var out bytes.Buffer
	if err := run(nil, &out, &out); err == nil {
		t.Fatal("missing input accepted")
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }

func TestRunFailuresAndHelp(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		wantError bool
	}{
		{"help", []string{"-h"}, false},
		{"unknown flag", []string{"-unknown"}, true},
		{"missing file", []string{"-input", "missing.csv"}, true},
		{"extra argument", []string{"-input", "../../testdata/burst.csv", "extra"}, true},
		{"invalid limit", []string{"-input", "../../testdata/burst.csv", "-limit", "0"}, true},
		{"invalid window", []string{"-input", "../../testdata/burst.csv", "-window", "1ns"}, true},
		{"impossible weighted cost", []string{"-input", "../../testdata/multi-user.json", "-limit", "1"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := run(tc.args, &out, &errOut)
			if (err != nil) != tc.wantError {
				t.Fatalf("got error %v", err)
			}
			if tc.name == "help" && !bytes.Contains(errOut.Bytes(), []byte("Usage of trafik")) {
				t.Fatal("missing usage")
			}
		})
	}
	for _, args := range [][]string{{"-input", "../../testdata/burst.csv"}, {"-input", "../../testdata/burst.csv", "-json"}} {
		var errOut bytes.Buffer
		if err := run(args, brokenWriter{}, &errOut); err == nil {
			t.Fatal("lost output error")
		}
	}
}
