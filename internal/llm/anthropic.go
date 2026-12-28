package llm

import (
	"context"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/prometheus/client_golang/prometheus"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const (
	defaultModel = "claude-opus-5-6"
	// Effort is how much the model thinks before it answers.
	Effort = anthropic.OutputConfigEffortMedium
	// maxTokens also covers the thinking of the model, which is not part of the answer.
	maxTokens = 16000
)

var (
	//go:embed prompts/rule.txt
	rulePrompt string
	//go:embed prompts/rule_schema.json
	ruleSchemaJSON []byte
	//go:embed prompts/content.txt
	contentPrompt string

	ruleSchema = buildRuleSchema()
)

// New returns the real LLM if there is an API key and the mock if there is none.
func New(apiKey, model string, registerer prometheus.Registerer) app.LLM {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		// The mock calls no LLM, so the metrics are there but stay at zero.
		newMetrics(registerer)
		return Mock{Pause: mockPause}
	}
	return NewAnthropic(apiKey, model, registerer)
}

// Anthropic writes rules and content with a Claude model. It has no tools and never sees user
// data.
type Anthropic struct {
	client  anthropic.Client
	model   string
	metrics metrics
}

// NewAnthropic uses the default model if model is empty.
func NewAnthropic(apiKey, model string, registerer prometheus.Registerer, options ...option.RequestOption) *Anthropic {
	model = strings.TrimSpace(model)
	if model == "" {
		model = defaultModel
	}
	// Without the first option the SDK would also read other settings from the environment.
	options = append([]option.RequestOption{
		option.WithoutEnvironmentDefaults(), option.WithAPIKey(apiKey),
	}, options...)
	return &Anthropic{client: anthropic.NewClient(options...), model: model, metrics: newMetrics(registerer)}
}

func (a *Anthropic) Name() string { return a.model }

func (*Anthropic) Examples() []string { return nil }

func (a *Anthropic) GenerateRule(ctx context.Context, request string, correction *app.Correction) ([]byte, error) {
	text, err := a.ask(ctx, callRule, rulePrompt, request, correction, anthropic.OutputConfigParam{
		Effort: Effort,
		Format: anthropic.JSONOutputFormatParam{Schema: ruleSchema},
	}, nil)
	return []byte(text), err
}

func (a *Anthropic) GenerateContent(ctx context.Context, request string, channels []domain.Channel,
	correction *app.Correction, show func(domain.Content)) (domain.Content, string, error) {
	system := contentPrompt + contentFormat(channels)
	answer, err := a.ask(ctx, callContent, system, request, correction, anthropic.OutputConfigParam{Effort: Effort},
		func(text string) { show(partialContent(text, channels)) })
	if err != nil {
		return domain.Content{}, "", err
	}
	content, err := parseContent(answer, channels)
	return content, answer, err
}

// ask returns the answer to a campaign request. If show is not nil, it gets everything written so
// far during the call.
func (a *Anthropic) ask(ctx context.Context, call, system, request string, correction *app.Correction,
	output anthropic.OutputConfigParam, show func(string)) (string, error) {
	// The request is untrusted. As a JSON string it cannot end early and pose as instructions.
	input, err := json.Marshal(map[string]string{"campaign_request": request})
	if err != nil {
		return "", err
	}
	messages := []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(string(input)))}
	more, err := correctionMessages(correction)
	if err != nil {
		return "", err
	}
	return a.answer(ctx, call, system, append(messages, more...), output, show)
}

// answer returns the text of a complete answer. One that is refused or cut off is an error.
func (a *Anthropic) answer(ctx context.Context, call, system string, messages []anthropic.MessageParam,
	output anthropic.OutputConfigParam, show func(string)) (string, error) {
	params := anthropic.MessageNewParams{
		Model:        a.model,
		MaxTokens:    maxTokens,
		System:       []anthropic.TextBlockParam{{Text: system}},
		Messages:     messages,
		OutputConfig: output,
	}
	message, err := a.send(ctx, call, params, show)
	if err == nil && message.StopReason == anthropic.StopReasonSchemaEnforcementFailed {
		// The request is valid, so the same one can succeed the second time.
		message, err = a.send(ctx, call, params, show)
	}
	if err != nil {
		return "", err
	}
	switch message.StopReason {
	case anthropic.StopReasonEndTurn:
	case anthropic.StopReasonRefusal:
		return "", fmt.Errorf("%w: category %q", app.ErrLLMRefused, message.StopDetails.Category)
	default:
		return "", fmt.Errorf("the answer is not complete: stop reason %q", message.StopReason)
	}
	text := answerText(message)
	// The API does not accept a blank text back, so there could be no correction either.
	if strings.TrimSpace(text) == "" {
		return "", errors.New("the answer has no text")
	}
	return text, nil
}

// answerText returns the first text of the answer. The blocks before it hold the thinking.
func answerText(message *anthropic.Message) string {
	for _, block := range message.Content {
		if block.Type == "text" {
			return block.Text
		}
	}
	return ""
}

// send relies on the SDK to retry connection errors, 429 and 5xx.
func (a *Anthropic) send(ctx context.Context, call string, params anthropic.MessageNewParams, show func(string)) (*anthropic.Message, error) {
	var message *anthropic.Message
	var err error
	started := time.Now()
	if show == nil {
		message, err = a.client.Messages.New(ctx, params)
	} else {
		message, err = a.stream(ctx, params, show)
	}
	a.metrics.record(call, time.Since(started), message, err)
	if err != nil {
		return nil, err
	}
	slog.Info("llm answered", "call", call, "model", a.model, "stop_reason", message.StopReason,
		"input_tokens", message.Usage.InputTokens, "output_tokens", message.Usage.OutputTokens)
	return message, nil
}

// stream gets the answer piece by piece. If the connection breaks off, the stop reason is missing.
func (a *Anthropic) stream(ctx context.Context, params anthropic.MessageNewParams, show func(string)) (*anthropic.Message, error) {
	stream := a.client.Messages.NewStreaming(ctx, params)
	defer stream.Close()
	message := &anthropic.Message{}
	for stream.Next() {
		event := stream.Current()
		if err := message.Accumulate(event); err != nil {
			return nil, err
		}
		if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" {
			show(answerText(message))
		}
	}
	return message, stream.Err()
}

// buildRuleSchema adds the lists that the domain owns to the schema file. The rest stays raw,
// because the LLM writes the fields in the order of the schema and a map would sort them.
func buildRuleSchema() map[string]any {
	var file, definitions map[string]jsontext.Value
	err := errors.Join(json.Unmarshal(ruleSchemaJSON, &file), json.Unmarshal(file["$defs"], &definitions))
	if err != nil {
		panic(fmt.Sprintf("rule schema: %v", err))
	}
	schema := map[string]any{}
	for name, value := range file {
		schema[name] = value
	}
	schema["$defs"] = map[string]any{
		"period": definitions["period"],
		"city":   map[string]any{"type": "string", "enum": domain.Cities()},
		"reason": map[string]any{"type": "string", "enum": domain.UnsupportedReasons()},
	}
	return schema
}
