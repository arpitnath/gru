// Command testapi is the local API the gru evals run against. Its data is the same on every start.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	cfg := defaultConfig()
	port := flag.Int("port", 8089, "port to listen on")
	collection := flag.String("write-collection", "", "write the eval collection to this folder and exit")
	host := flag.String("host", "", "base URL written into the collection's environments (default http://127.0.0.1:<port>)")
	format := flag.String("format", "yaml", "format of the written collection: yaml (OpenCollection), postman or hurl")
	flag.BoolVar(&cfg.faults, "faults", false, "turn on the two planted faults")
	flag.DurationVar(&cfg.latency, "latency", 0, "how long every request waits before it is answered")
	flag.DurationVar(&cfg.jobDelay, "job-delay", cfg.jobDelay, "how long a job stays pending")
	flag.DurationVar(&cfg.tokenTTL, "token-ttl", 0, "how long a login token lasts (0 means it does not expire)")
	flag.Parse()

	if v := os.Getenv("EVAL_API_KEY"); v != "" {
		cfg.apiKey = v
	}
	if v := os.Getenv("EVAL_PASSWORD"); v != "" {
		cfg.password = v
	}
	if *host == "" {
		*host = fmt.Sprintf("http://127.0.0.1:%d", *port)
	}
	if *collection != "" {
		if err := writeCollection(*collection, *host, *format, cfg); err != nil {
			log.Fatal(err)
		}
		return
	}

	srv := &http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", *port), Handler: newServer(cfg), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
