package public

import (
	"crypto/sha256"
	"math"
	"math/bits"
)

// The built-in challenge (forge 45b-2b): while a form is under attack (its
// bucket for everyone runs low) each page it draws carries a difficulty,
// and the page's script finds a solution s for which
// sha256(<stamp> ":" <s>) starts with that many zero bits. The stamp is
// used once, so a solution is too. The difficulty rises as the bucket
// empties, from PowBase bits when the attack is first seen to PowMax when
// the bucket is dry; a submission whose solution holds goes through even
// when the bucket is dry, so people keep getting in while bots pay for
// every page.
const (
	PowBase = 12
	PowMax  = 18
	// attackShare is the share of the form's burst below which an attack
	// is seen.
	attackShare = 0.5
	// SolutionField carries the page's solution.
	SolutionField = "_pow"
)

// difficultyFor is the challenge's difficulty, in bits, while the form's
// bucket holds tokens of burst: 0 while no attack is seen.
func difficultyFor(tokens, burst float64) int {
	low := burst * attackShare
	if burst <= 0 || tokens >= low {
		return 0
	}
	f := math.Max(0, tokens/low)
	return PowBase + int(math.Round(float64(PowMax-PowBase)*(1-f)))
}

// Solves reports whether solution meets difficulty for stamp.
func Solves(stamp string, difficulty int, solution string) bool {
	if difficulty <= 0 {
		return true
	}
	if solution == "" || len(solution) > 32 {
		return false
	}
	sum := sha256.Sum256([]byte(stamp + ":" + solution))
	return zeroBits(sum[:]) >= difficulty
}

func zeroBits(b []byte) int {
	n := 0
	for _, x := range b {
		if x == 0 {
			n += 8
			continue
		}
		return n + bits.LeadingZeros8(x)
	}
	return n
}

// DifficultyFor is the challenge's difficulty, in bits, while a bucket
// holds tokens of burst (forge 68c-2: the join page shares it).
func DifficultyFor(tokens, burst float64) int { return difficultyFor(tokens, burst) }
