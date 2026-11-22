// Package anthropic implements ai.Suggester with the Claude API.
// Only the CLI wires it in; core packages never import it.
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/ipramono/rentbook/internal/ai"
)

const systemPrompt = `You categorize bank and credit-card transactions for a small residential rental partnership's bookkeeping.

Choose exactly one category from the provided list for the transaction. Personal names, account numbers and reference codes have been replaced with placeholders such as <PERSON>, <NAME>, <NUM>, <REF> and <ID>; do not try to infer them. The amount is given only as a range. "direction" is "in" for money received and "out" for money paid.

Guidance: rent and other money received from tenants is Income; a tenant's security deposit received, or refunded at move-out, is Security Deposit (not Income or an expense); card payments are Payment; moves between the partnership's own accounts are Transfer; utilities (power, water, sewer, internet) are Utility; contractors and repair supplies are Repair & Maintenance; consumables are Operating Supply.

Set confidence to how likely a careful bookkeeper would choose the same category (0 to 1). Use a low confidence when the description is ambiguous. Keep reason under 140 characters.`

// Client is an ai.Suggester backed by the Claude API.
type Client struct {
	c         sdk.Client
	model     string
	fallbacks bool
}

// New returns a client. Credentials resolve the SDK's standard way
// (ANTHROPIC_API_KEY, or a profile from `ant auth login`); config never holds secrets.
func New(model string, fallbacks bool, opts ...option.RequestOption) *Client {
	return &Client{c: sdk.NewClient(opts...), model: model, fallbacks: fallbacks}
}

// Model implements ai.Suggester.
func (c *Client) Model() string { return c.model }

func schema(categories []string) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"category":   map[string]any{"type": "string", "enum": categories},
			"confidence": map[string]any{"type": "number"},
			"reason":     map[string]any{"type": "string"},
		},
		"required":             []string{"category", "confidence", "reason"},
		"additionalProperties": false,
	}
}

// Suggest implements ai.Suggester.
func (c *Client) Suggest(ctx context.Context, r ai.Request) (ai.Suggestion, error) {
	payload, err := ai.Marshal(r)
	if err != nil {
		return ai.Suggestion{}, err
	}
	params := sdk.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 4096, // thinking is always on for this model and counts toward the cap
		System:    []sdk.BetaTextBlockParam{{Text: systemPrompt}},
		Messages: []sdk.BetaMessageParam{
			sdk.NewBetaUserMessage(sdk.NewBetaTextBlock(payload)),
		},
		OutputConfig: sdk.BetaOutputConfigParam{
			Effort: sdk.BetaOutputConfigEffortLow, // a short classification
			Format: sdk.BetaJSONOutputFormatParam{Schema: schema(r.Categories)},
		},
	}
	if c.fallbacks {
		params.Betas = []sdk.AnthropicBeta{sdk.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = sdk.BetaFallbacksParamOfDefault()
	}
	msg, err := c.c.Beta.Messages.New(ctx, params)
	if err != nil {
		var apiErr *sdk.Error
		if errors.As(err, &apiErr) {
			return ai.Suggestion{}, fmt.Errorf("claude api: status %d", apiErr.StatusCode)
		}
		return ai.Suggestion{}, fmt.Errorf("claude api: %w", err)
	}
	switch msg.StopReason {
	case sdk.BetaStopReasonRefusal:
		return ai.Suggestion{}, errors.New("claude declined this row")
	case sdk.BetaStopReasonMaxTokens:
		return ai.Suggestion{}, errors.New("claude ran out of output tokens")
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(sdk.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var s ai.Suggestion
	if err := json.Unmarshal([]byte(text.String()), &s); err != nil {
		return ai.Suggestion{}, fmt.Errorf("claude api: unexpected answer: %w", err)
	}
	return s, nil
}

var _ ai.Suggester = (*Client)(nil)

const askPrompt = `You help the owner of a small residential rental partnership categorize one bank or card transaction during their quarterly bookkeeping review. You are given the transaction (redacted: personal names, account numbers and reference codes are replaced by placeholders such as <PERSON>, <NAME>, <NUM>, <REF>, <ID>; the amount is only a range), what the bookkeeping tool currently suggests and why it needs review, the property codes, the allowed categories, any earlier conversation about this transaction, and the owner's question.

Answer the question plainly and briefly (a few sentences), explaining your reasoning in bookkeeping terms. Notes on categories: rent and other money from tenants is Income; a tenant's security deposit received or refunded is Security Deposit (a liability, not income or expense), and any part kept is Income; card payments are Payment; moves between the partnership's own accounts are Transfer; Due To/From is never assigned directly. When you can recommend a category and/or property, fill them in; otherwise leave them empty. Don't guess names behind placeholders. If tax treatment matters, say the owner may want to confirm with their accountant.`

// Ask implements ai.Advisor. Each question is one self-contained request: the
// conversation so far travels as text inside it, so no assistant turns (and
// no thinking blocks) are replayed.
func (c *Client) Ask(ctx context.Context, r ai.AskRequest) (ai.AskReply, error) {
	payload, err := ai.MarshalAsk(r)
	if err != nil {
		return ai.AskReply{}, err
	}
	cats := append([]string{""}, r.Transaction.Categories...)
	codes := []string{""}
	for _, p := range r.Properties {
		codes = append(codes, strings.Fields(p)[0])
	}
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"reply":      map[string]any{"type": "string"},
			"category":   map[string]any{"type": "string", "enum": cats},
			"property":   map[string]any{"type": "string", "enum": codes},
			"confidence": map[string]any{"type": "number"},
		},
		"required":             []string{"reply", "category", "property", "confidence"},
		"additionalProperties": false,
	}
	params := sdk.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: 8000,
		System:    []sdk.BetaTextBlockParam{{Text: askPrompt}},
		Messages:  []sdk.BetaMessageParam{sdk.NewBetaUserMessage(sdk.NewBetaTextBlock(payload))},
		OutputConfig: sdk.BetaOutputConfigParam{
			Effort: sdk.BetaOutputConfigEffortMedium,
			Format: sdk.BetaJSONOutputFormatParam{Schema: schema},
		},
	}
	if c.fallbacks {
		params.Betas = []sdk.AnthropicBeta{sdk.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = sdk.BetaFallbacksParamOfDefault()
	}
	msg, err := c.c.Beta.Messages.New(ctx, params)
	if err != nil {
		var apiErr *sdk.Error
		if errors.As(err, &apiErr) {
			return ai.AskReply{}, fmt.Errorf("claude api: status %d", apiErr.StatusCode)
		}
		return ai.AskReply{}, fmt.Errorf("claude api: %w", err)
	}
	switch msg.StopReason {
	case sdk.BetaStopReasonRefusal:
		return ai.AskReply{}, errors.New("claude declined this question")
	case sdk.BetaStopReasonMaxTokens:
		return ai.AskReply{}, errors.New("claude ran out of output tokens")
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if t, ok := b.AsAny().(sdk.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var out ai.AskReply
	if err := json.Unmarshal([]byte(text.String()), &out); err != nil {
		return ai.AskReply{}, fmt.Errorf("claude api: unexpected answer: %w", err)
	}
	out.Confidence = min(max(out.Confidence, 0), 1)
	return out, nil
}

var _ ai.Advisor = (*Client)(nil)
