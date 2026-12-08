package filter

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/itchyny/gojq"
)

const completeBody = `{
  "data": [
    {"id": 1, "name": "a", "owner": {"email": "x@y.z", "age": 3}, "tags": ["t"], "note": null},
    {"id": 2, "name": "b", "status": "ok", "note": "later"}
  ],
  "meta": {"total": 2, "content-type": "json", "next": null},
  "count": 12345678901234567890
}`

func completeLabels(t *testing.T, before string, explicit bool) ([]string, Completion) {
	t.Helper()
	d, err := Parse([]byte(completeBody))
	if err != nil {
		t.Fatal(err)
	}
	c := Complete(context.Background(), d, before, explicit)
	var keys []string
	for _, it := range c.Items {
		if it.Kind == "key" {
			keys = append(keys, it.Label)
		}
	}
	return keys, c
}

func TestCompleteKeys(t *testing.T) {
	root := "count data meta"
	item := "id name note owner status tags"
	for _, tc := range []struct{ before, want string }{
		{".", root},
		{".me", "meta"},
		{".META", "meta"},
		{".meta.", "content-type next total"},
		{".meta.t", "total content-type next"}, // prefix first, then substring
		{".data[].", item},
		{".data[0].", "id name note owner tags"},
		{".data[0].owner.", "age email"},
		{".data[]?.owner?.", "age email"},
		{".data.", "[] [0] [].id [].name [].note [].owner [].status [].tags"},
		{".data.na", "[].name"},
		{".data[] | .", item},
		{".data[] | select(.", item},
		{".data[] | select(.id > 1 and .", item},
		{".data[] | select(.id > 1 and (.name | length) > 0) | .st", "status"},
		{".data | map(.", item},
		{".data | map(select(.owner.", "age email"},
		{".data | sort_by(.", item},
		{".data | sort_by(.id) | reverse | .[0].", "id name note status"},
		{".meta | with_entries(.", "key value"},
		{"any(.data[]; .", item},
		{".meta | .total as $t | .", "content-type next total"},
		{".meta as $m | $m.", "content-type next total"},
		{"(.data | first).", "id name note owner tags"},
		{".[\"meta\"].", "content-type next total"},
		{".\"meta\".", "content-type next total"},
		{".meta.total + .", root},
		{"if .meta | .total then .", root},
		{"if .a then .b else .c end | .", ""},
		{"if .count then .meta else .data end | .", "content-type next total"},
		{"{a: .", root},
		{"{a: .meta.total, b: .", root},
		{".data[] | {", ""}, // nothing typed
		{".data[] | {na", "name"},
		{".data[] | {id, o", "owner note"},
		{".data[] | {id, x: .ow", "owner"},
		{"[.data[] | .", item},
		{".meta |= .", "content-type next total"},
		{"\"total \\(.meta.", "content-type next total"},
		{"\"\\(.count)\" | .", ""},
		{"def f: .meta | .total; .", root},
		{"me", ".meta"},
		{".data[] | na", ".name"},
		// Nothing to offer.
		{"", ""}, {".data | ", ""}, {"..", ""}, {"1.", ""}, {".count > 1.", ""}, {"$", ""}, {"$x", ""},
		{"\".", ""}, {".nope.", ""}, {".count.", ""}, {"# .", ""}, {") .", ""},
	} {
		keys, _ := completeLabels(t, tc.before, false)
		if got := strings.Join(keys, " "); got != tc.want {
			t.Errorf("%q: keys = %q, want %q", tc.before, got, tc.want)
		}
	}
}

// Applying a suggestion gives a query that runs.
func TestCompletionsApply(t *testing.T) {
	d, _ := Parse([]byte(completeBody))
	for _, before := range []string{".", ".meta.", ".data.", ".data[].", "me", ".data[] | na", ".meta.con"} {
		_, c := completeLabels(t, before, false)
		for _, it := range c.Items {
			if it.Kind != "key" {
				continue
			}
			q := before[:len(before)-c.Replace] + it.Insert
			if _, err := Eval(context.Background(), d, q); err != nil {
				t.Errorf("%q + %q = %q: %v", before, it.Label, q, err)
			}
		}
	}
	for _, before := range []string{"[[1]] | .", "[[1]] | .[0]."} {
		_, c := completeLabels(t, before, false)
		if len(c.Items) < 2 {
			t.Fatalf("%q: %+v", before, c)
		}
		if _, err := Eval(context.Background(), d, before[:len(before)-c.Replace]+c.Items[0].Insert); err != nil {
			t.Errorf("%q: %v", before, err)
		}
	}
}

func TestCompleteFunctions(t *testing.T) {
	_, c := completeLabels(t, ".data | len", false)
	if len(c.Items) == 0 || c.Items[0].Insert != "length" || c.Replace != 3 || c.Typed != "len" {
		t.Errorf("len: %+v", c)
	}
	if _, c = completeLabels(t, ".data[] | sel", false); c.Items[0].Insert != "select()" || c.Items[0].Back != 1 {
		t.Errorf("sel: %+v", c.Items[0])
	}
	if _, c = completeLabels(t, ".data | sort", false); c.Items[0].Label != "sort" { // the exact word first
		t.Errorf("sort: %+v", c.Items[0])
	}
	if _, c = completeLabels(t, "[1] | @c", false); c.Items[0].Insert != "@csv" || c.Replace != 2 {
		t.Errorf("@c: %+v", c)
	}
	if keys, c := completeLabels(t, ".meta | ", true); len(keys) != 3 || len(c.Items) <= 3 || c.Items[0].Kind != "key" || c.Replace != 0 {
		t.Errorf("explicit: %v", keys)
	}
}

func TestFunctionsExist(t *testing.T) {
	q, _ := gojq.Parse("[builtins]| .[0]")
	code, err := gojq.Compile(q)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := code.Run(nil).Next()
	have, ok := v.([]any)
	if !ok {
		t.Fatalf("builtins = %v", v)
	}
	seen := map[string]bool{}
	for _, f := range Functions {
		if seen[f.Name] {
			t.Errorf("%s listed twice", f.Name)
		}
		seen[f.Name] = true
		if strings.HasPrefix(f.Name, "@") {
			q, err := gojq.Parse(f.Name)
			if err == nil {
				_, err = gojq.Compile(q)
			}
			if err != nil {
				t.Errorf("%s: %v", f.Name, err)
			}
			continue
		}
		if !slices.Contains(have, any(fmt.Sprintf("%s/%d", f.Name, f.arity()))) {
			t.Errorf("gojq has no %s/%d", f.Name, f.arity())
		}
	}
}

func TestDescribe(t *testing.T) {
	_, c := completeLabels(t, ".data[].", false)
	got := map[string]string{}
	for _, it := range c.Items {
		got[it.Label] = it.Detail
	}
	if got["id"] != "1" || got["name"] != `"a"` || got["owner"] != "{} 2 keys" || got["tags"] != "1 item" || got["note"] != `"later"` {
		t.Errorf("details = %v", got)
	}
}

// Any prefix of any query must be safe.
func FuzzComplete(f *testing.F) {
	for _, q := range []string{`.data[] | select(.a == "x\(.b)") | {a, b: .c}`, `if . then . else . end`, `])}\(;;`, `"\`, `é.ü`} {
		f.Add(q)
	}
	d, _ := Parse([]byte(completeBody))
	f.Fuzz(func(t *testing.T, q string) {
		for i := 0; i <= len(q) && i < 200; i++ {
			Complete(context.Background(), d, q[:i], i%2 == 0)
		}
	})
}
