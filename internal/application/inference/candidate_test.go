package inference

import (
	"testing"
	"uuid"
)

func TestSplitID(t *testing.T) {
	id := uuid.NewV7()
	for _, c := range []struct {
		in, prov, model string
		cred            bool
	}{
		{"a|m", "a", "m", false},
		{"a|m@1|x", "a", "m@1|x", false},
		{"a|m|" + id.String(), "a", "m", true},
	} {
		prov, model, cred, ok := SplitID(c.in)
		if prov != c.prov || model != c.model || ok != c.cred || ok && cred != id {
			t.Errorf("SplitID(%q) = %q %q %v %v", c.in, prov, model, cred, ok)
		}
	}
}
