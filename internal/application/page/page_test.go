package page

import (
	"strconv"
	"testing"
)

func TestMap(t *testing.T) {
	p := Map(Page[int]{Items: []int{1, 2}, Next: "c"}, strconv.Itoa)
	if len(p.Items) != 2 || p.Items[1] != "2" || p.Next != "c" {
		t.Errorf("%+v", p)
	}
	if empty := Map(Page[int]{}, strconv.Itoa); empty.Items == nil || len(empty.Items) != 0 {
		t.Errorf("empty page %+v", empty)
	}
}
