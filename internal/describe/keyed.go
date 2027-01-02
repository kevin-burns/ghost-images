package describe

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kevin-burns/ghost-images/internal/suggest"
)

// Provider is a company whose models need a key.
type Provider struct {
	// KeyVariable is the setting that holds the key.
	KeyVariable string

	name, company, address string
	prepare                func(*api)
	// efforts are the settings for little thinking, the least first. An alt text needs no more, and
	// without one some models think for thousands of tokens. No value is taken by every model, so
	// the last is empty and leaves the setting out.
	efforts []string
	// maxImage is the largest image in bytes, or 0 if the limit for every image is low enough.
	maxImage int
	ask      func(ctx context.Context, a api, r request) (string, error)
}

// request is one question, before it has the form of a provider.
type request struct {
	model, effort, question string
	image                   suggest.Image
}

func (r request) data() string { return base64.StdEncoding.EncodeToString(r.image.Data) }

func (r request) dataURL() string { return "data:" + r.image.Type + ";base64," + r.data() }

// Keyed has the providers by the name that stands before the slash in a model.
var Keyed = map[string]Provider{
	"mistral": {
		name: "mistral", company: "Mistral", address: "https://api.mistral.ai", KeyVariable: "MISTRAL_API_KEY",
		// Low is the one value that GLM 5.3 Flash, Mistral 5 Nano and Mistral Large 4 all take.
		efforts: []string{"low", ""}, ask: askMistral,
	},
	"openai": {
		name: "openai", company: "OpenAI", address: "https://api.openai.com", KeyVariable: "OPENAI_API_KEY",
		efforts: []string{"none", "low", ""}, ask: askOpenAI,
	},
	"gemini": {
		name: "gemini", company: "Google", address: "https://generativelanguage.googleapis.com", KeyVariable: "GEMINI_API_KEY",
		prepare: func(a *api) { a.keyHeader = "x-goog-api-key" },
		efforts: []string{"minimal", "low", ""}, ask: askGemini,
	},
	"anthropic": {
		name: "anthropic", company: "Anthropic", address: "https://api.anthropic.com", KeyVariable: "ANTHROPIC_API_KEY",
		prepare: func(a *api) { a.header = map[string]string{"anthropic-version": "2026-10-21"} },
		// 10 MB in base64, which makes a file a third larger.
		maxImage: 7_500_000,
		efforts:  []string{"low", ""}, ask: askAnthropic,
	},
}

// Model returns a model of the provider. Whether it exists shows at the first question.
func (p Provider) Model(key, name string) (*Model, error) { return p.connect(p.address, key, name) }

func (p Provider) connect(address, key, name string) (*Model, error) {
	key = strings.TrimSpace(key) // a key set from a file often ends in a line break
	if key == "" {
		return nil, fmt.Errorf("set %s to use a model of %s", p.KeyVariable, p.company)
	}
	a := newAPI(p.company, address, key)
	a.keyVariable = p.KeyVariable
	if p.prepare != nil {
		p.prepare(&a)
	}
	efforts := p.efforts
	ask := func(ctx context.Context, question string, image suggest.Image) (text string, err error) {
		if p.maxImage > 0 && len(image.Data) > p.maxImage {
			return "", fmt.Errorf("%s takes images up to %.1f MB", p.company, float64(p.maxImage)/1e6)
		}
		refused := ""
		for _, effort := range efforts {
			text, err = p.ask(ctx, a, request{name, effort, question, image})
			if s, ok := errors.AsType[statusError](err); ok && s.code == http.StatusBadRequest && s.message != refused {
				// Perhaps because of the setting. The last try is without it. The same answer twice
				// has another cause, such as a wrong key.
				refused = s.message
				continue
			}
			if err == nil || errors.Is(err, errCutOff) || errors.Is(err, errDeclined) {
				efforts = []string{effort} // the model took the setting
			}
			break
		}
		if err == nil && strings.TrimSpace(text) == "" {
			return "", fmt.Errorf("%s: the answer is empty", p.company)
		}
		return text, err
	}
	return &Model{name: p.name + "/" + name, where: p.company, ask: ask}, nil
}

var errDeclined = errors.New("the model declined to describe the image")

// failed is for an answer that says that the work failed, although the request was accepted.
func (a api) failed(reason json.RawMessage) error {
	body, err := json.Marshal(object{"error": reason})
	if err != nil {
		body = nil
	}
	return fmt.Errorf("%s did not finish the answer: %s", a.name, a.reason(body))
}

// object is a JSON object in a request.
type object map[string]any

