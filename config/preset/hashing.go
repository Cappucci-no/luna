package preset

import (
	"fmt"
	"strconv"

	"github.com/Cappucci-no/luna/config"
)

const (
	minHashRounds = 4
	maxHashRounds = 31
)

// Hashing holds the password hashing configuration.
type Hashing struct {
	// Rounds is the bcrypt cost factor, read from BCRYPT_ROUNDS, between
	// 4 and 31. Each increment doubles the time
	// required to compute a hash.
	Rounds int
}

func hashingFromEnv(env *config.Env) Hashing {
	return Hashing{Rounds: env.Value("BCRYPT_ROUNDS", 12, parseRounds)}
}

func parseRounds(value string) (int, error) {
	rounds, err := strconv.Atoi(value)
	if err != nil || rounds < minHashRounds || rounds > maxHashRounds {
		return 0, fmt.Errorf("isn't a whole number from %d to %d", minHashRounds, maxHashRounds)
	}

	return rounds, nil
}
