// Command trafik replays a traffic trace against six isolated in-memory policies.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Somilg11/trafik/internal/replay"
)

func run(args []string, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("trafik", flag.ContinueOnError)
	flags.SetOutput(errOut)
	input := flags.String("input", "", "CSV or JSON traffic trace (required)")
	limit := flags.Int64("limit", 10, "quota per window and initial burst capacity")
	window := flags.Duration("window", time.Second, "quota window")
	jsonOutput := flags.Bool("json", false, "emit JSON instead of a terminal table")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *input == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: trafik -input trace.csv [-limit 10] [-window 1s] [-json]")
	}
	file, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer file.Close()
	events, err := replay.Read(file, strings.TrimPrefix(strings.ToLower(filepath.Ext(*input)), "."))
	if err != nil {
		return err
	}
	results, err := replay.Run(events, *limit, *window)
	if err != nil {
		return err
	}
	if *jsonOutput {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(results)
	}
	writer := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "ALGORITHM\tALLOWED\tREJECTED\tREJECT %\tPEAK ENTRIES\tMEAN RETRY\tMAX RETRY")
	for _, r := range results {
		fmt.Fprintf(writer, "%s\t%d\t%d\t%.2f\t%d\t%s\t%s\n", r.Algorithm, r.Allowed, r.Rejected, r.RejectionPercent, r.PeakEntries, time.Duration(r.MeanRetryUS)*time.Microsecond, time.Duration(r.MaxRetryUS)*time.Microsecond)
	}
	return writer.Flush()
}
func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
