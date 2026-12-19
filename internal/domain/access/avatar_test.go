package access

import (
	"errors"
	"strings"
	"testing"

	"github.com/luminyra/weir/internal/domain"
)

func TestValidateAvatar(t *testing.T) {
	ok := []string{"", "data:image/png;base64,iVBORw0KGgo=", "data:image/webp;base64,UklGRg==", "data:image/jpeg;base64,/9j/4AAQ"}
	for _, s := range ok {
		if err := ValidateAvatar(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	bad := []string{
		"https://example.com/me.png",
		"data:image/svg+xml;base64,PHN2Zz4=",
		"data:text/html;base64,PGI+",
		"data:image/png;base64,not base64!",
		"data:image/png;base64," + strings.Repeat("A", MaxAvatar),
	}
	for _, s := range bad {
		if err := ValidateAvatar(s); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%.40q: %v, want invalid", s, err)
		}
	}
}
