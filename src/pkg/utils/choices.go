package utils

import (
	"encoding/json"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
)

type ReplyChoice struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	Index int    `json:"index"`
}

// Persist identifiers only for actual reply controls. Never dispatch URL,
// payment or call actions supplied by another WhatsApp user.
func ReplyChoices(msg *waE2E.Message) []ReplyChoice {
	var out []ReplyChoice
	add := func(id, title, kind string, index int) {
		if strings.TrimSpace(id) != "" && strings.TrimSpace(title) != "" {
			out = append(out, ReplyChoice{id, title, kind, index})
		}
	}
	for _, section := range msg.GetListMessage().GetSections() {
		for _, row := range section.GetRows() {
			add(row.GetRowID(), row.GetTitle(), "list", len(out))
		}
	}
	for i, b := range msg.GetButtonsMessage().GetButtons() {
		if b.GetType() == waE2E.ButtonsMessage_Button_RESPONSE {
			add(b.GetButtonID(), b.GetButtonText().GetDisplayText(), "button", i)
		}
	}
	t := msg.GetTemplateMessage().GetHydratedTemplate()
	if t == nil {
		t = msg.GetTemplateMessage().GetHydratedFourRowTemplate()
	}
	for i, b := range t.GetHydratedButtons() {
		q := b.GetQuickReplyButton()
		if b.GetIndex() > 0 {
			i = int(b.GetIndex() - 1)
		}
		add(q.GetID(), q.GetDisplayText(), "template", i)
	}
	for i, b := range msg.GetInteractiveMessage().GetNativeFlowMessage().GetButtons() {
		var params struct {
			ID       string `json:"id"`
			Text     string `json:"display_text"`
			Sections []struct{ Rows []struct{ ID, Title string } }
		}
		if json.Unmarshal([]byte(b.GetButtonParamsJSON()), &params) != nil {
			continue
		}
		switch b.GetName() {
		case "quick_reply":
			add(params.ID, params.Text, "quick_reply", i)
		case "single_select":
			for _, s := range params.Sections {
				for _, r := range s.Rows {
					add(r.ID, r.Title, "single_select", len(out))
				}
			}
		}
	}
	return out
}
