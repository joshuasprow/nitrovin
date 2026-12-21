package decoder

import (
	"fmt"
	"slices"
	"strings"

	"github.com/joshuasprow/nitrovin-data/pkg/artifact"
)

// patternIndex is every VinSchema's patterns as the core's two pattern
// passes read them. The pattern pass (C2, spvindecode_core.sql:75-105) tests
// each of a VinSchema's distinct keys once and keeps every row under it; the
// formula pass (C7, :150-174) tests every row whose key holds '#'. Rows are
// indices into the artifact's pattern table, which is ordered by
// (vinschemaid, id), so ascending rows are ascending Pattern.Id.
//
// The engine builds it whole at load, so its size is the data month's and
// no decode adds to it. Most keys recur across VinSchemas (2026_11: 545k
// key groups over 75k distinct keys), so each distinct key is compiled once
// and a group or formula row names it by index.
type patternIndex struct {
	matchers []keyMatcher // compileKey of each distinct key the pattern pass reads
	likes    []keyMatcher // compileLike of each distinct formula key
	// groups is every VinSchema's key groups in VinSchema order, then one
	// sentinel whose lo ends the last group's rows.
	groups  []keyGroup
	rows    []int32 // the groups' rows, each group's contiguous and ascending
	formula []formulaRow
	// groupsAt and formulaAt are, by VinSchema id s, where s's groups and
	// formula rows start: s's are groups[groupsAt[s]:groupsAt[s+1]] and
	// formula[formulaAt[s]:formulaAt[s+1]].
	groupsAt, formulaAt []int32
}

// keyGroup is one VinSchema's rows under one key: matchers[matcher], rows
// rows[lo:] up to the next group's lo.
type keyGroup struct{ matcher, lo int32 }

// formulaRow is one formula pattern row, matched by likes[like].
type formulaRow struct{ row, like int32 }

// excludedElement reports the elements both passes skip (`not P.ElementId
// in (26, 27, 29, 39)`): Make, Manufacturer Name, Model Year and Vehicle
// Type, which the procedure decodes from the WMI and the year instead.
func excludedElement(id int32) bool {
	return id == 26 || id == 27 || id == 29 || id == 39
}

// patternElements is, by element id, whether the pattern pass keeps an
// element's rows: not excluded, Decode not NULL, and not private, the
// procedure's default includePrivate = false (the API has no private
// switch).
func patternElements(a *artifact.Artifact) []bool {
	t := a.Table("element")
	ids := t.Int32s("id")
	decode := t.Strings("decode")
	private := t.Bools("isprivate")
	ok := make([]bool, slices.Max(ids)+1)
	for i, id := range ids {
		_, hasDecode := decode.At(i)
		isPrivate, _ := private.At(i)
		ok[id] = !excludedElement(id) && hasDecode && !isPrivate
	}
	return ok
}

// patternKeys numbers the pattern table's distinct keys in the order of
// their first rows: row r holds key key[r], and first[k] is key k's first
// row. Strings are interned, so equal arena references are equal keys. The
// two indexes read it while the engine is built and drop it.
type patternKeys struct {
	schemas int     // VinSchema ids are below it
	key     []int32 // by pattern row
	first   []int32 // by key
}

func numberPatternKeys(a *artifact.Artifact) patternKeys {
	t := a.Table("pattern")
	keys := t.Strings("keys")
	n := t.Rows()
	k := patternKeys{key: make([]int32, n)}
	if n > 0 {
		schemaIDs := t.Int32s("vinschemaid")
		mustNonNegativeSchemas(schemaIDs)
		k.schemas = int(schemaIDs[n-1]) + 1
	}
	// By arena reference, NULL last: 1 + the key's number, 0 before its
	// first row.
	number := make([]int32, a.Strings()+1)
	for r := range n {
		ref := int(keys.Ref(r))
		if keys.Ref(r) == artifact.NullRef {
			ref = len(number) - 1
		}
		if number[ref] == 0 {
			k.first = append(k.first, int32(r))
			number[ref] = int32(len(k.first))
		}
		k.key[r] = number[ref] - 1
	}
	return k
}

// mustNonNegativeSchemas panics unless the pattern table's VinSchema ids,
// sorted ascending, start at 0 or above. The indexes walk VinSchemas from 0
// up, so the rows of a negative id would be left out of them unnoticed.
func mustNonNegativeSchemas(schemaIDs []int32) {
	if len(schemaIDs) > 0 && schemaIDs[0] < 0 {
		panic(fmt.Sprintf("decoder: pattern row 0 has VinSchema id %d; the pattern indexes need ids of 0 or more", schemaIDs[0]))
	}
}

