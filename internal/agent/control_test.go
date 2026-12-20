package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/singprobe/singprobe/internal/model"
)

func localController(t *testing.T, handler http.HandlerFunc) *controller {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := newController(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.client.CloseIdleConnections)
	return c
}

func TestSessionHeartbeatRetryRotationAndRevocation(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "credential")
	writeToken := func(token string) {
		t.Helper()
		if err := os.WriteFile(tokenPath, []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeToken(testToken("a"))
	var requests atomic.Int32
	c := localController(t, func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		var h model.Heartbeat
		if r.Method != "POST" || r.URL.Path != "/api/v1/agent/heartbeat" || r.URL.RawQuery != "" ||
			r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&h) != nil ||
			h.Results == nil || h.System.Version != model.Version {
			t.Error("invalid heartbeat envelope")
		}
		want := testToken("a")
		if n >= 4 {
			want = testToken("b")
		}
		if r.Header.Get("Authorization") != "Bearer "+want {
			t.Error("wrong authorization header")
		}
		if n == 2 || n == 3 {
			if len(h.Results) != 1 || h.Results[0].TargetID != 1 || h.Results[0].Status != "ok" {
				t.Errorf("retry round %d: %+v", n, h.Results)
			}
		} else if len(h.Results) != 0 {
			t.Errorf("unexpected old measurements in batch %d", n)
		}
		if n == 2 {
			http.Error(w, "not logged", http.StatusServiceUnavailable)
			return
		}
		if n == 5 {
			http.Error(w, "not logged", http.StatusUnauthorized)
			return
		}
		p := model.Plan{NodeID: 1, ServerTime: time.Now().Unix() - 95, Targets: []model.Target{}}
		if n == 1 || n == 4 {
			p.Targets = append(p.Targets, task("dns"))
		}
		_ = json.NewEncoder(w).Encode(p)
	})
	s := session{cfg: Config{TokenFile: tokenPath}, scheduler: newScheduler(fakeMeter(t)), controller: c, collector: newCollector()}
	defer s.scheduler.stop()
	if err := s.round(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-s.scheduler.results:
		// Force a 20s-old record on a controller whose clock is 95s behind.
		result.At -= 20
		s.scheduler.results <- result
	case <-time.After(2 * time.Second):
		t.Fatal("no measurement under the accepted plan")
	}
	if err := s.round(t.Context()); !errors.Is(err, statusError(503)) || len(s.pending) != 1 || len(s.scheduler.jobs) != 0 {
		t.Fatalf("failure did not stop jobs and retain a retry: %v", err)
	}
	if err := s.round(t.Context()); err != nil || len(s.pending) != 0 {
		t.Fatalf("retry: %v", err)
	}
	s.pending = []model.Result{{TargetID: 11, At: time.Now().Unix()}}
	s.scheduler.results <- model.Result{TargetID: 12, At: time.Now().Unix()}
	writeToken(testToken("b"))
	if err := s.round(t.Context()); err != nil || len(s.scheduler.jobs) != 1 {
		t.Fatalf("rotation: %v", err)
	}
	if err := s.round(t.Context()); !errors.Is(err, statusError(401)) || len(s.scheduler.jobs) != 0 {
		t.Fatalf("revocation did not stop polling: %v", err)
	}
}

func TestControllerRejectsRedirectBadClockAndLargePlans(t *testing.T) {
	var count atomic.Int32
	c := localController(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/heartbeat" {
			t.Error("credential was redirected")
		}
		switch count.Add(1) {
		case 1:
			w.Header().Set("Location", "/unauthorized")
			w.WriteHeader(http.StatusTemporaryRedirect)
		case 2:
			_ = json.NewEncoder(w).Encode(model.Plan{NodeID: 5, ServerTime: time.Now().Unix() - 300})
		case 3:
			_, _ = w.Write([]byte(strings.Repeat(" ", 129<<10)))
		default:
			_, _ = w.Write([]byte(testToken("x")))
		}
	})
	for i := 1; i <= 4; i++ {
		_, err := c.exchange(t.Context(), testToken("x"), model.Heartbeat{})
		if err == nil || strings.Contains(err.Error(), testToken("x")) || count.Load() != int32(i) {
			t.Fatalf("invalid controller response %d accepted or leaked", i)
		}
	}
}

func TestRunGracefulShutdownAndNoSecretsInLog(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	token := testToken("q")
	var seen atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(true)
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing token")
		}
		http.Error(w, token, http.StatusUnauthorized)
		cancel()
	}))
	defer srv.Close()
	var buf bytes.Buffer
	if err := Run(ctx, Config{Server: srv.URL, Token: token}, log.New(&buf, "", 0)); err != nil {
		t.Fatal(err)
	}
	if !seen.Load() || strings.Contains(buf.String(), token) {
		t.Error("missing heartbeat or credentials in logs")
	}
}
