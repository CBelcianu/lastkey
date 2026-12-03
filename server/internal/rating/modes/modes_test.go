package modes

import (
	"testing"

	"github.com/CBelcianu/lastkey/server/internal/rating"
)

func TestRoyaleIsRegistered(t *testing.T) {
	m, ok := rating.Lookup("royale")
	if !ok {
		t.Fatal("royale is not registered")
	}
	if v, provisional := m.Model.Display(m.Model.Initial(), 0); v != 1500 || !provisional {
		t.Fatalf("a new royale player shows %d (provisional %v), want 1500?", v, provisional)
	}
}
