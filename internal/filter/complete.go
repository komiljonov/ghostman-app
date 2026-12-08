package filter

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/itchyny/gojq"
)

// Completion for the filter bar: Complete looks at the query up to the cursor and
// suggests jq functions / keywords and the keys the response really has at that
// spot. What "." means at the cursor is worked out from the text (pipes, the
// argument of select / map / sort_by / with_entries …, object construction), then
// that context is run on the document and the keys of its first outputs are
// collected. A context that does not compile (half-typed, unknown) gives no keys.

const (
	completeTimeout = 300 * time.Millisecond
	completeSample  = 200 // outputs (and array items) looked at for keys
	completeMax     = 100 // suggestions sent to the UI
)

// Suggestion is one completion. Replacing the typed part with Insert and moving
// the cursor Back characters left applies it.
type Suggestion struct {
	Label  string `json:"label"`
	Insert string `json:"insert"`
	Back   int    `json:"back"`
	Kind   string `json:"kind"` // key | function | keyword
	Detail string `json:"detail"`
}

// Completion: Replace is how many characters (UTF-16, as the browser counts) left
// of the cursor the suggestions replace; Typed is the word being completed.
type Completion struct {
	Items   []Suggestion `json:"items"`
	Replace int          `json:"replace"`
	Typed   string       `json:"typed"`
}

// Complete suggests what can follow before (the query left of the cursor).
// explicit (Ctrl+Space) also answers where nothing was typed yet.
func Complete(ctx context.Context, doc *Doc, before string, explicit bool) Completion {
	s := scan(before)
	none := Completion{Items: []Suggestion{}}
	if s.inString {
		return none
	}
	start := len(before)
	for start > 0 && isIdent(before[start-1]) {
		start--
	}
	typed := before[start:]
	if typed != "" && typed[0] >= '0' && typed[0] <= '9' {
		return none
	}
	prev := byte(0)
	if start > 0 {
		prev = before[start-1]
	}
	switch {
	case prev == '$' || strings.HasSuffix(before[:start], ".."):
		return none
	case prev == '.':
		if !s.fieldDot {
			return none // a number such as 1.
		}
		return keyCompletion(ctx, doc, s, before, start, typed)
	case prev == '@':
		typed, start = "@"+typed, start-1
	case typed == "" && !explicit:
		return none
	}

	var items []Suggestion
	if s.objectKey { // {id, na| — the keys of "."
		for _, k := range keysOf(sample(ctx, doc, s.context+".")) {
			items = append(items, Suggestion{Label: k.name, Insert: quoteKey(k.name), Kind: "key", Detail: k.detail})
		}
		return finish(items, typed, typed)
	}
	for _, f := range Functions {
		items = append(items, f.suggestion())
	}
	for _, k := range keywords {
		items = append(items, Suggestion{Label: k, Insert: k, Kind: "keyword"})
	}
	out := finish(items, typed, typed)
	if !strings.HasPrefix(typed, "@") && !s.afterTerm { // "dat" → .data
		var keys []Suggestion
		for _, k := range keysOf(sample(ctx, doc, s.context+".")) {
			keys = append(keys, Suggestion{Label: "." + k.name, Insert: "." + quoteKey(k.name), Kind: "key", Detail: k.detail})
		}
		found := finish(keys, typed, typed).Items
		if typed == "" {
			out.Items = append(found, out.Items...)
		} else {
			out.Items = append(out.Items, found...)
		}
		out.Items = out.Items[:min(len(out.Items), completeMax)]
	}
	return out
}

// keyCompletion: after "<term>." — the keys of the term's value. For an array the
// suggestions replace the dot: .data.| → .data[], .data[0], .data[].name.
func keyCompletion(ctx context.Context, doc *Doc, s scanned, before string, start int, typed string) Completion {
	term := before[s.termStart : start-1]
	root := strings.TrimSpace(term) == ""
	if root {
		term = "."
	}
	outs := sample(ctx, doc, s.context+term)
	var items []Suggestion
	for _, k := range keysOf(outs) {
		items = append(items, Suggestion{Label: k.name, Insert: "." + quoteKey(k.name), Kind: "key", Detail: k.detail})
	}
	var elems []any
	arrays := 0
	for _, v := range outs {
		if a, ok := v.([]any); ok {
			arrays++
			elems = append(elems, a[:min(len(a), completeSample)]...)
		}
		if len(elems) >= completeSample {
			break
		}
	}
	if arrays > 0 {
		dot := ""
		if root {
			dot = "."
		}
		items = append(items,
			Suggestion{Label: "[]", Insert: dot + "[]", Kind: "key", Detail: "every item"},
			Suggestion{Label: "[0]", Insert: dot + "[0]", Kind: "key", Detail: "first item"})
		for _, k := range keysOf(elems) {
			items = append(items, Suggestion{Label: "[]." + k.name, Insert: dot + "[]." + quoteKey(k.name), Kind: "key", Detail: k.detail})
		}
	}
	return finish(items, typed, "."+typed)
}

