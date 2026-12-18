package preset

import (
	"context"
	"math/rand/v2"
)

// Lottery represents the probability of winning a draw, expressed as wins out
// of outOf chances. When wins is zero or negative, or outOf is zero or
// negative, draws never win. When wins is greater than or equal to outOf and
// outOf is positive, draws always win.
type Lottery struct {
	wins, outOf int
}

// Odds returns a [Lottery] that wins wins times out of outOf draws.
func Odds(wins, outOf int) Lottery {
	return Lottery{wins: wins, outOf: outOf}
}

// Draw reports whether this draw wins.
func (l Lottery) Draw(_ context.Context) bool {
	return l.outOf > 0 && rand.IntN(l.outOf) < l.wins
}
