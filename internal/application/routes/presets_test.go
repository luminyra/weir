package routes

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain"
	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/domain/routing"
	"github.com/luminyra/weir/internal/domain/upstream"
)

type presetList []PresetModel

func (p presetList) Models() []PresetModel { return p }

func TestPresets(t *testing.T) {
	s, w := newService()
	ctx := context.Background()
	if list, err := s.PresetModels(ctx, ""); err != nil || len(list) != 0 {
		t.Errorf("no presets: %v %v", list, err)
	}
	price := toll.Price{Rates: map[toll.Meter]toll.Rate{toll.InputTokens: 1}}
	s.Presets = presetList{
		{Preset: "openai", Model: "gpt-x", Route: "gpt", Price: &price},
		{Preset: "openai", Model: "embed-x", Route: "embed", Kind: routing.KindEmbedding},
		{Preset: "openai", Model: "rerank-x", Route: "rerank", Kind: routing.KindRerank},
		{Preset: "zhipu", Model: "glm-x", Route: "glm"},
	}
	w.prices["openai|gpt-x"] = price
	w.providers = append(w.providers, upstream.Provider{Name: "OAI", Preset: "openai"}, upstream.Provider{Name: "z", Preset: "zhipu"})
	actor := access.Actor{Name: "admin", Admin: true}

	got, err := s.ApplyPresets(ctx, actor, ApplyPresets{Provider: "oai", Models: []string{"GPT-X", "nope"}})
	if err != nil || len(got.Created) != 1 || got.Created[0].Name != "gpt" || got.Created[0].Targets[0] != (routing.Target{Provider: "OAI", Model: "gpt-x"}) ||
		len(got.Skipped) != 1 || got.Skipped[0].Model != "nope" {
		t.Fatalf("apply: %+v %v", got, err)
	}
	// All of them: gpt exists, and the provider has no rerank endpoint.
	got, err = s.ApplyPresets(ctx, actor, ApplyPresets{Provider: "OAI"})
	if err != nil || len(got.Created) != 1 || got.Created[0].Name != "embed" || got.Created[0].Kind != routing.KindEmbedding || len(got.Skipped) != 2 {
		t.Fatalf("apply all: %+v %v", got, err)
	}

	list, err := s.PresetModels(ctx, "OpenAI")
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %v %v", list, err)
	}
	if list[0].Charged == nil || list[0].PriceSource != PricePreset || len(list[0].Routes) != 1 || list[0].Routes[0] != "gpt" {
		t.Errorf("gpt view: %+v", list[0])
	}
	if list[2].Charged != nil || list[2].Routes != nil {
		t.Errorf("rerank view: %+v", list[2])
	}
	if all, _ := s.PresetModels(ctx, ""); len(all) != 4 {
		t.Errorf("all: %d", len(all))
	}

	for _, req := range []ApplyPresets{{Provider: "missing"}, {Provider: "chat"}, {Provider: "z", Models: nil}} {
		if req.Provider == "z" {
			s.Presets = presetList{}
		}
		if _, err := s.ApplyPresets(ctx, actor, req); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	w.fail = errors.New("down")
	if _, err := s.PresetModels(ctx, ""); err == nil {
		t.Error("list ignored the store")
	}
	s.Presets = presetList{{Preset: "zhipu", Model: "glm-x", Route: "glm"}}
	if _, err := s.ApplyPresets(ctx, actor, ApplyPresets{Provider: "z"}); err == nil {
		t.Error("apply ignored the store")
	}
}
