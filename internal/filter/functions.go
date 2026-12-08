package filter

import "strings"

// Function is one suggested jq function. TestFunctionsExist checks every entry
// against gojq's own list, so nothing is suggested that the engine lacks.
type Function struct {
	Name    string
	Args    string // "" = none; shown as name(args)
	Summary string
}

// suggestion: a function with arguments inserts "name()" with the cursor inside.
func (f Function) suggestion() Suggestion {
	s := Suggestion{Label: f.Name, Insert: f.Name, Kind: "function", Detail: f.Summary}
	if f.Args != "" {
		s.Insert, s.Back = f.Name+"()", 1
	}
	return s
}

func (f Function) arity() int {
	if f.Args == "" {
		return 0
	}
	return strings.Count(f.Args, ";") + 1
}

// Functions, the everyday ones first (that is the order suggested).
var Functions = []Function{
	{"select", "condition", "keep what matches"},
	{"map", "f", "apply to every item"},
	{"length", "", "number of items, keys or characters"},
	{"keys", "", "the keys, sorted"},
	{"sort_by", "f", "sort by a field"},
	{"group_by", "f", "group by a field"},
	{"unique_by", "f", "one item per value"},
	{"min_by", "f", "item with the smallest value"},
	{"max_by", "f", "item with the largest value"},
	{"map_values", "f", "apply to every value"},
	{"with_entries", "f", "change .key / .value pairs"},
	{"to_entries", "", "object → [{key, value}]"},
	{"from_entries", "", "[{key, value}] → object"},
	{"sort", "", "sort an array"},
	{"unique", "", "remove duplicates"},
	{"reverse", "", "reverse an array"},
	{"first", "", "first item"},
	{"last", "", "last item"},
	{"nth", "n", "item number n"},
	{"limit", "n; f", "only the first n results"},
	{"add", "", "sum, or join together"},
	{"min", "", "smallest item"},
	{"max", "", "largest item"},
	{"any", "condition", "true if any item matches"},
	{"all", "condition", "true if every item matches"},
	{"flatten", "", "nested arrays → one array"},
	{"range", "n", "numbers from 0 to n-1"},
	{"has", "key", "does the key exist"},
	{"contains", "value", "does it contain the value"},
	{"inside", "value", "is it contained in the value"},
	{"index", "text", "position of the text or item"},
	{"indices", "value", "every position of the value"},
	{"not", "", "true ↔ false"},
	{"empty", "", "no result"},
	{"error", "", "fail with the input as the message"},
	{"type", "", "\"object\", \"array\", \"string\" …"},
	{"values", "", "drop null"},
	{"nulls", "", "only null"},
	{"strings", "", "only strings"},
	{"numbers", "", "only numbers"},
	{"booleans", "", "only true / false"},
	{"arrays", "", "only arrays"},
	{"objects", "", "only objects"},
	{"scalars", "", "only non-arrays, non-objects"},
	{"del", "path", "remove a field"},
	{"path", "f", "path of a field"},
	{"paths", "", "every path"},
	{"getpath", "path", "value at a path"},
	{"recurse", "", "every nested value"},
	{"walk", "f", "apply to every nested value"},
	{"transpose", "", "rows ↔ columns"},
	{"combinations", "", "every combination"},
	{"tostring", "", "convert to text"},
	{"tonumber", "", "convert to a number"},
	{"tojson", "", "value → JSON text"},
	{"fromjson", "", "JSON text → value"},
	{"split", "separator", "text → array"},
	{"join", "separator", "array → text"},
	{"test", "regex", "does the text match"},
	{"match", "regex", "regex matches"},
	{"capture", "regex", "named regex groups"},
	{"sub", "regex; text", "replace the first match"},
	{"gsub", "regex; text", "replace every match"},
	{"startswith", "text", "does the text start with"},
	{"endswith", "text", "does the text end with"},
	{"ltrimstr", "text", "remove from the start"},
	{"rtrimstr", "text", "remove from the end"},
	{"ascii_downcase", "", "lower case"},
	{"ascii_upcase", "", "UPPER CASE"},
	{"explode", "", "text → character codes"},
	{"implode", "", "character codes → text"},
	{"floor", "", "round down"},
	{"ceil", "", "round up"},
	{"round", "", "round"},
	{"sqrt", "", "square root"},
	{"pow", "x; y", "x to the power y"},
	{"now", "", "current time (unix seconds)"},
	{"todate", "", "unix seconds → ISO date"},
	{"fromdate", "", "ISO date → unix seconds"},
	{"strftime", "format", "time → formatted text"},
	{"@csv", "", "array → CSV line"},
	{"@tsv", "", "array → TSV line"},
	{"@json", "", "as JSON text"},
	{"@text", "", "as text"},
	{"@base64", "", "encode Base64"},
	{"@base64d", "", "decode Base64"},
	{"@uri", "", "URL-encode"},
	{"@html", "", "HTML-escape"},
	{"@sh", "", "quote for a shell"},
}