// finish keeps what matches typed: exact, then prefix, then substring (case-
// insensitive; inside a group the given order stays).
func finish(items []Suggestion, typed, replaced string) Completion {
	want := strings.ToLower(typed)
	rank := func(label string) int {
		l := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(label, "[]"), "."))
		switch {
		case want == "":
			return 1
		case label == typed:
			return 0
		case strings.HasPrefix(l, want):
			return 1
		case strings.Contains(l, want):
			return 2
		}
		return 3
	}
	out := []Suggestion{}
	for r := 0; r < 3; r++ {
		for _, it := range items {
			if rank(it.Label) == r && len(out) < completeMax {
				out = append(out, it)
			}
		}
	}
	return Completion{Items: out, Typed: typed, Replace: len(utf16.Encode([]rune(replaced)))}
}

// sample runs a context expression and returns its first outputs; any error
// (also half-way) just ends it.
func sample(ctx context.Context, doc *Doc, expr string) []any {
	if doc == nil {
		return nil
	}
	q, err := gojq.Parse(expr)
	if err != nil {
		return nil
	}
	code, err := gojq.Compile(q)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, completeTimeout)
	defer cancel()
	var outs []any
	for iter := code.RunWithContext(ctx, doc.value); len(outs) < completeSample; {
		v, ok := iter.Next()
		if !ok {
			break
		}
		if _, bad := v.(error); bad {
			break
		}
		outs = append(outs, v)
	}
	return outs
}

type keyInfo struct{ name, detail string }

