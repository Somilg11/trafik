// This helper is invoked from the repository root by check_lua.py. It uses only
// the core module and produces decisions for comparison with real Redis Lua.
package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/Somilg11/trafik"
)

type event struct {
	At   int64  `json:"at"`
	Key  string `json:"key"`
	Cost int64  `json:"cost"`
}
type scenario struct {
	Algorithm trafik.Algorithm `json:"algorithm"`
	Limit     int64            `json:"limit"`
	WindowUS  int64            `json:"window_us"`
	Burst     int64            `json:"burst"`
	Events    []event          `json:"events"`
}

func main() {
	var scenarios []scenario
	if err := json.NewDecoder(os.Stdin).Decode(&scenarios); err != nil {
		panic(err)
	}
	var results [][][4]int64
	for _, s := range scenarios {
		now := time.Unix(0, 0)
		l, err := trafik.New(trafik.Config{Algorithm: s.Algorithm, Limit: s.Limit, Window: time.Duration(s.WindowUS) * time.Microsecond, Burst: s.Burst, Clock: func() time.Time { return now }})
		if err != nil {
			panic(err)
		}
		var decisions [][4]int64
		for _, e := range s.Events {
			now = time.UnixMicro(e.At)
			d, err := l.AllowN(context.Background(), e.Key, e.Cost)
			if err != nil {
				panic(err)
			}
			allowed := int64(0)
			if d.Allowed {
				allowed = 1
			}
			decisions = append(decisions, [4]int64{allowed, d.Remaining, d.RetryAfter.Microseconds(), d.ResetAt.UnixMicro()})
		}
		l.Close()
		results = append(results, decisions)
	}
	if err := json.NewEncoder(os.Stdout).Encode(results); err != nil {
		panic(err)
	}
}
