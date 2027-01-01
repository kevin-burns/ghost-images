// Package describe has the models that can look at an image, each behind the same small type.
// It holds no rules about alt text.
package describe

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/kevin-burns/ghost-images/internal/suggest"
)

const (
	// answerTimeout allows for a local model that has to be loaded first.
	answerTimeout = 3 * time.Minute
	lookTimeout   = 15 * time.Second
	maxAnswer     = 4 << 20
	// maxTokens is room for a short answer and some reasoning before it.
	maxTokens = 2000
)

// Model implements suggest.Model.
type Model struct {
	name string
	// where is who receives the images, or empty if they stay on this computer.
	where string
	ask   func(ctx context.Context, question string, image suggest.Image) (string, error)
}

// Name implements suggest.Model.
func (m *Model) Name() string { return m.name }

// Where says who receives the images and the text of posts. Empty means that they stay on this
// computer.
func (m *Model) Where() string { return m.where }

// Ask implements suggest.Model.
func (m *Model) Ask(ctx context.Context, question string, image suggest.Image) (string, error) {
	return m.ask(ctx, question, image)
}

// api is one server. Its key, if it has one, is removed from every error.
type api struct {
	name, base, key string
	http            *http.Client
}

func newAPI(name, base, key string) api {
	return api{name, strings.TrimRight(base, "/"), key, &http.Client{
		// A key or a draft must not follow a redirect to another server.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// statusError is an answer other than 200.
type statusError struct {
	code    int
	message string
}

func (e statusError) Error() string { return e.message }

// call sends body, or nothing if it is nil, and reads the answer into out.
func (a api) call(ctx context.Context, limit time.Duration, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	method, content := http.MethodGet, io.Reader(http.NoBody)
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		method, content = http.MethodPost, bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, content)
	if err != nil {
		return fmt.Errorf("%s: the address cannot be used", a.name)
	}
	req.Header.Set("Content-Type", "application/json")
	if a.key != "" {
		req.Header.Set("Authorization", "Bearer "+a.key)
	}
	res, err := a.http.Do(req)
	if err != nil {
		if wrapped, ok := errors.AsType[*url.Error](err); ok {
			err = wrapped.Err
		}
		return fmt.Errorf("%s: %w", a.name, err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return fmt.Errorf("%s: read the answer: %w", a.name, err)
	}
	if res.StatusCode != http.StatusOK {
		return statusError{res.StatusCode, fmt.Sprintf("%s answered %d: %s", a.name, res.StatusCode, a.reason(data))}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: the answer is not what was expected", a.name)
	}
	return nil
}

// reason finds the explanation in an error answer.
func (a api) reason(body []byte) string {
	var e struct {
		Error   json.RawMessage `json:"error"`
		Message json.RawMessage `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	text := ""
	if json.Unmarshal(body, &e) == nil {
		for _, part := range []json.RawMessage{e.Error, e.Message, e.Detail} {
			if text == "" && json.Unmarshal(part, &text) != nil {
				text = string(part)
			}
		}
	}
	if text == "" {
		return "no reason given"
	}
	if a.key != "" {
		text = strings.ReplaceAll(text, a.key, "[key]")
	}
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300])
	}
	return text
}

// Ollama returns a model of the Ollama server at address, after checking that the server has it
// and that it can look at images.
func Ollama(ctx context.Context, address, name string) (*Model, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("the address of Ollama must look like http://127.0.0.1:11434")
	}
	a := newAPI("Ollama", address, "")
	var list struct {
		Models []struct {
			Name       string `json:"name"`
			RemoteHost string `json:"remote_host"`
		} `json:"models"`
	}
	if err := a.call(ctx, lookTimeout, "/api/tags", nil, &list); err != nil {
		return nil, err
	}
	full := name
	if !strings.Contains(name[strings.LastIndex(name, "/")+1:], ":") {
		full += ":latest"
	}
	found := false
	m := &Model{name: "ollama/" + name}
	cloud := false
	for _, x := range list.Models {
		if x.Name == full {
			found = true
			// Only the list says that a model runs elsewhere. The name is a second sign.
			cloud = x.RemoteHost != "" || strings.HasSuffix(full, "cloud")
		}
	}
	if !found {
		return nil, fmt.Errorf("the Ollama server has no model %s; get it with: ollama pull %s", name, name)
	}
	m.where = receivers(u.Hostname(), cloud)
	var show struct {
		Capabilities []string `json:"capabilities"`
		Thinking     struct {
			Values []any `json:"values"`
		} `json:"thinking"`
	}
	if err := a.call(ctx, lookTimeout, "/api/show", map[string]string{"model": name}, &show); err != nil {
		return nil, err
	}
	if !slices.Contains(show.Capabilities, "vision") {
		return nil, fmt.Errorf("the model %s cannot look at images", name)
	}
	var think any // stays out of the request for a model that does not think
	if slices.Contains(show.Capabilities, "thinking") {
		think = leastThinking(show.Thinking.Values)
	}

	type message struct {
		Role    string   `json:"role"`
		Content string   `json:"content"`
		Images  [][]byte `json:"images,omitempty"` // base64 in JSON
	}
	type request struct {
		Model    string         `json:"model"`
		Messages []message      `json:"messages"`
		Stream   bool           `json:"stream"`
		Think    any            `json:"think,omitempty"`
		Options  map[string]int `json:"options"`
	}
	m.ask = func(ctx context.Context, question string, image suggest.Image) (string, error) {
		r := request{Model: name, Messages: []message{{"user", question, [][]byte{image.Data}}}, Think: think, Options: map[string]int{"num_predict": maxTokens, "num_ctx": 8192}}
		var answer struct {
			Message    message `json:"message"`
			DoneReason string  `json:"done_reason"`
		}
		if err := a.call(ctx, answerTimeout, "/api/chat", r, &answer); err != nil {
			return "", err
		}
		return complete(answer.Message.Content, answer.DoneReason)
	}
	return m, nil
}

// receivers names whoever gets what is sent to an Ollama server, or nobody if it stays here.
func receivers(host string, cloud bool) string {
	server := ""
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		server = "the Ollama server " + host
	}
	switch {
	case cloud && server != "":
		return "Ollama's cloud, through " + server
	case cloud:
		return "Ollama's cloud"
	}
	return server
}

// leastThinking picks from the values that a model offers: false, or else a level. A model that
// cannot stop thinking, such as GLM 5.3 Flash, thinks the most unless it is told otherwise. An
// older Ollama does not list the values, and takes false.
func leastThinking(values []any) any {
	switch {
	case len(values) == 0 || slices.Contains(values, any(false)):
		return false
	case slices.Contains(values, any("low")):
		return "low"
	}
	return values[0]
}

// complete refuses an answer that was cut off, which is often empty: the model used all its
// room for thinking.
func complete(text, reason string) (string, error) {
	if reason == "length" {
		return "", fmt.Errorf("the model did not finish its answer within %d tokens", maxTokens)
	}
	return text, nil
}

// MistralURL is the address of Mistral's API.
const MistralURL = "https://api.mistral.ai"

// Mistral returns a model of Mistral's API.
func Mistral(address, key, name string) (*Model, error) {
	if key == "" {
		return nil, errors.New("set MISTRAL_API_KEY to use a model of Mistral")
	}
	a := newAPI("Mistral", address, key)
	type request struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
		// Low is the one value that GLM 5.3 Flash, Mistral 5 Nano and Mistral Large 4 all take.
		// Without it they think for thousands of tokens. Older models refuse it. There is no
		// temperature, because Mistral 5 Nano refuses that.
		ReasoningEffort string           `json:"reasoning_effort,omitempty"`
		Messages        []map[string]any `json:"messages"`
	}
	effort := "low"
	ask := func(ctx context.Context, question string, image suggest.Image) (string, error) {
		r := request{Model: name, MaxTokens: maxTokens, ReasoningEffort: effort, Messages: []map[string]any{{"role": "user", "content": []map[string]any{
			{"type": "text", "text": question},
			{"type": "image_url", "image_url": "data:" + image.Type + ";base64," + base64.StdEncoding.EncodeToString(image.Data)},
		}}}}
		var answer struct {
			Choices []struct {
				Message struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		err := a.call(ctx, answerTimeout, "/v1/chat/completions", r, &answer)
		if s, ok := errors.AsType[statusError](err); ok && s.code == http.StatusBadRequest && r.ReasoningEffort != "" && strings.Contains(s.message, "reasoning_effort") {
			effort, r.ReasoningEffort = "", "" // this model does not know the setting
			err = a.call(ctx, answerTimeout, "/v1/chat/completions", r, &answer)
		}
		if err != nil {
			return "", err
		}
		if len(answer.Choices) == 0 {
			return "", errors.New("Mistral: the answer is empty")
		}
		return complete(content(answer.Choices[0].Message.Content), answer.Choices[0].FinishReason)
	}
	return &Model{name: "mistral/" + name, where: "Mistral", ask: ask}, nil
}

// content is a text, or a list of parts when the model also sends its reasoning.
func content(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	for _, p := range parts {
		if p.Type == "text" {
			text += p.Text
		}
	}
	return text
}
