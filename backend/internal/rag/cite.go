package rag

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var citeRE = regexp.MustCompile(`^\[\s*\d{1,3}(?:\s*,\s*\d{1,3})*\s*\]$`)
var numRE = regexp.MustCompile(`\d+`)

// maxMarker is the longest text held back while waiting for a closing bracket.
const maxMarker = 40

// CitationFilter removes citation numbers that were not supplied, even when a marker
// is split across stream tokens. "[1, 2]" becomes "[1][2]".
type CitationFilter struct {
	max  int
	held string
	used []int
}

func NewCitationFilter(sources int) *CitationFilter { return &CitationFilter{max: sources} }

// Push returns the text that is now safe to show.
func (f *CitationFilter) Push(tok string) string {
	var out strings.Builder
	for _, r := range tok {
		switch {
		case r == '[':
			out.WriteString(f.held)
			f.held = "["
		case f.held == "":
			out.WriteRune(r)
		case r == ']':
			out.WriteString(f.resolve(f.held + "]"))
			f.held = ""
		default:
			f.held += string(r)
			if len(f.held) > maxMarker {
				out.WriteString(f.held)
				f.held = ""
			}
		}
	}
	return out.String()
}

// Flush returns any text still held at the end of the stream.
func (f *CitationFilter) Flush() string {
	s := f.held
	f.held = ""
	return s
}

// Used lists the valid source numbers that were cited, in ascending order.
func (f *CitationFilter) Used() []int {
	slices.Sort(f.used)
	return f.used
}

func (f *CitationFilter) resolve(marker string) string {
	if !citeRE.MatchString(marker) {
		return marker
	}
	var out strings.Builder
	for _, s := range numRE.FindAllString(marker, -1) {
		n, _ := strconv.Atoi(s)
		if n < 1 || n > f.max {
			continue
		}
		if !slices.Contains(f.used, n) {
			f.used = append(f.used, n)
		}
		out.WriteString("[" + strconv.Itoa(n) + "]")
	}
	return out.String()
}
