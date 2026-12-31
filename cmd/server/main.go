// Command server runs the workflow. With -replay it sends the failed messages again and stops.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/familstorm/workflow-automation-demo/internal/intake"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "server:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on")
	dir := flag.String("dir", "data", "folder for entries.csv and failed.jsonl")
	replay := flag.Bool("replay", false, "send the failed messages again, then stop")
	flag.Parse()
	chat, secret := os.Getenv("CHAT_WEBHOOK_URL"), os.Getenv("FORM_SECRET")
	if chat == "" || secret == "" {
		return fmt.Errorf("set CHAT_WEBHOOK_URL and FORM_SECRET")
	}
	if err := os.MkdirAll(*dir, 0o700); err != nil {
		return err
	}
	s := &intake.Service{
		Dir: *dir, ChatURL: chat, Secret: []byte(secret),
		Waits:  []time.Duration{time.Second, 4 * time.Second},
		Client: &http.Client{Timeout: 10 * time.Second},
		Log:    slog.New(slog.NewJSONHandler(os.Stderr, nil)),
	}
	if *replay {
		sent, left, err := s.Replay(context.Background())
		fmt.Printf("sent %d, still failing %d\n", sent, left)
		return err
	}
	mux := http.NewServeMux()
	mux.Handle("POST /form", s)
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	s.Log.Info("listening", "addr", *addr)
	return srv.ListenAndServe()
}
