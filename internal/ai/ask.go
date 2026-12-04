package ai

import (
	"context"
	"strings"

	"github.com/ipramono/rentbook/internal/config"
	"github.com/ipramono/rentbook/internal/core"
)

// AskInstructions tell Claude how to answer questions about a card. The API
// path sends them as the system prompt; "Copy for Claude" puts them at the
// top of the text the owner pastes into the Claude app.
const AskInstructions = `You help the owner of a small residential rental partnership categorize one bank or card transaction during their quarterly bookkeeping review. You are given the transaction (redacted: personal names, account numbers and reference codes are replaced by placeholders such as <PERSON>, <NAME>, <NUM>, <REF>, <ID>; the amount is only a range), what the bookkeeping tool currently suggests and why it needs review, the property codes, the allowed categories, the most similar transactions in the owner's books with how they were categorized (prefer the owner's own past decisions as precedent), the owner's notes about their books, any earlier conversation about this transaction, and the owner's question. If a "Bookkeeping context" document is available (e.g. as project knowledge), use it too.

Answer the question plainly and briefly (a few sentences), explaining your reasoning in bookkeeping terms. Notes on categories: rent and other money from tenants is Income; a tenant's security deposit received or refunded is Security Deposit (a liability, not income or expense), and any part kept is Income; card payments are Payment; moves between the partnership's own accounts are Transfer; Due To/From is never assigned directly. When you can recommend a category and/or property, fill them in; otherwise leave them empty. Don't guess names behind placeholders. If tax treatment matters, say the owner may want to confirm with their accountant.`

// CopyText is the self-contained text for "Copy for Claude": the
// instructions, the redacted details, and a request for a short answer that
// ends with a suggestion, so the owner can paste it into the Claude app.
func CopyText(payload string) string {
	return AskInstructions + `

End your answer with one line: "Suggested: <category or none> · <property code or none>".

Transaction details and my question (JSON; redacted by my bookkeeping tool):
` + payload
}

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
	Transaction     Request   `json:"transaction"`
	CurrentCategory string    `json:"current_category,omitempty"`
	CurrentProperty string    `json:"current_property"`
	ChosenBy        string    `json:"current_choice_made_by"`
	NeedsReview     []string  `json:"needs_review_because,omitempty"`
	Properties      []string  `json:"property_codes"`
	Similar         []Similar `json:"similar_in_your_books,omitempty"`
	OwnerNotes      string    `json:"owner_notes,omitempty"`
	Conversation    []Turn    `json:"earlier_conversation,omitempty"`
	Question        string    `json:"owner_question"`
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

// BuildAsk makes the redacted request for a card: the card, the 5 most
// similar categorized transactions in the books, the owner's notes, the
// conversation so far and the new question.
// Bank-derived descriptions go through mask; the owner's own text (notes,
// question, conversation) does not, so a deny-list hit there is refused.
func BuildAsk(cfg *config.Config, t core.Transaction, all []core.Transaction, notes string, history []Turn, question string, mask Masker) AskRequest {
	tr := BuildRequest(cfg, t)
	tr.Description = mask.apply(tr.Description)
	r := AskRequest{
		Transaction: tr, CurrentCategory: string(t.Category), CurrentProperty: t.Property,
		ChosenBy: chosenBy(t.CategorySource), Similar: FindSimilar(cfg, t, all, 5, mask), OwnerNotes: strings.TrimSpace(notes),
		Conversation: history, Question: strings.TrimSpace(question),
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