// keysOf: the keys of every object in vals, sorted, described by a value (the
// first non-null one).
func keysOf(vals []any) []keyInfo {
	seen := map[string]any{}
	for _, v := range vals {
		m, ok := v.(map[string]any)
		if !ok {
			continue
		}
		for k, x := range m {
			if old, ok := seen[k]; !ok || old == nil {
				seen[k] = x
			}
		}
	}
	out := make([]keyInfo, 0, len(seen))
	for k := range seen {
		out = append(out, keyInfo{name: k})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	for i := range out {
		out[i].detail = describe(seen[out[i].name])
	}
	return out
}

func describe(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case []any:
		return plural(len(x), "item")
	case map[string]any:
		return "{} " + plural(len(x), "key")
	case string:
		r := []rune(x[:min(len(x), 200)])
		if len(r) > 24 || len(x) > 200 {
			return strconv.Quote(string(r[:min(len(r), 24)])) + "…"
		}
		return strconv.Quote(x)
	case json.Number:
		return x.String()
	case bool, int, float64, *big.Int:
		return fmt.Sprint(x)
	}
	return ""
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// quoteKey: how a key is written after a dot or in {…}: bare, or quoted when it
// is not an identifier ("content-type").
func quoteKey(k string) string {
	ok := k != "" && (k[0] < '0' || k[0] > '9')
	for i := 0; ok && i < len(k); i++ {
		ok = isIdent(k[i])
	}
	if ok {
		return k
	}
	b, _ := gojq.Marshal(k)
	return string(b)
}

func isIdent(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ---- The scanner: what surrounds the cursor ----

type scanned struct {
	inString  bool
	context   string // jq text ending in "| " (or ""): context + "." is "." at the cursor
	termStart int    // where the postfix term the cursor continues begins
	fieldDot  bool   // the last "." starts or continues a term (not part of a number)
	afterTerm bool   // the word at the cursor follows a complete term (only an operator fits)
	objectKey bool   // the cursor is at a key of {…}
}

// frame is one open bracket (or if … end, or the whole query).
type frame struct {
	kind     byte   // 0 the query, ( [ { , i = if, s = \( inside a string
	fn       string // ( of a call: the function
	outer    string // the context outside
	base     string // the context at the start of the current argument
	argStart int
	context  string

	termStart int
	termEnd   bool   // the last token ended a term
	ident     string // the last token, when it is a function name
	atKey     bool   // {: a key comes next
}

// Functions that run their argument on something else than their own ".".
var argContext = map[string]string{
	"map": ".[]?", "map_values": ".[]?", "sort_by": ".[]?", "group_by": ".[]?", "unique_by": ".[]?",
	"min_by": ".[]?", "max_by": ".[]?", "any": ".[]?", "all": ".[]?", "INDEX": ".[]?", "with_entries": "to_entries[]",
}

var keywords = []string{"if", "then", "elif", "else", "end", "and", "or", "as", "reduce", "foreach", "try", "catch", "def"}

func isKeyword(w string) bool {
	for _, k := range keywords {
		if k == w {
			return true
		}
	}
	return w == "label" || w == "import" || w == "include"
}

func scan(q string) scanned {
	stack := []*frame{{}}
	top := func() *frame { return stack[len(stack)-1] }
	push := func(kind byte, fn string, at int) {
		c := top().context
		f := &frame{kind: kind, fn: fn, outer: c, base: c, argStart: at, context: c, termStart: at, atKey: kind == '{'}
		if via := argContext[fn]; via != "" {
			f.base += via + " | "
			f.context = f.base
		}
		stack = append(stack, f)
	}
	// begin notes a token that starts a term unless it continues one.
	begin := func(i int, continues bool) {
		f := top()
		if !continues || !f.termEnd {
			f.termStart = i
		}
		f.ident = ""
	}
	reset := func(f *frame, at int) { f.argStart, f.context, f.termEnd, f.ident = at, f.base, false, "" }

	inString, fieldDot, wordAfterTerm := false, false, false
	i := 0
	for i < len(q) {
		f := top()
		c := q[i]
		if inString {
			switch {
			case c == '\\' && i+1 < len(q) && q[i+1] == '(':
				inString = false
				push('s', "", i+2)
				i += 2
			case c == '\\':
				i += 2
			case c == '"':
				inString = false
				f.termEnd = true
				i++
			default:
				i++
			}
			continue
		}
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < len(q) && q[i] != '\n' {
				i++
			}
			inString = i == len(q) // a comment: nothing to suggest
		case c == '"':
			if i == 0 || q[i-1] != '.' {
				begin(i, false)
			}
			inString = true
			i++
		case c == '.':
			switch {
			case strings.HasPrefix(q[i:], ".."):
				begin(i, false)
				f.termEnd = true
				i += 2
			case !f.termEnd && i+1 < len(q) && q[i+1] >= '0' && q[i+1] <= '9':
				begin(i, false)
				i = skipNumber(q, i)
				f.termEnd, fieldDot = true, false
			default:
				begin(i, true)
				fieldDot = true
				i++
				for i < len(q) && isIdent(q[i]) {
					i++
				}
				f.termEnd = true
			}
		case c >= '0' && c <= '9':
			begin(i, false)
			i = skipNumber(q, i)
			f.termEnd, fieldDot = true, false
		case isIdent(c) || c == '$' || c == '@':
			j := i + 1
			for j < len(q) && isIdent(q[j]) {
				j++
			}
			word := q[i:j]
			wordAfterTerm = f.termEnd
			switch {
			case j == len(q): // the word being typed
				f.termStart = i
				f.ident = ""
			case word == "if":
				begin(i, false)
				push('i', "", j)
			case word == "then" || word == "elif" || word == "else":
				if f.kind == 'i' {
					reset(f, j)
				}
			case word == "end":
				if f.kind == 'i' {
					stack = stack[:len(stack)-1]
					top().termEnd = true
				}
			case isKeyword(word):
				f.termEnd, f.ident = false, ""
			default:
				begin(i, false)
				f.termEnd, f.ident = true, word
			}
			i = j
		case c == '(':
			fn := f.ident
			if fn == "" {
				begin(i, false)
			}
			i++
			push('(', fn, i)
		case c == '[':
			begin(i, true)
			i++
			push('[', "", i)
		case c == '{':
			begin(i, false)
			i++
			push('{', "", i)
		case c == ')' || c == ']' || c == '}':
			for len(stack) > 1 {
				kind := top().kind
				stack = stack[:len(stack)-1]
				if kind != 'i' {
					inString = kind == 's'
					break
				}
			}
			top().termEnd, top().ident = true, ""
			i++
		case c == '?':
			i++ // .a? continues the term
		case c == '|':
			f.context = f.base + q[f.argStart:i] + " | "
			f.termEnd, f.ident = false, ""
			i++
			if i < len(q) && q[i] == '=' { // .a |= f: "." in f is the value at .a
				i++
			}
		case c == ';':
			i++
			switch {
			case f.kind == 0 || f.kind == 'i': // def f: …;  — the definition stays in front
				f.context = f.base + q[f.argStart:i] + " "
				f.termEnd, f.ident = false, ""
			case f.fn == "any" || f.fn == "all": // any(generator; condition)
				f.base = f.outer + "(" + q[f.argStart:i-1] + ") | "
				reset(f, i)
			default:
				f.base = f.outer
				reset(f, i)
			}
		case f.kind == '{' && (c == ',' || c == ':'):
			i++
			reset(f, i)
			f.atKey = c == ','
		default: // operators
			f.termEnd, f.ident = false, ""
			i++
		}
	}
	f := top()
	return scanned{
		inString: inString, context: f.context, termStart: f.termStart, fieldDot: fieldDot,
		afterTerm: wordAfterTerm && len(q) > 0 && isIdent(q[len(q)-1]), objectKey: f.kind == '{' && f.atKey,
	}
}

func skipNumber(q string, i int) int {
	for i < len(q) && (q[i] >= '0' && q[i] <= '9' || q[i] == '.') {
		i++
	}
	return i
}
