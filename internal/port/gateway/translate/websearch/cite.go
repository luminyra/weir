package websearch

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/loom"
)

// marker finds the citation marks vendors write in an answer: [7],
// [ref_7], [citation:7], [来源：ref_7], 【7】, 【ref_7】, Spark's [^7^]
// and ERNIE's ^[7]^ and ^[7][12]^ groups.
var marker = regexp.MustCompile(`\^(?:\[\d+\])+\^|\[\^\d+\^\]|\[(?:ref_|citation:|来源：ref_)?\d+\]|【(?:ref_)?\d+】`)

var number = regexp.MustCompile(`\d+`)

// source is a search result with the number the vendor cites it by,
// empty when it has none.
type source struct {
	loom.Source
	id string
}

// bind binds the citation marks of a text to the sources whose number
// they name. A mark that names a source becomes a citation of the mark's
// span; marks of no known source are left alone, so that a number never
// binds by a source's position alone.
func bind(text string, sources []source) []loom.Citation {
	byID := map[string]loom.Source{}
	for _, s := range sources {
		if s.id != "" {
			if old, dup := byID[s.id]; dup && old.URL != s.URL {
				// A conflicting ID cannot establish which page the text cites.
				byID[s.id] = loom.Source{}
			} else {
				byID[s.id] = s.Source
			}
		}
	}
	if len(byID) == 0 {
		return nil
	}
	var out []loom.Citation
	for _, m := range marker.FindAllStringIndex(text, -1) {
		start := utf8.RuneCountInString(text[:m[0]])
		end := start + utf8.RuneCountInString(text[m[0]:m[1]])
		seen := map[string]bool{}
		for _, id := range number.FindAllString(text[m[0]:m[1]], -1) {
			id = canonical(id)
			s, ok := byID[id]
			if !ok || s.URL == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, loom.Citation{URL: s.URL, Title: s.Title, Start: start, End: end})
		}
	}
	return out
}

// canonical writes a number without leading zeros, so that [07] does not
// name source 7.
func canonical(id string) string {
	n, err := strconv.Atoi(id)
	if err != nil || strconv.Itoa(n) != id {
		return "\x00" + id
	}
	return id
}

// webURL reports an absolute http or https URL.
func webURL(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// readSource reads a search result in any vendor's names.
func readSource(m map[string]any) (loom.Source, bool) {
	s := loom.Source{
		URL:     first(m, "url", "link"),
		Title:   first(m, "title", "name", "site_name", "site"),
		Snippet: first(m, "snippet", "content", "summary", "text"),
		PageAge: first(m, "page_age", "date", "publish_date", "published_at"),
	}
	s.URL = strings.TrimSpace(s.URL)
	return s, webURL(s.URL)
}

func first(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// idOf reads a source's number from a member, as a JSON number or a
// string of digits.
func idOf(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case float64:
		if v >= 0 && v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
	case string:
		v = strings.TrimSpace(v)
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return v
		}
	}
	return ""
}

// attach adds the searches of an answer before its first text or tool
// call, and binds the citation marks of its text parts to sources.
func attach(r *loom.Response, searches []loom.Part, sources []source) {
	for i := range r.Parts {
		if r.Parts[i].Kind == loom.PartText {
			r.Parts[i].Citations = append(r.Parts[i].Citations, bind(r.Parts[i].Text, sources)...)
		}
	}
	if len(searches) == 0 {
		return
	}
	at := len(r.Parts)
	for i, p := range r.Parts {
		if p.Kind == loom.PartText || p.Kind == loom.PartToolCall {
			at = i
			break
		}
	}
	r.Parts = append(r.Parts[:at], append(searches, r.Parts[at:]...)...)
}

// searchPart makes the part of one search.
func searchPart(id, query string, sources []source) loom.Part {
	s := &loom.Search{ID: id, Query: query}
	for _, src := range sources {
		s.Sources = append(s.Sources, src.Source)
	}
	return loom.Part{Kind: loom.PartWebSearch, Search: s}
}

// Sources lists the sources of an answer's searches, each URL once, in
// the order they came, then the URLs the answer cites that no search
// listed. Some vendors list no results on their search calls and name
// what they found only in citations: Ark's web_search_call carries just
// the query, its url_citation annotations the pages.
func Sources(r *loom.Response) []loom.Source {
	seen := map[string]bool{}
	var out []loom.Source
	add := func(s loom.Source) {
		if s.URL != "" && !seen[s.URL] {
			seen[s.URL] = true
			out = append(out, s)
		}
	}
	for _, p := range r.Parts {
		if p.Kind == loom.PartWebSearch && p.Search != nil {
			for _, s := range p.Search.Sources {
				add(s)
			}
		}
	}
	for _, p := range r.Parts {
		if p.Kind == loom.PartText {
			for _, c := range p.Citations {
				add(loom.Source{URL: c.URL, Title: c.Title})
			}
		}
	}
	return out
}
