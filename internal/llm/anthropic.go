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

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"smart-campaign-composer/internal/app"
	"smart-campaign-composer/internal/domain"
)

const (
	defaultModel = "claude-opus-5-6"
	effort       = anthropic.OutputConfigEffortMedium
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
func New(apiKey, model string) app.LLM {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return Mock{}
	}
	return NewAnthropic(apiKey, model)
}

// Anthropic writes rules and content with a Claude model. It has no tools and never sees user
// data.
type Anthropic struct {
	client anthropic.Client
	model  string
}

// NewAnthropic uses the default model if model is empty.
func NewAnthropic(apiKey, model string, options ...option.RequestOption) *Anthropic {
	model = strings.TrimSpace(model)
	if model == "" {
		model = defaultModel
	}
	// Without the first option the SDK would also read other settings from the environment.
	options = append([]option.RequestOption{
		option.WithoutEnvironmentDefaults(), option.WithAPIKey(apiKey),
	}, options...)
	return &Anthropic{client: anthropic.NewClient(options...), model: model}
}

func (a *Anthropic) Name() string { return a.model }

func (*Anthropic) Examples() []string { return nil }

func (a *Anthropic) GenerateRule(ctx context.Context, request string) ([]byte, error) {
	text, err := a.ask(ctx, "rule", rulePrompt, request, anthropic.OutputConfigParam{
		Effort: effort,
		Format: anthropic.JSONOutputFormatParam{Schema: ruleSchema},
	})
	return []byte(text), err
}

func (a *Anthropic) GenerateContent(ctx context.Context, request string, channels []domain.Channel) (domain.Content, error) {
	system := contentPrompt + contentFormat(channels)
	text, err := a.ask(ctx, "content", system, request, anthropic.OutputConfigParam{Effort: effort})
	if err != nil {
		return domain.Content{}, err
	}
	return parseContent(text, channels)
}

// ask returns the answer to a campaign request. An answer that is refused or cut off is an error.
func (a *Anthropic) ask(ctx context.Context, call, system, request string, output anthropic.OutputConfigParam) (string, error) {
	// The request is untrusted. As a JSON string it cannot end early and pose as instructions.
	input, err := json.Marshal(map[string]string{"campaign_request": request})
	if err != nil {
		return "", err
	}
	params := anthropic.MessageNewParams{
		Model:        a.model,
		MaxTokens:    maxTokens,
		System:       []anthropic.TextBlockParam{{Text: system}},
		Messages:     []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(string(input)))},
		OutputConfig: output,
	}
	message, err := a.send(ctx, call, params)
	if err == nil && message.StopReason == anthropic.StopReasonSchemaEnforcementFailed {
		// The request is valid, so the same one can succeed the second time.
		message, err = a.send(ctx, call, params)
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
	for _, block := range message.Content {
		if text, ok := block.AsAny().(anthropic.TextBlock); ok {
			return text.Text, nil
		}
	}
	return "", errors.New("the answer has no text")
}

// send relies on the SDK to retry connection errors, 429 and 5xx.
func (a *Anthropic) send(ctx context.Context, call string, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	message, err := a.client.Messages.New(ctx, params)
	if err != nil {
		return nil, err
	}
	slog.Info("llm answered", "call", call, "model", a.model, "stop_reason", message.StopReason,
		"input_tokens", message.Usage.InputTokens, "output_tokens", message.Usage.OutputTokens)
	return message, nil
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
