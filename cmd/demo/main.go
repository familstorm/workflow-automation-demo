// Command demo runs one good case and one failure case against a stand-in chat service.
// It needs no account and no network.
package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/familstorm/workflow-automation-demo/internal/intake"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "workflow-demo")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	var down atomic.Bool
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer chat.Close()

	s := &intake.Service{
		Dir: dir, ChatURL: chat.URL, Secret: []byte("demo-only"),
		Waits: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}, Client: chat.Client(),
		Log: slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}
				return a
			},
		})),
	}
	form := httptest.NewServer(s)
	defer form.Close()

	fmt.Println("1. Good case: the entry is stored and the message is sent")
	if err := submit(form.URL, s.Secret, `{"id":"form-1","name":"Example Bakery","email":"hello@bakery.example","message":"Can you quote a website?"}`); err != nil {
		return err
	}
	fmt.Println("\n2. Failure case: the chat service is down")
	down.Store(true)
	if err := submit(form.URL, s.Secret, `{"id":"form-2","name":"Sample Studio","email":"team@studio.example","message":"Our export stopped"}`); err != nil {
		return err
	}
	fmt.Println("\n3. The chat service is back: send the failed message again")
	down.Store(false)
	sent, left, err := s.Replay(context.Background())
	if err != nil {
		return err
	}
	fmt.Printf("sent %d, still failing %d\n", sent, left)

	rows, err := os.ReadFile(filepath.Join(dir, "entries.csv"))
	if err != nil {
		return err
	}
	fmt.Printf("\nentries.csv\n%s", rows)
	return nil
}

func submit(url string, secret []byte, body string) error {
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBufferString(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-Signature", intake.Sign(secret, []byte(body)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	fmt.Println("form service got", res.Status)
	return nil
}
