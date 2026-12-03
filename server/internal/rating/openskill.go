package rating

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// OpenSkill is the Weng-Lin Bayesian rating model with the Plackett-Luce
// likelihood (Weng and Lin 2011, algorithm 4), for free-for-all games of
// individual players with a full finishing order. It matches the reference
// Python package openskill 6.2 with its default settings; the tests pin it
// to values that package produced.
//
// Each player has a skill estimate Mu and an uncertainty Sigma. A game moves
// Mu by how surprising each finish was, and shrinks Sigma.
type OpenSkill struct {
	Mu    float64 // a new player's skill
	Sigma float64 // a new player's uncertainty
	Beta  float64 // performance noise in a single game
	Kappa float64 // floor that keeps Sigma positive
	Tau   float64 // added to Sigma before each game, so it never settles at 0

	// What players see: Base + Scale*(mu - Mu), provisional until sigma
	// drops below ProvisionalSigma or after ProvisionalGames games,
	// whichever comes first. Changing these never changes stored states.
	DisplayBase      float64
	DisplayScale     float64
	ProvisionalSigma float64
	ProvisionalGames int
}

// DefaultOpenSkill returns the model parameters of the reference package,
// with a display of 1500 for a new player and 60 points per unit of mu.
func DefaultOpenSkill() *OpenSkill {
	return &OpenSkill{
		Mu:               25,
		Sigma:            25.0 / 3,
		Beta:             25.0 / 6,
		Kappa:            0.0001,
		Tau:              25.0 / 300,
		DisplayBase:      1500,
		DisplayScale:     60,
		ProvisionalSigma: 3,
		ProvisionalGames: 10,
	}
}

type openSkillState struct {
	Mu    float64 `json:"mu"`
	Sigma float64 `json:"sigma"`
}

func (m *OpenSkill) Initial() State { return m.encode(openSkillState{m.Mu, m.Sigma}) }

func (m *OpenSkill) Update(standings []Standing) ([]State, error) {
	n := len(standings)
	mu := make([]float64, n)
	sigma2 := make([]float64, n) // variance, after the Tau correction
	for i, s := range standings {
		st, err := m.decode(s.State)
		if err != nil {
			return nil, fmt.Errorf("player %d: %w", i, err)
		}
		mu[i] = st.Mu
		sigma2[i] = st.Sigma*st.Sigma + m.Tau*m.Tau
	}

	// c is the overall spread of the game: every player's uncertainty plus
	// the per-game noise.
	var c2 float64
	for i := range n {
		c2 += sigma2[i] + m.Beta*m.Beta
	}
	c := math.Sqrt(c2)

	// strength[i] = exp(mu_i / c), shifted by the strongest player so the
	// exponent can't overflow. Only ratios of strengths are used, so the
	// shift cancels out.
	maxMu := math.Inf(-1)
	for _, v := range mu {
		maxMu = max(maxMu, v)
	}
	strength := make([]float64, n)
	for i := range n {
		strength[i] = math.Exp((mu[i] - maxMu) / c)
	}

	// For each player q: sumQ is the total strength of everyone who
	// finished level with or behind q (the field q had to beat), and tied
	// counts the players who finished level with q.
	sumQ := make([]float64, n)
	tied := make([]float64, n)
	for q := range n {
		for i := range n {
			if standings[i].Rank >= standings[q].Rank {
				sumQ[q] += strength[i]
			}
			if standings[i].Rank == standings[q].Rank {
				tied[q]++
			}
		}
	}

	out := make([]State, n)
	for i := range n {
		// omega moves mu (actual against expected finishes); delta shrinks
		// sigma (how much the game told us about player i).
		var omega, delta float64
		for q := range n {
			if standings[q].Rank > standings[i].Rank {
				continue // q finished behind i: i didn't have to beat that field
			}
			p := strength[i] / sumQ[q] // chance i wins among q's field
			delta += p * (1 - p) / tied[q]
			if q == i {
				omega += (1 - p) / tied[q]
			} else {
				omega -= p / tied[q]
			}
		}
		omega *= sigma2[i] / c
		delta *= sigma2[i] / (c * c)
		delta *= math.Sqrt(sigma2[i]) / c // gamma, the reference default

		// For one-player teams the team variance is the player's own, so
		// the reference's sigma_j^2 / sigma_team^2 factor is 1.
		newMu := mu[i] + omega
		newSigma := math.Sqrt(sigma2[i]) * math.Sqrt(max(1-delta, m.Kappa))
		out[i] = m.encode(openSkillState{newMu, newSigma})
	}
	return out, nil
}

// Score is mu - 3*sigma: a skill the player is very likely to be above.
func (m *OpenSkill) Score(s State) float64 {
	st := m.read(s)
	return st.Mu - 3*st.Sigma
}

func (m *OpenSkill) Display(s State, games int) (int, bool) {
	st := m.read(s)
	value := int(math.Round(m.DisplayBase + m.DisplayScale*(st.Mu-m.Mu)))
	provisional := st.Sigma >= m.ProvisionalSigma && games < m.ProvisionalGames
	return value, provisional
}

var errBadState = errors.New("openskill: invalid state")

func (m *OpenSkill) decode(s State) (openSkillState, error) {
	var st openSkillState
	if err := json.Unmarshal(s, &st); err != nil {
		return st, fmt.Errorf("%w: %v", errBadState, err)
	}
	if !finite(st.Mu) || !finite(st.Sigma) || st.Sigma <= 0 {
		return st, fmt.Errorf("%w: mu=%v sigma=%v", errBadState, st.Mu, st.Sigma)
	}
	return st, nil
}

// read decodes a state that Initial or Update produced. Score and Display
// only receive those, so a bad state can't happen; if one ever did, it reads
// as a new player rather than failing.
func (m *OpenSkill) read(s State) openSkillState {
	st, err := m.decode(s)
	if err != nil {
		return openSkillState{m.Mu, m.Sigma}
	}
	return st
}

func (m *OpenSkill) encode(st openSkillState) State {
	b, _ := json.Marshal(st) // two finite floats always encode
	return State(b)
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }
