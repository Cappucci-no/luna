package native_test

import (
	"testing"

	"github.com/Cappucci-no/luna/rest/engine/internal/enginetest"
	"github.com/Cappucci-no/luna/rest/engine/native"
)

func TestContract(t *testing.T) {
	enginetest.Run(t, native.New)
}
