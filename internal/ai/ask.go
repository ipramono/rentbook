package ai

import (
	"context"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// Turn is one message in an "Ask Claude" conversation about a card.
type Turn struct {
	Role string `json:"role"` // "owner" or "claude"
	Text string `json:"text"`
}

// AskRequest is everything the advisor sees about one card (SPEC.md §17.4).
// Like Request it is redacted: no account ids or digits, no exact amount, no
// raw description, no rule names (they can contain tenant names), and only
// property codes.
type AskRequest struct {
	Transaction     Request  `json:"transaction"`
	CurrentCategory string   `json:"current_category,omitempty"`
	CurrentProperty string   `json:"current_property"`
	ChosenBy        string   `json:"current_choice_made_by"`
	NeedsReview     []string `json:"needs_review_because,omitempty"`
	Properties      []string `json:"property_codes"`
	Conversation    []Turn   `json:"earlier_conversation,omitempty"`
	Question        string   `json:"owner_question"`
}

// AskReply is the advisor's answer: an explanation and, when it has one, a
// suggested category and property (empty when it can't tell).
type AskReply struct {
	Reply      string  `json:"reply"`
	Category   string  `json:"category"`
	Property   string  `json:"property"`
	Confidence float64 `json:"confidence"`
}

// Advisor answers questions about one card.
type Advisor interface {
	Ask(ctx context.Context, r AskRequest) (AskReply, error)
	Model() string
}

var reasonText = map[string]string{
	core.ReasonNoRule:            "no rule matched",
	core.ReasonRuleConflict:      "two rules disagree",
	core.ReasonPropertyAmbiguous: "the amount fits none of the known property splits",
	core.ReasonAILowConfidence:   "an earlier AI suggestion was unsure",
}

func chosenBy(src string) string {
	switch {
	case src == "":
		return "nothing yet"
	case src == "decision":
		return "the owner"
	case src == "default":
		return "the account's default property"
	case strings.HasPrefix(src, "ai"):
		return "an AI suggestion"
	case strings.HasPrefix(src, "payment:"):
		return "payment matching"
	case strings.HasPrefix(src, "rule:"):
		return "a bookkeeping rule"
	}
	return "a bookkeeping rule"
}

// BuildAsk makes the redacted request for a card, the conversation so far
// and the owner's new question.
func BuildAsk(cfg *config.Config, t core.Transaction, history []Turn, question string) AskRequest {
	r := AskRequest{
		Transaction: BuildRequest(cfg, t), CurrentCategory: string(t.Category), CurrentProperty: t.Property,
		ChosenBy: chosenBy(t.CategorySource), Conversation: history, Question: strings.TrimSpace(question),
	}
	for _, x := range t.ReviewReasons {
		if s, ok := reasonText[x]; ok {
			r.NeedsReview = append(r.NeedsReview, s)
		}
	}
	for _, p := range cfg.Properties {
		code := p.Code
		if p.Scope == "partial" {
			code += " (only partly kept in these books; a property manager keeps the rest)"
		}
		r.Properties = append(r.Properties, code)
	}
	return r
}

// MarshalAsk encodes an AskRequest as the exact text sent (no HTML escaping).
func MarshalAsk(r AskRequest) (string, error) { return marshal(r) }
