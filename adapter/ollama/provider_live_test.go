package ollama

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	council "high-council"
)

// Live checks against a local Ollama on synthetic input. The variable names the
// model, so a run never loads one by accident:
//
//	HC_TEST_OLLAMA=qwen2.5:0.5b go test -run Live -v ./adapter/ollama
const liveURL = "http://127.0.0.1:11434"

const longPrompt = "Write the numbers from 1 to 2000 in English words, one per line. Do not stop early."

func liveProvider(t *testing.T, numCtx, numPredict int, format string) *Provider {
	t.Helper()
	model := os.Getenv("HC_TEST_OLLAMA")
	if model == "" {
		t.Skip("set HC_TEST_OLLAMA to a local model")
	}
	p, err := New(Config{URL: liveURL, Model: model, NumCtx: numCtx, NumPredict: numPredict, Format: json.RawMessage(format)})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLiveGenerate(t *testing.T) {
	p := liveProvider(t, 2048, 256, `{"type":"object","properties":{"color":{"type":"string"}},"required":["color"]}`)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	out, err := p.Generate(ctx, council.Envelope{Input: "Name one color of a clear daytime sky. Reply as JSON."})
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Color string }
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Color == "" {
		t.Fatalf("reply does not match the schema: %q, %v", out, err)
	}
	t.Logf("%q in %v", out, time.Since(start))
}

func TestLiveOverflowRejected(t *testing.T) {
	p := liveProvider(t, 256, 16, "")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, err := p.Generate(ctx, council.Envelope{Input: strings.Repeat("synthetic filler sentence. ", 400)})
	if err == nil || errors.Is(err, council.ErrTransient) {
		t.Fatalf("want a permanent failure for input larger than the context window, got %v", err)
	}
	t.Log(err)
}

// A cancelled request must free the server: with one slot, a short request sent
// right after would otherwise wait for the abandoned generation to finish.
func TestLiveCancelFreesServer(t *testing.T) {
	// The grammar keeps the model from stopping early.
	long := liveProvider(t, 8192, 1500, `{"type":"array","items":{"type":"integer"},"minItems":1000}`)
	short := liveProvider(t, 8192, 4096, `{"type":"boolean"}`)
	ask := func() time.Duration {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		start := time.Now()
		if _, err := short.Generate(ctx, council.Envelope{Input: "Is water wet? Reply true or false."}); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	ask() // load the model
	baseline := ask()

	full := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_, err := long.Generate(ctx, council.Envelope{Input: longPrompt})
	uncancelled := time.Since(full)

	cctx, ccancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := long.Generate(cctx, council.Envelope{Input: longPrompt})
		done <- err
	}()
	time.Sleep(uncancelled / 5) // wall clock: the server is a real process
	ccancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	after := ask()
	if uncancelled < 3*time.Second {
		t.Fatalf("the long request took only %v, too short to judge", uncancelled)
	}
	t.Logf("uncancelled %v (%v), baseline %v, after cancel %v", uncancelled, err, baseline, after)
	if after > uncancelled/2 {
		t.Fatal("the server kept generating after cancellation")
	}
}

// Server-side overlap is judged by when tokens arrive, not by when requests were sent.
func TestLiveOverlap(t *testing.T) {
	p := liveProvider(t, 2048, 200, "")
	body, err := json.Marshal(map[string]any{
		"model": p.config.Model, "stream": true, "think": false,
		"messages": []map[string]string{{"role": "user", "content": longPrompt}},
		"options":  map[string]int{"num_ctx": 2048, "num_predict": 200},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var first, last [2]time.Time
	var errs [2]error
	var wg sync.WaitGroup
	for i := range first {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, liveURL+"/api/chat", strings.NewReader(string(body)))
			if err != nil {
				errs[i] = err
				return
			}
			resp, err := p.client.Do(req)
			if err != nil {
				errs[i] = err
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				errs[i] = errors.New(resp.Status)
				return
			}
			lines := bufio.NewScanner(resp.Body)
			for lines.Scan() {
				if first[i].IsZero() {
					first[i] = time.Now()
				}
				last[i] = time.Now()
			}
			errs[i] = lines.Err()
		})
	}
	wg.Wait()
	if err := errors.Join(errs[0], errs[1]); err != nil {
		t.Fatal(err)
	}
	a, b := 0, 1
	if first[b].Before(first[a]) {
		a, b = b, a
	}
	t.Logf("first stream %v, second starts %v after it and ends %v after its start; overlap=%v",
		last[a].Sub(first[a]), first[b].Sub(first[a]), last[b].Sub(first[a]), first[b].Before(last[a]))
}
