package agents

import (
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

func TestAgentImageModelKeyTranslation(t *testing.T) {
	entries := []modelapp.ModelEntry{
		{ID: "mdl_chat", Key: "chat-model", Name: "Chat"},
		{ID: "mdl_img", Key: "img-model", Name: "Img"},
	}
	s, err := spec(agentIn{
		Name:         "Painter",
		SystemPrompt: "draw nicely",
		Model:        "chat-model",
		ImageModel:   "img-model",
		Tools:        []string{"image"},
	}, entries)
	if err != nil {
		t.Fatal(err)
	}
	if s.Model != "mdl_chat" || s.ImageModel != "mdl_img" {
		t.Fatalf("spec models = (%q, %q), want (mdl_chat, mdl_img)", s.Model, s.ImageModel)
	}

	d := &deps{groups: newGroupNames([]string{"image"}, nil)}
	out := d.out(domain.PresetView{Ref: domain.PresetRef{ID: "p1"}, Spec: s}, entries)
	if out.Model != "chat-model" || out.ImageModel != "img-model" {
		t.Fatalf("agentOut models = (%q, %q), want (chat-model, img-model)", out.Model, out.ImageModel)
	}
}
