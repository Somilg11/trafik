// This example limits each direct peer IP. Behind a proxy, supply an identity
// extractor that implements an explicit trust policy, or use authenticated IDs.
package main

import (
	"log"
	"net/http"
	"time"

	"github.com/Somilg11/trafik"
	"github.com/Somilg11/trafik/middleware"
)

func main() {
	limiter, err := trafik.New(trafik.Config{Algorithm: trafik.SlidingWindowLog, Limit: 100, Window: time.Minute, MaxKeys: 10000})
	if err != nil {
		log.Fatal(err)
	}
	defer limiter.Close()
	handler := middleware.New(limiter, middleware.RemoteIP)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello\n"))
	}))
	server := &http.Server{Addr: "127.0.0.1:8080", Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	log.Print("listening on http://127.0.0.1:8080")
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Print(err)
	}
}
