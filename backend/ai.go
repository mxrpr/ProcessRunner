package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	defaultAITimeoutSec = 120
	defaultClaudeModel  = "claude-opus-5-5"
	claudeBaseURL       = "https://api.anthropic.com"
	claudeMaxTokens     = 16000
	claudeMaxRetries    = 2       // on 429/5xx/connection errors; the step timeout bounds the total time
	maxAIResponse       = 4 << 20 // bytes read from an openai-style response; the reply is capped at maxOutput
	maxAIErrorBody      = 500     // bytes of an error response shown in the step error
)

// aiConfig is the AI provider a process runs with. key is empty for an openai-style server without auth.
type aiConfig struct {
	provider, model, baseURL, key string
	fallback                      bool
}

// aiConfig returns the AI settings g runs with, with the key from the secret bound to the base URL used.
func (r *runner) aiConfig(g *Graph) (aiConfig, error) {
	ps, err := r.settings(g)
	if err != nil {
		return aiConfig{}, err
	}
	c := aiConfig{provider: cmp.Or(ps["aiProvider"], "claude"), model: ps["aiModel"], baseURL: ps["aiBaseURL"],
		fallback: ps["aiFallback"] != "false"}
	if c.provider == "claude" {
		c.model = cmp.Or(c.model, defaultClaudeModel)
		c.baseURL = cmp.Or(c.baseURL, claudeBaseURL)
		if ps["aiSecret"] == "" {
			return c, errors.New("the claude AI provider needs the setting aiSecret (the API key)")
		}
	} else if c.baseURL == "" || c.model == "" {
		return c, errors.New("the openai AI provider needs the settings aiBaseURL and aiModel")
	}
	if name := ps["aiSecret"]; name != "" {
		if c.key, err = r.secret(name, c.baseURL); err != nil {
			return c, err
		}
	}
	return c, nil
}

// aiStep sends the system and prompt inputs and returns the reply and its key=value lines.
func (r *runner) aiStep(g *Graph, n *Node, step *Step, in map[string]string) (map[string]string, map[string]string, error) {
	cfg, err := r.aiConfig(g)
	if err != nil {
		return nil, nil, err
	}
	step.Inputs["provider"], step.Inputs["model"] = cfg.provider, cfg.model
	ctx, cancel := context.WithTimeout(r.ctx, time.Duration(intAttr(n.Attrs, "timeoutSec", defaultAITimeoutSec))*time.Second)
	defer cancel()
	var reply string
	if cfg.provider == "openai" {
		reply, err = askOpenAI(ctx, cfg, in["system"], in["prompt"])
	} else {
		reply, err = askClaude(ctx, cfg, in["system"], in["prompt"])
	}
	if err != nil {
		return nil, nil, err
	}
	reply = reply[:min(len(reply), maxOutput)]
	return map[string]string{"reply": reply}, parseKV(reply), nil
}

// askClaude sends one user message through the Anthropic SDK. With c.fallback, the beta API lets the
// server retry a refused request on a fallback model.
func askClaude(ctx context.Context, c aiConfig, system, prompt string) (string, error) {
	// WithoutEnvironmentDefaults: ANTHROPIC_* env vars must not change where the key goes (or which key).
	client := anthropic.NewClient(option.WithoutEnvironmentDefaults(), option.WithAPIKey(c.key),
		option.WithBaseURL(c.baseURL), option.WithMaxRetries(claudeMaxRetries),
		option.WithHTTPClient(&http.Client{Transport: outboundTransport}))
	var text strings.Builder
	var refused bool
	var category, explanation string
	if c.fallback {
		p := anthropic.BetaMessageNewParams{
			Model:     anthropic.Model(c.model),
			MaxTokens: claudeMaxTokens,
			Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(prompt))},
			Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
			Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		}
		if system != "" {
			p.System = []anthropic.BetaTextBlockParam{{Text: system}}
		}
		msg, err := client.Beta.Messages.New(ctx, p)
		if err != nil {
			return "", claudeError(err)
		}
		for _, b := range msg.Content {
			if b.Type == "text" {
				text.WriteString(b.Text)
			}
		}
		refused = msg.StopReason == anthropic.BetaStopReasonRefusal
		category, explanation = string(msg.StopDetails.Category), msg.StopDetails.Explanation
	} else {
		p := anthropic.MessageNewParams{
			Model:     anthropic.Model(c.model),
			MaxTokens: claudeMaxTokens,
			Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(prompt))},
		}
		if system != "" {
			p.System = []anthropic.TextBlockParam{{Text: system}}
		}
		msg, err := client.Messages.New(ctx, p)
		if err != nil {
			return "", claudeError(err)
		}
		for _, b := range msg.Content {
			if b.Type == "text" {
				text.WriteString(b.Text)
			}
		}
		refused = msg.StopReason == anthropic.StopReasonRefusal
		category, explanation = string(msg.StopDetails.Category), msg.StopDetails.Explanation
	}
	if refused {
		return "", fmt.Errorf("claude refused the request (category %q): %s", category, cmp.Or(explanation, "no explanation given"))
	}
	return text.String(), nil
}

// claudeError keeps the status code and the API's message; the SDK's own text holds the request URL and raw body.
func claudeError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		return fmt.Errorf("claude API error %d: %s", apiErr.StatusCode, cmp.Or(apiErr.Message, http.StatusText(apiErr.StatusCode)))
	}
	return fmt.Errorf("claude request: %w", err)
}

// askOpenAI calls an OpenAI-compatible chat completions API (OpenAI, Ollama, LM Studio, vLLM...).
// No retries: local servers fail for reasons a retry does not fix, and the step can be re-run.
func askOpenAI(ctx context.Context, c aiConfig, system, prompt string) (string, error) {
	type msg struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	var msgs []msg
	if system != "" {
		msgs = append(msgs, msg{"system", system})
	}
	body, err := json.Marshal(map[string]any{"model": c.model, "messages": append(msgs, msg{"user", prompt})})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(c.baseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("openai request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := (&http.Client{Transport: outboundTransport}).Do(req)
	if err != nil {
		return "", fmt.Errorf("openai request: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxAIResponse))
	if err != nil {
		return "", fmt.Errorf("openai response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("openai API error %d: %s", resp.StatusCode, b[:min(len(b), maxAIErrorBody)])
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(b, &out); err != nil || len(out.Choices) == 0 {
		return "", errors.New("openai response has no choices[0].message.content")
	}
	return out.Choices[0].Message.Content, nil
}
