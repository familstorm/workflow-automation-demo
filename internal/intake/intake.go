// Package intake takes a form entry, adds it to a spreadsheet file and posts a chat message.
package intake

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Entry is one submitted form. The form service gives each entry its own ID.
type Entry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Message string `json:"message"`
}

func (e Entry) validate() error {
	switch {
	case strings.TrimSpace(e.ID) == "":
		return errors.New("id is empty")
	case strings.TrimSpace(e.Name) == "":
		return errors.New("name is empty")
	case !strings.Contains(e.Email, "@"):
		return errors.New("email is not valid")
	}
	return nil
}

// Service holds the settings of the workflow.
type Service struct {
	Dir     string          // holds entries.csv and failed.jsonl
	ChatURL string          // incoming webhook of the chat tool
	Secret  []byte          // shared with the form service
	Waits   []time.Duration // pause before each new try
	Client  *http.Client
	Log     *slog.Logger

	mu sync.Mutex // one entry at a time: the files have a single writer
}

// Sign returns the signature that the form service sends in the X-Signature header.
func Sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// ServeHTTP receives one form entry.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		http.Error(w, "body is too large", http.StatusRequestEntityTooLarge)
		return
	}
	if !hmac.Equal([]byte(r.Header.Get("X-Signature")), []byte(Sign(s.Secret, body))) {
		s.Log.Warn("rejected", "reason", "wrong signature")
		http.Error(w, "wrong signature", http.StatusUnauthorized)
		return
	}
	var e Entry
	if err := json.Unmarshal(body, &e); err != nil {
		http.Error(w, "body is not valid JSON", http.StatusBadRequest)
		return
	}
	if err := e.validate(); err != nil {
		s.Log.Warn("rejected", "id", e.ID, "reason", err.Error())
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// The form service must not stop the work by closing the connection.
	if err := s.Handle(context.WithoutCancel(r.Context()), e); err != nil {
		http.Error(w, "the entry was not stored, send it again", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// Handle stores the entry, then posts the message. An error means that the entry is not stored.
// A failed message is not an error here: it goes to failed.jsonl for Replay.
func (s *Service) Handle(ctx context.Context, e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	known, err := s.stored(e.ID)
	if err != nil {
		return err
	}
	if known {
		s.Log.Info("skipped", "id", e.ID, "reason", "already stored")
		return nil
	}
	if err := s.store(e); err != nil {
		s.Log.Error("not stored", "id", e.ID, "error", err.Error())
		return err
	}
	s.Log.Info("stored", "id", e.ID)
	if err := s.post(ctx, e); err != nil {
		s.Log.Error("message failed", "id", e.ID, "error", err.Error())
		return s.keepFailed(e)
	}
	s.Log.Info("message sent", "id", e.ID)
	return nil
}

// Replay tries each failed message again and keeps the ones that still fail.
func (s *Service) Replay(ctx context.Context) (sent, left int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.Dir, "failed.jsonl")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	var keep bytes.Buffer
	for line := range bytes.Lines(b) {
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			return sent, left, fmt.Errorf("failed.jsonl: %w", err)
		}
		if err := s.post(ctx, e); err != nil {
			s.Log.Error("message failed again", "id", e.ID, "error", err.Error())
			keep.Write(line)
			left++
			continue
		}
		s.Log.Info("message sent", "id", e.ID)
		sent++
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, keep.Bytes(), 0o600); err != nil {
		return sent, left, err
	}
	return sent, left, os.Rename(tmp, path)
}

// post sends the chat message. It tries again after a network error, a 429 or a 5xx answer.
// Any other answer is final, because the same request would fail again.
func (s *Service) post(ctx context.Context, e Entry) error {
	body, err := json.Marshal(map[string]string{"text": fmt.Sprintf("New request from %s: %s", e.Name, e.Message)})
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		again, err := s.postOnce(ctx, body)
		if err == nil {
			return nil
		}
		if !again || try == len(s.Waits) {
			return fmt.Errorf("after %d tries: %w", try+1, err)
		}
		s.Log.Warn("message will be tried again", "id", e.ID, "try", try+1, "error", err.Error())
		select {
		case <-time.After(s.Waits[try]):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (s *Service) postOnce(ctx context.Context, body []byte) (again bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.ChatURL, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("the chat address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := s.Client.Do(req)
	if err != nil {
		// The full error holds the webhook address, which is a secret.
		return true, errors.New("the chat service did not answer")
	}
	defer res.Body.Close()
	if res.StatusCode < 300 {
		return false, nil
	}
	again = res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500
	return again, fmt.Errorf("the chat service answered %d", res.StatusCode)
}

func (s *Service) stored(id string) (bool, error) {
	f, err := os.Open(filepath.Join(s.Dir, "entries.csv"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if row[0] == cell(id) {
			return true, nil
		}
	}
}

func (s *Service) store(e Entry) error {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if err := w.Write([]string{cell(e.ID), cell(e.Name), cell(e.Email), cell(e.Message)}); err != nil {
		return err
	}
	w.Flush()
	return appendFile(filepath.Join(s.Dir, "entries.csv"), b.Bytes())
}

// cell stops a spreadsheet from running text that starts like a formula.
func cell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

func (s *Service) keepFailed(e Entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return appendFile(filepath.Join(s.Dir, "failed.jsonl"), append(b, '\n'))
}

func appendFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
