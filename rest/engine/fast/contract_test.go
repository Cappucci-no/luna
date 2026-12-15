package fast

import (
	"testing"

	"github.com/Cappucci-no/luna/rest/engine/internal/enginetest"
)

func TestContract(t *testing.T) {
	enginetest.Run(t, New)
}
