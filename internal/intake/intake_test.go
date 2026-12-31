package intake

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setup starts a chat service that gives the listed answers in order, then 200.
func setup(t *testing.T, answers ...int) (*Service, *int) {
	t.Helper()
	calls := 0
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; calls <= len(answers) {
			w.WriteHeader(answers[calls-1])
		}
	}))
	t.Cleanup(chat.Close)
	return &Service{
		Dir: t.TempDir(), ChatURL: chat.URL, Secret: []byte("test"),
		Waits: []time.Duration{time.Millisecond, time.Millisecond}, Client: chat.Client(),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, &calls
}

func send(s *Service, body, signature string) int {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("X-Signature", signature)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Code
}

func file(t *testing.T, s *Service, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.Dir, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

const good = `{"id":"a1","name":"Example Bakery","email":"hello@bakery.example","message":"Hi"}`

func TestDelivery(t *testing.T) {
	tests := map[string]struct {
		answers []int
		calls   int
		failed  bool
	}{
		"works at once":              {nil, 1, false},
		"works on the third try":     {[]int{503, 429}, 3, false},
		"gives up after three tries": {[]int{500, 500, 500}, 3, true},
		"does not repeat a 400":      {[]int{400}, 1, true},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			s, calls := setup(t, tc.answers...)
			if code := send(s, good, Sign(s.Secret, []byte(good))); code != http.StatusAccepted {
				t.Fatalf("status = %d", code)
			}
			if *calls != tc.calls {
				t.Errorf("chat calls = %d, want %d", *calls, tc.calls)
			}
			if got := file(t, s, "failed.jsonl") != ""; got != tc.failed {
				t.Errorf("in failed.jsonl = %v, want %v", got, tc.failed)
			}
			if got := strings.Count(file(t, s, "entries.csv"), "a1"); got != 1 {
				t.Errorf("rows = %d, want 1", got)
			}
		})
	}
}

func TestSameEntryTwiceIsStoredOnce(t *testing.T) {
	s, calls := setup(t)
	for range 2 {
		if code := send(s, good, Sign(s.Secret, []byte(good))); code != http.StatusAccepted {
			t.Fatalf("status = %d", code)
		}
	}
	if rows := strings.Count(file(t, s, "entries.csv"), "\n"); rows != 1 || *calls != 1 {
		t.Fatalf("rows = %d, chat calls = %d, want 1 and 1", rows, *calls)
	}
}

func TestBadRequestsLeaveNoTrace(t *testing.T) {
	s, calls := setup(t)
	noEmail := `{"id":"a2","name":"A","email":"none"}`
	for name, tc := range map[string]struct {
		body, signature string
		want            int
	}{
		"wrong signature": {good, "00", 401},
		"no signature":    {good, "", 401},
		"not JSON":        {"{", Sign(s.Secret, []byte("{")), 400},
		"bad email":       {noEmail, Sign(s.Secret, []byte(noEmail)), 400},
	} {
		if code := send(s, tc.body, tc.signature); code != tc.want {
			t.Errorf("%s: status = %d, want %d", name, code, tc.want)
		}
	}
	if file(t, s, "entries.csv") != "" || *calls != 0 {
		t.Error("a rejected request was stored or sent")
	}
}

func TestReplayKeepsWhatStillFails(t *testing.T) {
	s, _ := setup(t, 400, 400, 400) // two entries fail, then the first replay fails
	for _, id := range []string{"b1", "b2"} {
		if err := s.Handle(t.Context(), Entry{ID: id, Name: "A", Email: "a@b.example"}); err != nil {
			t.Fatal(err)
		}
	}
	if sent, left, err := s.Replay(t.Context()); sent != 1 || left != 1 || err != nil {
		t.Fatalf("sent %d, left %d, err %v", sent, left, err)
	}
	if got := file(t, s, "failed.jsonl"); !strings.Contains(got, "b1") || strings.Contains(got, "b2") {
		t.Fatalf("failed.jsonl = %q", got)
	}
}

func TestFormulaIsStoredAsText(t *testing.T) {
	s, _ := setup(t)
	if err := s.Handle(t.Context(), Entry{ID: "c1", Name: "=1+1", Email: "a@b.example"}); err != nil {
		t.Fatal(err)
	}
	if got := file(t, s, "entries.csv"); !strings.HasPrefix(got, "c1,'=1+1,") {
		t.Fatalf("entries.csv = %q", got)
	}
}

func TestLogHidesTheChatAddress(t *testing.T) {
	s, _ := setup(t)
	var log strings.Builder
	s.Log = slog.New(slog.NewTextHandler(&log, nil))
	s.ChatURL = "http://127.0.0.1:1/secret-token"
	if err := s.Handle(t.Context(), Entry{ID: "d1", Name: "A", Email: "a@b.example"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "did not answer") || strings.Contains(log.String(), "secret-token") {
		t.Fatalf("log = %s", log.String())
	}
}
