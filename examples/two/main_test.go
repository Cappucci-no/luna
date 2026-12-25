package two

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEmptyMain(t *testing.T) {
	assert.NotPanics(t, main)
}
