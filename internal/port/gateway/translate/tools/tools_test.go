package tools

import (
	"slices"
	"testing"

	"github.com/luminyra/weir/internal/domain/upstream"
)

func search(t *Tool) bool { return t.Kind() == "web_search" }

func TestFind(t *testing.T) {
	const responses, chat = upstream.DialectResponses, upstream.DialectOpenAI
	for _, tc := range []struct {
		dialect, member, in, rest string
		found                     int
	}{
		{chat, "tools", `[{"type":"web_search"},{"type":"function"}]`, `[{"type":"function"}]`, 1},
		{chat, "tools", `[{"type":"function"} , {"type":"web_search_20250305"}, 1, {"type":"web_search"}]`, `[{"type":"function"}, 1]`, 2},
		{chat, "tools", `[{"type":"web_search"} , {"type":"web_search"} , {"type":"function"}]`, `[{"type":"function"}]`, 2},
		{chat, "tools", `[{"type":"web_search"}]`, `[]`, 1},
		{chat, "tools", `[{"type":"namespace","tools":[{"type":"web_search"}]}]`, ``, 0},
		{chat, "input", `[{"type":"additional_tools","tools":[{"type":"web_search"}]}]`, ``, 0},
		{responses, "tools", `[{"tools":[{"type":"web_search"}],"type":"namespace"},{"type":"function"}]`, `[{"type":"function"}]`, 1},
		{responses, "tools", `[{"type":"web_search"},{"type":"namespace","tools":[{"type":"web_search"},{"type":"function"},{"type":"web_search"}]}]`, `[{"type":"namespace","tools":[{"type":"function"}]}]`, 3},
		{responses, "tools", `[{"type":"namespace","tools":[{"type":"namespace","tools":[{"type":"web_search"}]}]}]`, `[]`, 1},
		{responses, "tools", `[{"type":"function","tools":[{"type":"web_search"}]}]`, ``, 0},
		{responses, "input", `[{"type":"mcp_list_tools","tools":[{"type":"web_search"}]}]`, ``, 0},
		{responses, "input", `[{"type":"tool_search_output","tools":[{"type":"web_search"}]}]`, `[{"type":"tool_search_output","tools":[]}]`, 1},
		{responses, "input", `[{"type":"additional_tools","tools":[{"type":"web_search"}]},{"role":"user"}]`, `[{"role":"user"}]`, 1},
		{responses, "input", `[{"type":"web_search"}]`, ``, 0},
		{responses, "input", `"web_search"`, ``, 0},
		{responses, "tools", `{"type":"web_search"}`, ``, 0},
		{responses, "tools", ``, ``, 0},
		{responses, "tools", `[{"type":1},{"type":"web_search","model":["a",{"model":"b"}]}`, ``, 1},
	} {
		found := Find(tc.dialect, tc.member, []byte(tc.in), search)
		if len(found) != tc.found {
			t.Errorf("%s %s: %+v", tc.dialect, tc.in, found)
		}
		if tc.rest == "" && tc.found > 0 {
			continue
		}
		rest, cut := Cut(tc.dialect, tc.member, []byte(tc.in), search)
		if want := tc.rest; cut != (tc.found > 0) || cut && string(rest) != want || !cut && string(rest) != tc.in {
			t.Errorf("%s %s: left %s", tc.dialect, tc.in, rest)
		}
	}
	got := Find(chat, "tools", []byte(`[{"type":"a","function":{"x":1,"name":"f"},"environment":{"type":"local"},"model":"m"}]`), func(*Tool) bool { return true })
	if len(got) != 1 || got[0].Function != "f" || got[0].Environment != "local" || !slices.Equal(got[0].Models, []string{"m"}) {
		t.Errorf("%+v", got)
	}
}

func TestModels(t *testing.T) {
	for in, want := range map[string][]string{
		`"a"`: {"a"}, `["a",["b"],{"model":"c","x":["d"]},{"model":{"model":"e"}},1,null]`: {"a", "b", "c", "e"}, `true`: nil, `{"name":"a"}`: nil, `["a"`: {"a"},
	} {
		if got := Models([]byte(in)); !slices.Equal(got, want) {
			t.Errorf("%s: %q", in, got)
		}
	}
}
