// Package ollama is a council.Provider for a local Ollama server.
package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	council "high-council"
)

const maxResponse = 4 << 20

// Config is fixed for the lifetime of a Provider. The server itself stays
// externally managed. A NumCtx different from the loaded model's context makes
// Ollama reload the model for every client of that server.
type Config struct {
	URL, Model         string
	NumCtx, NumPredict int
	Format             json.RawMessage // optional "json" or a JSON schema
}

// Provider makes one attempt per Generate. Retries belong to the dispatcher.
type Provider struct {
	config Config
	client *http.Client
}

// New accepts only a loopback server, so private context stays on the machine.
func New(c Config) (*Provider, error) {
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" || !loopback(u.Hostname()) {
		return nil, errors.New("ollama: URL must be a plain loopback http address")
	}
	if c.Model == "" || c.NumCtx <= 0 || c.NumPredict <= 0 || len(c.Format) > 0 && !json.Valid(c.Format) {
		return nil, errors.New("ollama: model, context, output limit or format is invalid")
	}
	// Dial an address, not a name the resolver could point elsewhere.
	if u.Hostname() == "localhost" {
		u.Host = strings.Replace(u.Host, "localhost", "127.0.0.1", 1)
	}
	c.URL = "http://" + u.Host
	// The server refuses cloud models for the :local source. Cloud names are
	// otherwise proxied out without any remote_* field in the reply.
	c.Model += ":local"
	c.Format = bytes.Clone(c.Format)
	return &Provider{config: c, client: &http.Client{
		// No proxy and no redirects: the request body must not leave this host.
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

type remote struct {
	RemoteModel string `json:"remote_model"`
	RemoteHost  string `json:"remote_host"`
}

func (r remote) used() bool { return r.RemoteModel != "" || r.RemoteHost != "" }

var errRemote = errors.New("ollama: model is served by a remote host")

// Generate sends env.Input as one user message. Errors never carry the input or
// the server's response body.
func (p *Provider) Generate(ctx context.Context, env council.Envelope) (string, error) {
	// A local server can proxy cloud models. Check before sending any context.
	var info remote
	if err := p.post(ctx, "/api/show", map[string]any{"model": p.config.Model}, &info); err != nil {
		return "", err
	}
	if info.used() {
		return "", errRemote
	}
	// truncate and shift are off: required context is never silently dropped.
	request := map[string]any{
		"model":    p.config.Model,
		"messages": []map[string]string{{"role": "user", "content": env.Input}},
		"stream":   false, "think": false, "truncate": false, "shift": false,
		"options": map[string]int{"num_ctx": p.config.NumCtx, "num_predict": p.config.NumPredict},
	}
	if len(p.config.Format) > 0 {
		request["format"] = p.config.Format
	}
	var answer struct {
		remote
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Done   bool   `json:"done"`
		Reason string `json:"done_reason"`
	}
	if err := p.post(ctx, "/api/chat", request, &answer); err != nil {
		return "", err
	}
	if answer.used() {
		return "", errRemote
	}
	if !answer.Done || answer.Reason != "stop" {
		return "", fmt.Errorf("ollama: incomplete response: %w", council.ErrTransient)
	}
	return answer.Message.Content, nil
}

func (p *Provider) post(ctx context.Context, path string, body, into any) (err error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return errors.New("ollama: request encoding failed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.config.URL+path, bytes.NewReader(raw))
	if err != nil {
		return errors.New("ollama: invalid request")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.client.Do(req)
	if err != nil {
		return failure(ctx, "server unreachable")
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= http.StatusInternalServerError {
			return fmt.Errorf("ollama: %s returned %d: %w", path, res.StatusCode, council.ErrTransient)
		}
		return fmt.Errorf("ollama: %s returned %d", path, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil {
		return failure(ctx, "response interrupted")
	}
	if len(data) > maxResponse {
		return errors.New("ollama: response too large")
	}
	if json.Unmarshal(data, into) != nil {
		return failure(ctx, "invalid response")
	}
	return nil
}

// failure keeps cancellation distinct from a retryable server problem.
func failure(ctx context.Context, what string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("ollama: %s: %w", what, council.ErrTransient)
}
