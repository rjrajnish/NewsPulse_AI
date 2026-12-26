// Package rag splits articles, retrieves evidence and answers questions with citations.
package rag

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Sizes are in characters, at roughly four per token.
const (
	chunkSize    = 400 * 4
	chunkOverlap = 60 * 4
)

// Split breaks text into overlapping chunks, preferring paragraph, then sentence, then word breaks.
func Split(text string) []string { return split(text, chunkSize, chunkOverlap) }

func split(text string, size, overlap int) []string {
	var chunks []string
	cur, fresh := "", false // fresh: cur holds more than the overlap carried from the last chunk.
	add := func(unit, sep string) {
		if fresh && runes(cur)+runes(sep)+runes(unit) > size {
			chunks = append(chunks, cur)
			cur, fresh = tail(cur, min(overlap, size-runes(unit)-1)), false
		}
		if cur != "" {
			cur += sep
		}
		cur += unit
		fresh = true
	}
	for _, para := range strings.Split(text, "\n\n") {
		para = strings.TrimSpace(para)
		if para == "" {
			continue
		}
		if runes(para) <= size-overlap {
			add(para, "\n\n")
			continue
		}
		sep := "\n\n"
		for _, s := range sentences(para) {
			if runes(s) <= size-overlap {
				add(s, sep)
				sep = " "
				continue
			}
			for _, w := range strings.Fields(s) {
				for r := []rune(w); len(r) > 0; { // A "word" can be a huge blob without spaces.
					n := min(len(r), size-overlap)
					add(string(r[:n]), sep)
					r, sep = r[n:], " "
				}
			}
		}
	}
	if fresh {
		chunks = append(chunks, cur)
	}
	return chunks
}

func runes(s string) int { return len([]rune(s)) }

// tail returns up to n trailing characters, starting at a word.
func tail(s string, n int) string {
	r := []rune(s)
	if n <= 0 {
		return ""
	}
	if len(r) <= n {
		return s
	}
	cut := string(r[len(r)-n:])
	if unicode.IsSpace(r[len(r)-n-1]) {
		return strings.TrimSpace(cut)
	}
	if i := strings.IndexFunc(cut, unicode.IsSpace); i >= 0 {
		return strings.TrimSpace(cut[i:])
	}
	return ""
}

func sentences(s string) []string {
	var out []string
	start := 0
	r := []rune(s)
	for i := 0; i+1 < len(r); i++ {
		if strings.ContainsRune(".!?।", r[i]) && unicode.IsSpace(r[i+1]) {
			out = append(out, strings.TrimSpace(string(r[start:i+1])))
			start = i + 1
		}
	}
	if last := strings.TrimSpace(string(r[start:])); last != "" {
		out = append(out, last)
	}
	return out
}

// EmbedText is what gets embedded for a chunk: the title and date give it context.
func EmbedText(title string, published time.Time, chunk string) string {
	return fmt.Sprintf("%s (%s)\n%s", title, published.Format(time.DateOnly), chunk)
}
