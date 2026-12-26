package rag

import (
	"strings"
	"unicode"
)

var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a an and are as at be been but by can could did do does for from had has have how i in
		is it its of on or our should so than that the their them there these they this to was we were what when where
		which who whom whose why will with would you your about after before into over not no any me tell
		का की के को से में है हैं था थे थी और या पर ने कि यह वह क्या कौन कब कहाँ कैसे क्यों`) {
		m[w] = true
	}
	return m
}()

// Keywords extracts search terms and joins them with OR for websearch_to_tsquery.
func Keywords(q string) string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}) {
		if stopWords[w] || seen[w] || len(out) >= 24 {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return strings.Join(out, " OR ")
}
