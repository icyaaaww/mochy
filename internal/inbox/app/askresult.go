package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
)

// The texts a question that got no answer gives the model. None reads like
// a choice the user made (code:inbox#5).
const (
	textProceed    = ". Proceed using your best judgment based on the context so far, tell the user what you assumed, and re-ask later if it is still relevant."
	textSuperseded = "No answer: the user sent a new message instead of answering these questions. Follow that message; re-ask only if it still leaves the question open."
	textUserStop   = "No answer: the user stopped the run before answering these questions."
	textRunEnded   = "No answer: the run ended before the user answered these questions."
)

// Text is the result text of q concluded with o and whether it is an
// error result; it is what Result wraps.
func Text(q domain.Question, o domain.Outcome) (string, bool) {
	if q.Kind() == domain.KindApproval {
		name := approvalLabel(q)
		d := domain.DecisionOf(q.Kind(), o)
		switch {
		case d == domain.DecisionApproved:
			return fmt.Sprintf("The user approved mounting machine %s.", q.Subject()), false
		case d == domain.DecisionDenied || o.Kind == domain.OutcomeSuperseded:
			// A new message instead of an answer leaves the machine
			// unmounted, which the model must read as a refusal. The
			// approval itself records no decision.
			return fmt.Sprintf("the user declined to let this conversation use their computer %q; stay on a container or ask the user why access was refused", name), true
		case d == domain.DecisionTimedOut:
			return fmt.Sprintf("could not get permission to use %q: the user was away and did not answer, so access stays denied; continue on a container and tell the user you need their computer", name), true
		}
		return "The question was withdrawn because the run ended.", true
	}
	switch o.Kind {
	case domain.OutcomeAnswered:
		return answerText(q.Intent().Prompts, *o.Answer), false
	case domain.OutcomeTimedOut:
		if q.Engaged() {
			return "No response: the user started answering but left without submitting and was away for " +
				Duration(q.Window()) + textProceed, false
		}
		return "No response: the user was away for " + Duration(q.Window()) + " without answering" + textProceed, false
	case domain.OutcomeSuperseded:
		return textSuperseded, false
	}
	if o.Reason == ReasonUserStop {
		return textUserStop, false
	}
	return textRunEnded, false
}

// approvalLabel is how the model is told which machine an approval was
// about: its stored name, else its id.
func approvalLabel(q domain.Question) string {
	if s := q.Intent().Subject; s != nil && s.Label != "" {
		return s.Label
	}
	return q.Subject()
}

func answerText(prompts []domain.Prompt, a domain.Answer) string {
	pairs := make([]string, len(prompts))
	for i, p := range prompts {
		var s domain.Selection
		if i < len(a.Selections) {
			s = a.Selections[i]
		}
		pairs[i] = fmt.Sprintf("%q=%q", p.Text, strings.Join(choices(s), ", "))
	}
	return fmt.Sprintf("User has answered your questions: %s. You can now continue with the user's answers in mind.",
		strings.Join(pairs, ", "))
}

func choices(s domain.Selection) []string {
	out := append([]string{}, s.Labels...)
	if s.Other != "" {
		out = append(out, s.Other)
	}
	return out
}

// Duration renders 30s, 30m or 1h30m rather than 30m0s.
func Duration(d time.Duration) string {
	s := d.Round(time.Second).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// answerView is one submitted answer as the card shows it.
type answerView struct {
	Selected []string `json:"selected"`
	Other    string   `json:"other,omitempty"`
}

// card is a settled question's display card (code:inbox#24). Prompt is an
// approval's own card, which the call's arguments do not carry.
type card struct {
	Status  string          `json:"status"`
	Answers []answerView    `json:"answers,omitempty"`
	Prompt  json.RawMessage `json:"prompt,omitempty"`
}

// CardKey is the display key of the card on the call's result node.
const CardKey = "ask_user_question"

// Card is the card of a question concluded with o, the value of CardKey.
func Card(o domain.Outcome) json.RawMessage {
	c := card{Status: QuestionStatus(o)}
	if a := o.Answer; a != nil {
		for _, s := range a.Selections {
			c.Answers = append(c.Answers, answerView{Selected: append([]string{}, s.Labels...), Other: s.Other})
		}
	}
	b, _ := json.Marshal(c) // strings only, always marshals
	return b
}

// ApprovalDisplay is display with the card of approval q concluded with o
// added under CardKey, as the old system put a settled mount prompt on the
// call's result: its status, the option the verdict picked as the answer,
// and the prompt itself, so a card read back from history still shows what
// was asked and what was chosen.
func ApprovalDisplay(display json.RawMessage, q domain.Question, o domain.Outcome) json.RawMessage {
	return withCard(display, ApprovalSettledCard(q, o))
}

// ApprovalSettledCard is the card of approval q concluded with o, the value
// of CardKey: its status, the option the verdict picked, and its prompt.
func ApprovalSettledCard(q domain.Question, o domain.Outcome) json.RawMessage {
	c := card{Status: QuestionStatus(o), Prompt: ApprovalCard(q)}
	if p := q.Intent().Approval; p != nil && o.Answer != nil && o.Answer.Verdict != nil {
		if label, ok := p.Label(*o.Answer.Verdict); ok {
			c.Answers = []answerView{{Selected: []string{label}}}
		}
	}
	b, _ := json.Marshal(c) // strings and a prompt that marshalled, always marshals
	return b
}

// Display is display with the card of a question concluded with o added
// under CardKey; the keys the tool wrote stay. A display that is not an
// object is replaced.
func Display(display json.RawMessage, o domain.Outcome) json.RawMessage {
	return withCard(display, Card(o))
}

// WithCard is display with the card c under CardKey; a display that is not
// an object is replaced.
func WithCard(display, c json.RawMessage) json.RawMessage { return withCard(display, c) }

// withCard is display with c under CardKey; a display that is not an
// object is replaced.
func withCard(display, c json.RawMessage) json.RawMessage {
	m := map[string]json.RawMessage{}
	if len(display) > 0 && json.Unmarshal(display, &m) != nil {
		m = map[string]json.RawMessage{}
	}
	m[CardKey] = c
	b, _ := json.Marshal(m) // raw messages that decoded, always marshals
	return b
}
