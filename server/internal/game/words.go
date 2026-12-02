package game

import "math/rand/v2"

// words is a list of common English words. Every player in a round gets the
// same text, so it is generated once per round by the room.
var words = []string{
	"the", "be", "of", "and", "a", "to", "in", "he", "have", "it", "that", "for",
	"they", "with", "as", "not", "on", "she", "at", "by", "this", "we", "you",
	"do", "but", "from", "or", "which", "one", "would", "all", "will", "there",
	"say", "who", "make", "when", "can", "more", "if", "no", "man", "out",
	"other", "so", "what", "time", "up", "go", "about", "than", "into", "could",
	"state", "only", "new", "year", "some", "take", "come", "these", "know",
	"see", "use", "get", "like", "then", "first", "any", "work", "now", "may",
	"such", "give", "over", "think", "most", "even", "find", "day", "also",
	"after", "way", "many", "must", "look", "before", "great", "back",
	"through", "long", "where", "much", "should", "well", "people", "down",
	"own", "just", "because", "good", "each", "those", "feel", "seem", "how",
	"high", "too", "place", "little", "world", "very", "still", "nation",
	"hand", "old", "life", "tell", "write", "become", "here", "show", "house",
	"both", "between", "need", "mean", "call", "develop", "under", "last",
	"right", "move", "thing", "general", "school", "never", "same", "another",
	"begin", "while", "number", "part", "turn", "real", "leave", "might",
	"want", "point", "form", "off", "child", "few", "small", "since",
	"against", "ask", "late", "home", "interest", "large", "person", "end",
	"open", "public", "follow", "during", "present", "without", "again",
	"hold", "govern", "around", "possible", "head", "consider", "word",
	"program", "problem", "however", "lead", "system", "set", "order", "eye",
	"plan", "run", "keep", "face", "fact", "group", "play", "stand",
	"increase", "early", "course", "change", "help", "line",
}

// RandomText returns n random words joined by single spaces.
func RandomText(n int, rng *rand.Rand) []byte {
	out := make([]byte, 0, n*6)
	for i := 0; i < n; i++ {
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, words[rng.IntN(len(words))]...)
	}
	return out
}
