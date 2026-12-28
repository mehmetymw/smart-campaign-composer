package llm

import (
	"context"
	_ "embed"
	"encoding/json/v2"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

//go:embed prompts/language.txt
var languagePrompt string

var languageSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"languages": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	},
	"required":             []string{"languages"},
	"additionalProperties": false,
}

// Languages returns the ISO 639-1 codes of the languages in the texts. The eval checks the content
// with it. It does not say which language is expected, so the answer cannot follow the wish.
func (a *Anthropic) Languages(ctx context.Context, texts []string) ([]string, error) {
	input, err := json.Marshal(texts)
	if err != nil {
		return nil, err
	}
	messages := []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(string(input)))}
	text, err := a.answer(ctx, callLanguage, languagePrompt, messages, anthropic.OutputConfigParam{
		Effort: Effort,
		Format: anthropic.JSONOutputFormatParam{Schema: languageSchema},
	}, nil)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Languages []string `json:"languages"`
	}
	err = json.Unmarshal([]byte(text), &answer)
	return answer.Languages, err
}