// newPatternIndex indexes the pattern rows of every VinSchema. elements is
// patternElements and keys numberPatternKeys of the same artifact. The
// VinSchema's TobeQCed, the WMI's availability and the year band are the
// caller's: they admit or skip a schema as a whole.
func newPatternIndex(a *artifact.Artifact, elements []bool, keys patternKeys) *patternIndex {
	t := a.Table("pattern")
	n := t.Rows()
	schemaIDs := t.Int32s("vinschemaid")
	text := t.Strings("keys")
	elementIDs := t.Int32s("elementid")
	kept := func(id int32) bool { return int(id) < len(elements) && elements[id] }
	formula := make([]bool, len(keys.first)) // by key: it holds '#'
	for k, r := range keys.first {
		key, _ := text.At(int(r))
		formula[k] = strings.IndexByte(key, '#') >= 0
	}

	// By key: 1 + the VinSchema whose group last took it, then that group.
	stamp, groupOf := make([]int32, len(keys.first)), make([]int32, len(keys.first))
	// By key: 1 + its index in matchers or likes, 0 before it is compiled.
	matcherOf, likeOf := make([]int32, len(keys.first)), make([]int32, len(keys.first))
	// Count first, so each slice is allocated once at its length.
	var groups, rows, formulaRows, matchers, likes int
	r := 0
	for s := range int32(keys.schemas) {
		for ; r < n && schemaIDs[r] == s; r++ {
			k, id := keys.key[r], elementIDs[r]
			if formula[k] && !excludedElement(id) {
				formulaRows++
				if likeOf[k] == 0 {
					likeOf[k] = -1
					likes++
				}
			}
			if kept(id) {
				rows++
				if stamp[k] != s+1 {
					stamp[k] = s + 1
					groups++
				}
				if matcherOf[k] == 0 {
					matcherOf[k] = -1
					matchers++
				}
			}
		}
	}
	clear(stamp)
	clear(matcherOf)
	clear(likeOf)
	x := &patternIndex{
		matchers:  make([]keyMatcher, 0, matchers),
		likes:     make([]keyMatcher, 0, likes),
		groups:    make([]keyGroup, 0, groups+1),
		rows:      make([]int32, rows),
		formula:   make([]formulaRow, 0, formulaRows),
		groupsAt:  make([]int32, keys.schemas+1),
		formulaAt: make([]int32, keys.schemas+1),
	}
	compile := func(of []int32, into *[]keyMatcher, k int32, c func(string) keyMatcher) int32 {
		if of[k] == 0 {
			key, _ := text.At(int(keys.first[k]))
			*into = append(*into, c(key))
			of[k] = int32(len(*into))
		}
		return of[k] - 1
	}
	var next []int32 // the next free row of each of a VinSchema's groups
	at := int32(0)   // where the VinSchema's rows start
	r = 0
	for s := range int32(keys.schemas) {
		x.groupsAt[s], x.formulaAt[s] = int32(len(x.groups)), int32(len(x.formula))
		lo, first := r, len(x.groups)
		for ; r < n && schemaIDs[r] == s; r++ {
			k, id := keys.key[r], elementIDs[r]
			if formula[k] && !excludedElement(id) {
				x.formula = append(x.formula, formulaRow{int32(r), compile(likeOf, &x.likes, k, compileLike)})
			}
			if !kept(id) {
				continue
			}
			if stamp[k] != s+1 {
				stamp[k], groupOf[k] = s+1, int32(len(x.groups))
				x.groups = append(x.groups, keyGroup{matcher: compile(matcherOf, &x.matchers, k, compileKey)})
			}
			x.groups[groupOf[k]].lo++ // the group's row count, until the layout below
		}
		// Lay the groups out one after another, then each row at its
		// group's next free place: ascending within each group.
		next = next[:0]
		for g := first; g < len(x.groups); g++ {
			count := x.groups[g].lo
			x.groups[g].lo = at
			next = append(next, at)
			at += count
		}
		for p := lo; p < r; p++ {
			if kept(elementIDs[p]) {
				g := groupOf[keys.key[p]] - int32(first)
				x.rows[next[g]] = int32(p)
				next[g]++
			}
		}
	}
	x.groupsAt[keys.schemas], x.formulaAt[keys.schemas] = int32(len(x.groups)), int32(len(x.formula))
	x.groups = append(x.groups, keyGroup{matcher: -1, lo: at})
	return x
}

// schemaGroups is VinSchema s's key groups and the group after them, whose
// lo ends the last one's rows.
func (x *patternIndex) schemaGroups(s int32) []keyGroup {
	if s < 0 || int(s) >= len(x.groupsAt)-1 {
		return nil
	}
	return x.groups[x.groupsAt[s] : x.groupsAt[s+1]+1]
}

// schemaFormula is VinSchema s's formula rows.
func (x *patternIndex) schemaFormula(s int32) []formulaRow {
	if s < 0 || int(s) >= len(x.formulaAt)-1 {
		return nil
	}
	return x.formula[x.formulaAt[s]:x.formulaAt[s+1]]
}

// patternHits appends to dst the rows the pattern pass keeps for varKeys in
// VinSchema s, ascending. err is the first key the oracle would reject (an
// invalid regular expression aborts spvindecode); dst then holds the hits
// so far.
func (x *patternIndex) patternHits(s int32, varKeys string, dst []int32) ([]int32, error) {
	start := len(dst)
	groups := x.schemaGroups(s)
	for i := 0; i+1 < len(groups); i++ {
		g := &groups[i]
		ok, err := x.matchers[g.matcher].match(varKeys)
		if err != nil {
			return dst, err
		}
		if ok {
			dst = append(dst, x.rows[g.lo:groups[i+1].lo]...)
		}
	}
	slices.Sort(dst[start:])
	return dst, nil
}

// formulaHits appends to dst the rows the formula pass keeps for varKeys in
// VinSchema s, ascending: `formulaKeys LIKE replace(p.Keys, '*', '_') ||
// '%'`, with none of the pattern pass's Decode or private filters. err is as
// patternHits'.
func (x *patternIndex) formulaHits(s int32, varKeys string, dst []int32) ([]int32, error) {
	formula := x.schemaFormula(s)
	if len(formula) == 0 {
		return dst, nil
	}
	fk := formulaKeys(varKeys)
	for i := range formula {
		ok, err := x.likes[formula[i].like].match(fk)
		if err != nil {
			return dst, err
		}
		if ok {
			dst = append(dst, formula[i].row)
		}
	}
	return dst, nil
}
