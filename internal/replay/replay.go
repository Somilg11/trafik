// Package replay runs isolated deterministic experiments against the real
// in-memory limiter. It never uses production storage or the system clock.
package replay

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/Somilg11/trafik"
)

// Event is a weighted request at an offset from the Unix epoch, in microseconds.
type Event struct {
	AtUS int64  `json:"at_us"`
	Key  string `json:"key"`
	Cost int64  `json:"cost"`
}

// Read accepts a JSON array or CSV with the exact header at_us,key,cost. Input
// must already be ordered by timestamp; equal timestamps preserve input order.
func Read(r io.Reader, format string) ([]Event, error) {
	var events []Event
	switch format {
	case "json":
		decoder := json.NewDecoder(r)
		decoder.DisallowUnknownFields()
		var rows []struct {
			AtUS *int64 `json:"at_us"`
			Key  string `json:"key"`
			Cost int64  `json:"cost"`
		}
		if err := decoder.Decode(&rows); err != nil {
			return nil, err
		}
		if rows == nil {
			return nil, fmt.Errorf("expected a JSON array, not null")
		}
		events = make([]Event, 0, len(rows))
		for i, row := range rows {
			if row.AtUS == nil {
				return nil, fmt.Errorf("event %d: at_us is required", i+1)
			}
			events = append(events, Event{AtUS: *row.AtUS, Key: row.Key, Cost: row.Cost})
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return nil, fmt.Errorf("expected a single JSON array")
		}
	case "csv":
		reader := csv.NewReader(r)
		reader.FieldsPerRecord = 3
		header, err := reader.Read()
		if err != nil {
			return nil, err
		}
		if header[0] != "at_us" || header[1] != "key" || header[2] != "cost" {
			return nil, fmt.Errorf("CSV header must be at_us,key,cost")
		}
		for line := 2; ; line++ {
			row, err := reader.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			at, err := strconv.ParseInt(row[0], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("line %d timestamp: %w", line, err)
			}
			cost, err := strconv.ParseInt(row[2], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("line %d cost: %w", line, err)
			}
			events = append(events, Event{at, row[1], cost})
		}
	default:
		return nil, fmt.Errorf("format must be csv or json")
	}
	if err := validateEvents(events); err != nil {
		return nil, err
	}
	return events, nil
}

func validateEvents(events []Event) error {
	for i, e := range events {
		// Bounded offsets avoid overflow on timestamp + maximum policy debt.
		if e.AtUS < 0 || e.AtUS > int64(365*24*time.Hour/time.Microsecond) || (i > 0 && e.AtUS < events[i-1].AtUS) {
			return fmt.Errorf("event %d: timestamps must be ordered offsets within one year", i+1)
		}
		if len(e.Key) == 0 || len(e.Key) > 1024 || e.Cost < 1 {
			return fmt.Errorf("event %d: invalid key or cost", i+1)
		}
	}
	return nil
}

// Result reports request counts (not weighted unit counts), retained logical
// state entries and denied-request retry delays in integer microseconds.
type Result struct {
	Algorithm        trafik.Algorithm `json:"algorithm"`
	Allowed          int              `json:"allowed"`
	Rejected         int              `json:"rejected"`
	RejectionPercent float64          `json:"rejection_percent"`
	PeakEntries      int              `json:"peak_entries"`
	MeanRetryUS      int64            `json:"mean_retry_us"`
	MaxRetryUS       int64            `json:"max_retry_us"`
}

// Run compares six policies with quota Limit/Window. Burst equals Limit for the
// three continuous-rate policies. This gives each policy the same initial
// capacity; their rolling quotas and boundary behavior are intentionally different.
func Run(events []Event, limit int64, window time.Duration) ([]Result, error) {
	if err := validateEvents(events); err != nil {
		return nil, err
	}
	algorithms := []trafik.Algorithm{trafik.FixedWindow, trafik.SlidingWindowLog, trafik.SlidingWindowCounter, trafik.TokenBucket, trafik.LeakyBucket, trafik.GCRA}
	var results []Result
	for _, algorithm := range algorithms {
		now := time.Unix(0, 0).UTC()
		l, err := trafik.New(trafik.Config{Algorithm: algorithm, Limit: limit, Window: window, Clock: func() time.Time { return now }})
		if err != nil {
			return nil, err
		}
		result := Result{Algorithm: algorithm}
		var retrySum int64
		for _, e := range events {
			now = time.UnixMicro(e.AtUS).UTC()
			d, err := l.AllowN(context.Background(), e.Key, e.Cost)
			if err != nil {
				l.Close()
				return nil, fmt.Errorf("%s: %w", algorithm, err)
			}
			if d.Allowed {
				result.Allowed++
			} else {
				result.Rejected++
				delay := d.RetryAfter.Microseconds()
				retrySum += delay
				if delay > result.MaxRetryUS {
					result.MaxRetryUS = delay
				}
			}
			if entries := l.Stats().Entries; entries > result.PeakEntries {
				result.PeakEntries = entries
			}
		}
		l.Close()
		if len(events) > 0 {
			result.RejectionPercent = 100 * float64(result.Rejected) / float64(len(events))
		}
		if result.Rejected > 0 {
			result.MeanRetryUS = retrySum / int64(result.Rejected)
		}
		results = append(results, result)
	}
	return results, nil
}
