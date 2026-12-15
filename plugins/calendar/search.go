package calendar

import (
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

// matcher is the calendar's search: it finds a text holding the whole
// query, or each of its words at the start of, inside or (for longer words)
// a typo away from one of the text's words, so "wbsite" finds Website
// rebuild and "launch acme" finds Acme's launch.
type matcher struct {
	q     string
	words []string
}

// newMatcher is nil for no query (everything matches).
func newMatcher(q string) *matcher {
	q = fold(q)
	if q == "" {
		return nil
	}
	return &matcher{q: q, words: strings.Fields(q)}
}

func fold(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// any is whether the query finds any of the texts, or its words are found
// across them (a client's name and a piece of work's title).
func (m *matcher) any(texts ...string) bool {
	if m == nil {
		return true
	}
	var all []string
	for _, t := range texts {
		t = fold(t)
		if strings.Contains(t, m.q) {
			return true
		}
		all = append(all, strings.Fields(t)...)
	}
	for _, w := range m.words {
		found := false
		for _, a := range all {
			if near(w, a) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// near is whether a query word finds a text's word: inside it, or (from
// four letters) one typo from it or its start, two from seven.
func near(q, word string) bool {
	if strings.Contains(word, q) {
		return true
	}
	if len(q) < 4 {
		return false
	}
	allowed := 1
	if len(q) >= 7 {
		allowed = 2
	}
	rq, rw := []rune(q), []rune(word)
	if len(rw) > len(rq)+allowed {
		rw = rw[:len(rq)+allowed]
	}
	return distance(rq, rw) <= allowed || (len(rw) > len(rq) && distance(rq, rw[:len(rq)]) <= allowed)
}

// distance is the Levenshtein distance.
func distance(a, b []rune) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// closedOn is the day (in the install's zone) a record's timestamp falls
// on; the core hands times over as its own type, which writes ISO 8601.
func closedOn(v any, loc *time.Location) (string, bool) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" {
		return "", false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return "", false
	}
	return t.In(loc).Format(day), true
}
