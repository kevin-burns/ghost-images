// Package describe has the models that can look at an image, each behind the same small type.
// It holds no rules about alt text.
package describe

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
	// header has what a provider needs beside the key. keyHeader is where the key goes, if it is not
	// the usual Authorization.
	header    map[string]string
	keyHeader string
	// keyVariable is the setting that holds the key, for the error about a wrong one.
	keyVariable string
	http        *http.Client
}

func newAPI(name, base, key string) api {
	return api{name: name, base: strings.TrimRight(base, "/"), key: key, http: &http.Client{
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
	for name, value := range a.header {
		req.Header.Set(name, value)
	}
	switch {
	case a.keyHeader != "":
		req.Header.Set(a.keyHeader, a.key)
	case a.key != "":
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
	if res.StatusCode == http.StatusUnauthorized && a.key != "" {
		// OpenAI's own message repeats a part of the key.
		return statusError{res.StatusCode, fmt.Sprintf("%s answered 401: the key was not accepted; check %s", a.name, a.keyVariable)}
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
	var list []json.RawMessage
	if json.Unmarshal(body, &list) == nil && len(list) > 0 {
		body = list[0] // Google puts some errors in a list
	}
	var e struct {
		Error   json.RawMessage `json:"error"`
		Message json.RawMessage `json:"message"`
		Detail  json.RawMessage `json:"detail"`
	}
	text := ""
	if json.Unmarshal(body, &e) == nil {
		for _, part := range []json.RawMessage{e.Error, e.Message, e.Detail} {
			if text != "" || json.Unmarshal(part, &text) == nil {
				continue
			}
			var inner struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(part, &inner) == nil && inner.Message != "" {
				text = inner.Message
			} else {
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
		if answer.DoneReason == "length" {
			return "", errCutOff
		}
		return answer.Message.Content, nil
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

// errCutOff is for an answer that was cut off, which is often empty: the model used all its room
// for thinking.
var errCutOff = fmt.Errorf("the model did not finish its answer within %d tokens", maxTokens)
