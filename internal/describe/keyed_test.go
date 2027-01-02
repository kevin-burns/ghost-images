package describe

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// The requests and answers follow the providers' documentation of 2 January 2027.
func TestKeyedProviders(t *testing.T) {
	const key = "not-a-real-key"
	for _, tt := range []struct {
		provider, where, path, setting  string
		efforts                         []any
		good, parts, cut, refused, none string
		sends                           []string
	}{
		{
			provider: "openai", where: "OpenAI", path: "/v1/responses", setting: "reasoning.effort", efforts: []any{"none", "low", nil},
			good:    `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ALT: Boats"}]}]}`,
			parts:   `{"status":"completed","output":[{"type":"reasoning","content":[{"type":"reasoning_text","text":"hm"}]},{"type":"message","content":[{"type":"output_text","text":"ALT: "},{"type":"output_text","text":"Nets"}]}]}`,
			cut:     `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}`,
			refused: `{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"no"}]}]}`,
			none:    `{"status":"completed","output":[]}`,
			sends:   []string{`"store":false`, `"image_url":"data:image/png;base64,` + encoded + `"`, `"max_output_tokens":2000`},
		},
		{
			provider: "gemini", where: "Google", path: "/v1/interactions", setting: "generation_config.thinking_level", efforts: []any{"minimal", "low", nil},
			good:    `{"status":"completed","steps":[{"type":"model_output","content":[{"type":"text","text":"ALT: Boats"}]}]}`,
			parts:   `{"status":"completed","steps":[{"type":"thought","content":[{"type":"text","text":"hm"}]},{"type":"model_output","content":[{"type":"text","text":"ALT: "},{"type":"text","text":"Nets"}]}]}`,
			cut:     `{"status":"incomplete","steps":[]}`,
			refused: `{"status":"failed","error":{"code":"safety","message":"declined"}}`,
			none:    `{"status":"completed","steps":[]}`,
			sends:   []string{`"store":false`, `"data":"` + encoded + `"`, `"mime_type":"image/png"`, `"max_output_tokens":2000`},
		},
		{
			provider: "anthropic", where: "Anthropic", path: "/v1/messages", setting: "output_config.effort", efforts: []any{"low", nil},
			good:    `{"stop_reason":"end_turn","content":[{"type":"text","text":"ALT: Boats"}]}`,
			parts:   `{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"ALT: "},{"type":"text","text":"Nets"}]}`,
			cut:     `{"stop_reason":"max_tokens","content":[]}`,
			refused: `{"stop_reason":"refusal","content":[]}`,
			none:    `{"stop_reason":"end_turn","content":[]}`,
			sends:   []string{`"data":"` + encoded + `"`, `"media_type":"image/png"`, `"max_tokens":2000`},
		},
	} {
		t.Run(tt.provider, func(t *testing.T) {
			status, answer := http.StatusOK, tt.good
			var takes []any // the settings that the model takes, or all if it is nil
			var tried []any
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var sent map[string]any
				_ = json.Unmarshal(body, &sent)
				group, field, _ := strings.Cut(tt.setting, ".")
				in, _ := sent[group].(map[string]any)
				tried = append(tried, in[field])
				if r.URL.Path != tt.path || r.URL.RawQuery != "" || sent["model"] != "m" || !strings.Contains(string(body), `"text":"What?"`) {
					t.Errorf("sent %s %s", r.URL, body)
				}
				for _, want := range tt.sends {
					if !strings.Contains(string(body), want) {
						t.Errorf("no %s in %s", want, body)
					}
				}
				if sent["temperature"] != nil {
					t.Error("a temperature is sent, which newer models refuse")
				}
				switch tt.provider {
				case "gemini":
					if r.Header.Get("X-Goog-Api-Key") != key || r.Header.Get("Authorization") != "" {
						t.Errorf("headers %v", r.Header)
					}
				case "anthropic":
					if r.Header.Get("Anthropic-Version") != "2026-10-21" {
						t.Errorf("headers %v", r.Header)
					}
					fallthrough
				default:
					if r.Header.Get("Authorization") != "Bearer "+key {
						t.Errorf("headers %v", r.Header)
					}
				}
				if takes != nil && !slices.Contains(takes, in[field]) {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"message":"setting not supported"}}`)
					return
				}
				w.WriteHeader(status)
				_, _ = io.WriteString(w, answer)
			}))
			defer s.Close()
			p := Keyed[tt.provider]
			model := func() *Model {
				t.Helper()
				m, err := p.connect(s.URL, key+"\n", "m")
				if err != nil {
					t.Fatal(err)
				}
				return m
			}

			m := model()
			if got, err := m.Ask(t.Context(), "What?", picture); err != nil || got != "ALT: Boats" || m.Where() != tt.where || m.Name() != tt.provider+"/m" {
				t.Errorf("got %q, %v, from %s at %s", got, err, m.Name(), m.Where())
			}
			answer = tt.parts
			if got, err := m.Ask(t.Context(), "What?", picture); err != nil || got != "ALT: Nets" {
				t.Errorf("parts: got %q, %v", got, err)
			}

			// A model that refuses a setting gets the next one, and is not asked about it again.
			for i, effort := range tt.efforts {
				takes, tried = []any{effort}, nil
				m = model()
				for range 2 {
					if got, err := m.Ask(t.Context(), "What?", picture); err != nil || got != "ALT: Nets" {
						t.Errorf("setting %v: got %q, %v", effort, got, err)
					}
				}
				if want := append(slices.Clone(tt.efforts[:i+1]), effort); !slices.Equal(tried, want) {
					t.Errorf("setting %v: tried %v, want %v", effort, tried, want)
				}
			}

			takes = nil
			for _, f := range []struct {
				status       int
				answer, want string
			}{
				{200, tt.cut, "did not finish"},
				{200, tt.refused, "declined"},
				{200, tt.none, "empty"},
				{200, `<html>`, "not what was expected"},
				{302, ``, "302"},
				{400, `[{"error":{"code":400,"message":"API key not valid."}}]`, "400: API key not valid."},
				{401, `{"error":{"message":"Incorrect API key provided: not-a-re**-key."}}`, "401: the key was not accepted; check " + p.KeyVariable},
				{404, `{"error":{"type":"x","message":"no model m for ` + key + `"}}`, "404: no model m for [key]"},
				{429, `{"error":{"code":"slow_down","message":"too many"}}`, "429: too many"},
			} {
				status, answer = f.status, f.answer
				_, err := model().Ask(t.Context(), "What?", picture)
				if err == nil || !strings.Contains(err.Error(), f.want) || strings.Contains(err.Error(), "not-a-re") {
					t.Errorf("%d %s: got %v", f.status, f.answer, err)
				}
			}
			for _, empty := range []string{"", " \n"} {
				if _, err := p.Model(empty, "m"); err == nil || !strings.Contains(err.Error(), "set "+p.KeyVariable) {
					t.Errorf("no key: %v", err)
				}
			}
			if !strings.HasPrefix(p.address, "https://") {
				t.Errorf("address %s", p.address)
			}
		})
	}
}
