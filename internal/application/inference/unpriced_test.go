package inference

import (
	"testing"

	"github.com/luminyra/toll"

	"github.com/luminyra/weir/internal/domain/routing"
)

// Every kind's narrow requests are those the gateway refuses with a price
// that covers the others alone.
func TestNarrowWays(t *testing.T) {
	for kind, tt := range map[string]struct {
		name  string
		rates []toll.Meter // cover the kind, not its narrow requests
	}{
		routing.KindChat:          {RefusedSearch, []toll.Meter{toll.InputTokens, toll.OutputTokens}},
		routing.KindSpeech:        {RefusedPlain, []toll.Meter{toll.InputTokens, toll.AudioOutputTokens}},
		routing.KindTranscription: {RefusedPlainText, []toll.Meter{toll.InputTokens, toll.AudioInputTokens, toll.OutputTokens}},
		routing.KindImage:         {RefusedEdits, []toll.Meter{toll.InputTokens, ImageOutputTokens}},
	} {
		price := toll.Price{Rates: map[toll.Meter]toll.Rate{}}
		for _, m := range tt.rates {
			price.Rates[m] = 1
		}
		name, ways := NarrowWays(kind)
		if name != tt.name || !WaysOf(kind).Covered(price, true) || ways.Covered(price, true) {
			t.Errorf("%s: %s %v", kind, name, ways)
		}
	}
	if name, ways := NarrowWays(routing.KindEmbedding); name != "" || ways != nil {
		t.Errorf("embeddings: %s %v", name, ways)
	}
}