// part is a piece of an answer. A model that thinks also sends pieces of another type.
type part struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// joined puts the pieces of one type together.
func joined(parts []part, kind string) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Type == kind {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// No request has a temperature, because newer models refuse it.

func askMistral(ctx context.Context, a api, r request) (string, error) {
	body := object{"model": r.model, "max_tokens": maxTokens, "messages": []object{{"role": "user", "content": []object{
		{"type": "text", "text": r.question},
		{"type": "image_url", "image_url": r.dataURL()},
	}}}}
	if r.effort != "" {
		body["reasoning_effort"] = r.effort
	}
	var answer struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := a.call(ctx, answerTimeout, "/v1/chat/completions", body, &answer); err != nil || len(answer.Choices) == 0 {
		return "", err
	}
	choice := answer.Choices[0]
	switch choice.FinishReason {
	case "length", "model_length":
		return "", errCutOff
	case "error":
		return "", a.failed(nil)
	}
	// The content is a text, or a list of parts when the model also sends its reasoning.
	var text string
	if json.Unmarshal(choice.Message.Content, &text) == nil {
		return text, nil
	}
	var parts []part
	_ = json.Unmarshal(choice.Message.Content, &parts)
	return joined(parts, "text"), nil
}

func askOpenAI(ctx context.Context, a api, r request) (string, error) {
	// Without store, OpenAI would keep the question and the image for 30 days.
	body := object{"model": r.model, "max_output_tokens": maxTokens, "store": false, "input": []object{{"role": "user", "content": []object{
		{"type": "input_text", "text": r.question},
		{"type": "input_image", "image_url": r.dataURL()},
	}}}}
	if r.effort != "" {
		body["reasoning"] = object{"effort": r.effort}
	}
	var answer struct {
		Status     string          `json:"status"`
		Error      json.RawMessage `json:"error"`
		Incomplete struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Type    string `json:"type"`
			Content []part `json:"content"`
		} `json:"output"`
	}
	if err := a.call(ctx, answerTimeout, "/v1/responses", body, &answer); err != nil {
		return "", err
	}
	switch {
	case answer.Incomplete.Reason == "content_filter":
		return "", errDeclined
	case answer.Status == "incomplete":
		return "", errCutOff
	case answer.Status != "completed":
		return "", a.failed(answer.Error)
	}
	var parts []part
	for _, o := range answer.Output {
		if o.Type == "message" {
			parts = append(parts, o.Content...)
		}
	}
	for _, p := range parts {
		if p.Type == "refusal" {
			return "", errDeclined
		}
	}
	return joined(parts, "output_text"), nil
}

func askGemini(ctx context.Context, a api, r request) (string, error) {
	// Without store, Google would keep the question and the image longer.
	limits := object{"max_output_tokens": maxTokens}
	if r.effort != "" {
		limits["thinking_level"] = r.effort
	}
	body := object{"model": r.model, "store": false, "generation_config": limits, "input": []object{
		{"type": "text", "text": r.question},
		{"type": "image", "mime_type": r.image.Type, "data": r.data()},
	}}
	var answer struct {
		Status string          `json:"status"`
		Error  json.RawMessage `json:"error"`
		Steps  []struct {
			Type    string `json:"type"`
			Content []part `json:"content"`
		} `json:"steps"`
	}
	if err := a.call(ctx, answerTimeout, "/v1/interactions", body, &answer); err != nil {
		return "", err
	}
	switch answer.Status {
	case "completed":
	case "incomplete", "requires_continuation":
		return "", errCutOff
	default:
		var e struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(answer.Error, &e)
		switch e.Code {
		case "safety", "prohibited_content", "spii", "recitation", "blocklist", "content_blocked":
			return "", errDeclined
		}
		return "", a.failed(answer.Error)
	}
	var parts []part
	for _, s := range answer.Steps {
		if s.Type == "model_output" {
			parts = append(parts, s.Content...)
		}
	}
	return joined(parts, "text"), nil
}

func askAnthropic(ctx context.Context, a api, r request) (string, error) {
	body := object{"model": r.model, "max_tokens": maxTokens, "messages": []object{{"role": "user", "content": []object{
		{"type": "image", "source": object{"type": "base64", "media_type": r.image.Type, "data": r.data()}},
		{"type": "text", "text": r.question},
	}}}}
	if r.effort != "" {
		body["output_config"] = object{"effort": r.effort}
	}
	var answer struct {
		StopReason string `json:"stop_reason"`
		Content    []part `json:"content"`
	}
	if err := a.call(ctx, answerTimeout, "/v1/messages", body, &answer); err != nil {
		return "", err
	}
	switch answer.StopReason {
	case "max_tokens", "model_context_window_exceeded":
		return "", errCutOff
	case "refusal":
		return "", errDeclined
	}
	return joined(answer.Content, "text"), nil
}
