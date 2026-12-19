package websearch

import (
	"testing"

	"github.com/luminyra/loom"
)

// Ark lists no results on its web_search_call; the pages it found are only
// in the answer's url_citation annotations, and they are the sources.
func TestSourcesFromCitations(t *testing.T) {
	r := &loom.Response{Parts: []loom.Part{
		{Kind: loom.PartWebSearch, Search: &loom.Search{Query: "q", Sources: []loom.Source{{URL: "https://a.example", Title: "A"}}}},
		{Kind: loom.PartText, Text: "x", Citations: []loom.Citation{
			{URL: "https://b.example", Title: "B"}, {URL: "https://a.example", Title: "A again"}, {URL: ""}, {URL: "https://b.example"},
		}},
	}}
	got := Sources(r)
	if len(got) != 2 || got[0].URL != "https://a.example" || got[0].Title != "A" || got[1].URL != "https://b.example" || got[1].Title != "B" {
		t.Fatalf("sources %+v", got)
	}
	rep := NewReport("ark", "doubao", r)
	if len(rep.Sources) != 2 {
		t.Fatalf("report sources %+v", rep.Sources)
	}
}
