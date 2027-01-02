package describe

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kevin-burns/ghost-images/internal/suggest"
)

var picture = suggest.Image{Type: "image/png", Data: []byte("bytes")}

const encoded = "Ynl0ZXM="

// The answers follow what Ollama 0.40 and Mistral's API sent on 1 January 2027.
func ollama(t *testing.T, got *map[string]any) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"gemma4:12b-mlx"},{"name":"glm:cloud"},{"name":"mine:latest","remote_host":"https://ollama.com:443"},{"name":"blind:latest"},{"name":"hf.co/x/y:latest"}]}`)
		case "/api/show":
			capabilities, thinking := `["completion","vision","thinking"]`, `{"values":[false,true],"default":true}`
			switch body["model"] {
			case "blind":
				capabilities = `["completion"]`
			case "hf.co/x/y":
				capabilities = `["completion","vision"]`
			case "glm:cloud":
				thinking = `{"values":["low","high","max"],"default":"max"}`
			case "mine": // as an older Ollama answers
				thinking = `null`
			}
			_, _ = io.WriteString(w, `{"capabilities":`+capabilities+`,"thinking":`+thinking+`}`)
		case "/api/chat":
			*got = body
			_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"ALT: Boats","thinking":"hm"},"done":true}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestOllama(t *testing.T) {
	var got map[string]any
	s := ollama(t, &got)
	for name, where := range map[string]string{"gemma4:12b-mlx": "", "hf.co/x/y": "", "glm:cloud": "Ollama's cloud", "mine": "Ollama's cloud"} {
		m, err := Ollama(t.Context(), s.URL+"/", name)
		if err != nil {
			t.Fatal(err)
		}
		if m.Where() != where || m.Name() != "ollama/"+name {
			t.Errorf("%s: where %q, name %q", name, m.Where(), m.Name())
		}
		answer, err := m.Ask(t.Context(), "What?", picture)
		if err != nil || answer != "ALT: Boats" {
			t.Errorf("%s: got %q, %v", name, answer, err)
		}
		message, _ := got["messages"].([]any)[0].(map[string]any)
		if got["model"] != name || got["stream"] != false || message["content"] != "What?" || message["images"].([]any)[0] != encoded {
			t.Errorf("%s: sent %v", name, got)
		}
		if want := map[string]any{"gemma4:12b-mlx": false, "glm:cloud": "low", "mine": false}[name]; got["think"] != want {
			t.Errorf("%s: think = %v, want %v", name, got["think"], want)
		}
	}
	for name, want := range map[string]string{"nope": "ollama pull nope", "blind": "cannot look at images"} {
		if _, err := Ollama(t.Context(), s.URL, name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	for _, address := range []string{"", "127.0.0.1:11434", "file:///x"} {
		if _, err := Ollama(t.Context(), address, "x"); err == nil {
			t.Errorf("address %q is accepted", address)
		}
	}
	s.Close()
	if _, err := Ollama(t.Context(), s.URL, "gemma4:12b-mlx"); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("no server: %v", err)
	}
}

func TestReceivers(t *testing.T) {
	for _, tt := range []struct {
		host  string
		cloud bool
		want  string
	}{
		{"localhost", false, ""}, {"127.0.0.1", false, ""}, {"::1", false, ""},
		{"127.0.0.1", true, "Ollama's cloud"},
		{"ai.example", false, "the Ollama server ai.example"},
		{"ai.example", true, "Ollama's cloud, through the Ollama server ai.example"},
	} {
		if got := receivers(tt.host, tt.cloud); got != tt.want {
			t.Errorf("%s, cloud %v: got %q", tt.host, tt.cloud, got)
		}
	}
}

func TestOllamaFailures(t *testing.T) {
	for _, tt := range []struct {
		status       int
		answer, want string
	}{
		{500, `{"error":"out of memory"}`, "out of memory"},
		{200, `{"message":{"content":"ALT: Bo"},"done_reason":"length"}`, "did not finish"},
		{200, `<html>`, "not what was expected"},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/tags":
				_, _ = io.WriteString(w, `{"models":[{"name":"m:latest"}]}`)
			case "/api/show":
				_, _ = io.WriteString(w, `{"capabilities":["vision"]}`)
			default:
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			}
		}))
		m, err := Ollama(t.Context(), s.URL, "m")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Ask(t.Context(), "What?", picture); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%d %s: got %v", tt.status, tt.answer, err)
		}
		s.Close()
	}
}

func TestMistral(t *testing.T) {
	const key = "not-a-real-key"
	var efforts []any
	status, answer := http.StatusOK, `{"choices":[{"message":{"content":"ALT: Boats"}}]}`
	refuseLow := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var sent map[string]any
		_ = json.Unmarshal(body, &sent)
		efforts = append(efforts, sent["reasoning_effort"])
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+key || sent["model"] != "m" || !strings.Contains(string(body), "data:image/png;base64,"+encoded) {
			t.Errorf("sent %s %s", r.URL.Path, body)
		}
		if refuseLow && sent["reasoning_effort"] != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"object":"error","message":"reasoning_effort low is not supported for this model"}`)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer s.Close()
	model := func() *Model {
		t.Helper()
		m, err := Keyed["mistral"].connect(s.URL, key, "m")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := model()
	if got, err := m.Ask(t.Context(), "What?", picture); err != nil || got != "ALT: Boats" || m.Where() != "Mistral" || efforts[0] != "low" {
		t.Errorf("got %q, %v, effort %v", got, err, efforts)
	}
	answer = `{"choices":[{"message":{"content":[{"type":"thinking","thinking":[]},{"type":"text","text":"ALT: Nets"}]}}]}`
	if got, err := m.Ask(t.Context(), "What?", picture); err != nil || got != "ALT: Nets" {
		t.Errorf("parts: got %q, %v", got, err)
	}

	refuseLow, efforts = true, nil
	m = model()
	for range 2 {
		if got, err := m.Ask(t.Context(), "What?", picture); err != nil || got != "ALT: Nets" {
			t.Errorf("without the setting: got %q, %v", got, err)
		}
	}
	if len(efforts) != 3 {
		t.Errorf("efforts %v: want the setting tried once", efforts)
	}

	refuseLow = false
	for _, tt := range []struct {
		status       int
		answer, want string
	}{
		{401, `{"detail":"Unauthorized: ` + key + `"}`, "the key was not accepted; check MISTRAL_API_KEY"},
		{422, `{"message":{"detail":[{"msg":"bad"}]}}`, "bad"},
		{500, `oops`, "500"},
		{302, ``, "302"},
		{200, `{"choices":[]}`, "empty"},
		{200, `{"choices":[{"message":{"content":""},"finish_reason":"length"}]}`, "did not finish"},
		{200, `<html>`, "not what was expected"},
	} {
		status, answer = tt.status, tt.answer
		_, err := model().Ask(t.Context(), "What?", picture)
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), key) {
			t.Errorf("%d %s: got %v", tt.status, tt.answer, err)
		}
	}
	if _, err := Keyed["mistral"].Model("", "m"); err == nil || !strings.Contains(err.Error(), "MISTRAL_API_KEY") {
		t.Errorf("no key: %v", err)
	}
}
