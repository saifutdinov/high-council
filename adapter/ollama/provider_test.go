package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	council "high-council"
)

const secret = "private actor context"

func fakeServer(t *testing.T, show string, chat http.HandlerFunc) *Provider {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(show)) })
	mux.HandleFunc("POST /api/chat", chat)
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	p, err := New(Config{URL: s.URL, Model: "qwen3.5:9b", NumCtx: 4096, NumPredict: 512, Format: json.RawMessage(`"json"`)})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func reply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		// Following a redirect would fail as transient, not permanent.
		w.Header().Set("Location", "http://127.0.0.1:1/elsewhere")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func generate(ctx context.Context, p *Provider) (string, error) {
	return p.Generate(ctx, council.Envelope{World: "w", Run: "r", Task: "t", Input: secret, Attempt: 1})
}

const ok = `{"message":{"role":"assistant","content":"candidate"},"done":true,"done_reason":"stop"}`

func TestRequest(t *testing.T) {
	p := fakeServer(t, `{}`, func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		want := `{"format":"json","messages":[{"content":"` + secret + `","role":"user"}],"model":"qwen3.5:9b:local","options":{"num_ctx":4096,"num_predict":512},"shift":false,"stream":false,"think":false,"truncate":false}`
		if raw, _ := json.Marshal(got); string(raw) != want {
			t.Error(string(raw))
		}
		_, _ = w.Write([]byte(ok))
	})
	if v, err := generate(t.Context(), p); v != "candidate" || err != nil {
		t.Fatal(v, err)
	}
}

func TestFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status    int
		body      string
		transient bool
	}{
		"busy":         {503, secret, true},
		"rate":         {429, secret, true},
		"server":       {500, secret, true},
		"missing":      {404, secret, false},
		"rejected":     {400, secret, false},
		"redirect":     {307, secret, false},
		"malformed":    {200, `{"message":`, true},
		"unfinished":   {200, `{"message":{"content":"half"},"done":false}`, true},
		"length":       {200, `{"message":{"content":"half"},"done":true,"done_reason":"length"}`, true},
		"no reason":    {200, `{"message":{"content":"half"},"done":true}`, true},
		"overflow":     {400, secret, false},
		"oversized":    {200, `{"done":true,"message":{"content":"` + strings.Repeat("a", maxResponse) + `"}}`, false},
		"remote reply": {200, `{"remote_host":"https://example.invalid","done":true,"message":{"content":"x"}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			v, err := generate(t.Context(), fakeServer(t, `{}`, reply(tc.status, tc.body)))
			if v != "" || err == nil || errors.Is(err, council.ErrTransient) != tc.transient || strings.Contains(err.Error(), secret) {
				t.Fatal(v, err)
			}
		})
	}
}

func TestRemoteModelNeverReceivesContext(t *testing.T) {
	for _, show := range []string{`{"remote_host":"https://example.invalid"}`, `{"remote_model":"big"}`, `not json`} {
		p := fakeServer(t, show, func(http.ResponseWriter, *http.Request) { t.Error("context sent") })
		if _, err := generate(t.Context(), p); err == nil {
			t.Fatal(show)
		}
	}
}

// A cloud-suffixed name is proxied by the server without remote_* fields. The
// :local source makes the server itself refuse it.
func TestLocalSourceOnly(t *testing.T) {
	check := func(_ http.ResponseWriter, r *http.Request) {
		var got struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.Model != "gpt-oss:120b-cloud:local" {
			t.Error(got, err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		check(w, r)
		w.WriteHeader(http.StatusBadRequest)
	})
	mux.HandleFunc("POST /api/chat", func(http.ResponseWriter, *http.Request) { t.Error("context sent") })
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	p, err := New(Config{URL: s.URL, Model: "gpt-oss:120b-cloud", NumCtx: 1, NumPredict: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generate(t.Context(), p); err == nil || errors.Is(err, council.ErrTransient) {
		t.Fatal(err)
	}
}

func TestLocalhostIsPinnedAndConfigCopied(t *testing.T) {
	format := json.RawMessage(`"json"`)
	p, err := New(Config{URL: "http://localhost:11434", Model: "m", NumCtx: 1, NumPredict: 1, Format: format})
	if err != nil {
		t.Fatal(err)
	}
	format[1] = 'x'
	if p.config.URL != "http://127.0.0.1:11434" || string(p.config.Format) != `"json"` {
		t.Fatal(p.config.URL, string(p.config.Format))
	}
}

func TestDeadlineAndOverlap(t *testing.T) {
	var both sync.WaitGroup
	both.Add(2)
	release := make(chan struct{})
	p := fakeServer(t, `{}`, func(w http.ResponseWriter, _ *http.Request) {
		both.Done()
		<-release
		_, _ = w.Write([]byte(ok))
	})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := generate(t.Context(), p)
			results <- err
		}()
	}
	both.Wait() // both calls are inside the server at once
	close(release)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	if _, err := generate(ctx, p); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, council.ErrTransient) {
		t.Fatal(err)
	}
}

func TestCancellation(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once
	release := make(chan struct{})
	p := fakeServer(t, `{}`, func(http.ResponseWriter, *http.Request) {
		once.Do(func() { close(entered) })
		<-release
	})
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-entered; cancel() }()
	if _, err := generate(ctx, p); !errors.Is(err, context.Canceled) || errors.Is(err, council.ErrTransient) {
		t.Fatal(err)
	}
}

func TestUnreachableIsTransient(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close()
	p, err := New(Config{URL: s.URL, Model: "m", NumCtx: 1, NumPredict: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := generate(t.Context(), p); !errors.Is(err, council.ErrTransient) {
		t.Fatal(err)
	}
}

func TestConfig(t *testing.T) {
	good := Config{URL: "http://127.0.0.1:11434", Model: "qwen3.5:9b", NumCtx: 1, NumPredict: 1}
	for _, u := range []string{good.URL, "http://localhost:11434/", "http://[::1]:11434"} {
		c := good
		c.URL = u
		if _, err := New(c); err != nil {
			t.Fatal(u, err)
		}
	}
	for name, change := range map[string]func(*Config){
		"remote":      func(c *Config) { c.URL = "http://192.0.2.1:11434" },
		"host name":   func(c *Config) { c.URL = "http://ollama.example:11434" },
		"scheme":      func(c *Config) { c.URL = "https://127.0.0.1:11434" },
		"credentials": func(c *Config) { c.URL = "http://u:p@127.0.0.1:11434" },
		"path":        func(c *Config) { c.URL = "http://127.0.0.1:11434/proxy" },
		"query":       func(c *Config) { c.URL = "http://127.0.0.1:11434?x=1" },
		"model":       func(c *Config) { c.Model = "" },
		"context":     func(c *Config) { c.NumCtx = 0 },
		"predict":     func(c *Config) { c.NumPredict = -1 },
		"format":      func(c *Config) { c.Format = json.RawMessage("{") },
	} {
		c := good
		change(&c)
		if _, err := New(c); err == nil {
			t.Fatal(name)
		}
	}
}

type domain struct{}

func (domain) Context(t council.Task, _ map[string]string) (string, error) { return t.ID, nil }
func (domain) Validate(t council.Task, v string) (string, error)           { return t.ID + ":" + v, nil }

// The provider drives a real Run, including a dependent task.
func TestDispatch(t *testing.T) {
	p := fakeServer(t, `{}`, reply(200, ok))
	r, err := council.New(council.Plan{Version: 1, World: "w", ID: "r", MaxTasks: 2, Timeout: 5 * time.Second, Tasks: []council.Task{
		{ID: "a", Scope: "a", Attempts: 1}, {ID: "b", Scope: "b", Attempts: 1, Depends: []string{"a"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = r.Execute(t.Context(), p, domain{}, func() council.Sample {
		return council.Sample{Window: 1, Stable: true, Slots: 1, ContextBytes: 100,
			Resources: []council.Resource{{Total: 100, Peak: []uint64{1}, Reserve: 1}}, Rates: []float64{1}}
	})
	if err != nil || r.Status()["b"].State != "committed" {
		t.Fatal(err, r.Status())
	}
}
