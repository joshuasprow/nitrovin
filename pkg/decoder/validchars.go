package decoder

import (
	"fmt"
	"slices"
	"strings"

	"github.com/joshuasprow/nitrovin-data/pkg/artifact"
)

// validChars is the VIN characters fValidCharsInRegEx tests a bracket
// against, the 33 a VIN may hold.
const validChars = "ABCDEFGHJKLMNPRSTUVWXYZ0123456789"

// validCharsInKey ports fValidCharsInKey (fvalidcharsinkey.sql) in its
// strict mode, the only one it runs: one set per key position, sets[i] for
// the key's (i+1)th token. '#' is the ten digits, '*' is nothing, a bracket
// expression is validCharsInRegex of it, and any other character is itself,
// '|' included; the callers drop or skip what they do not read. A '[' with
// no ']' ends the key: its characters are dropped and it takes no position.
//
// The error is the one Postgres raises evaluating a bracket, which aborts the
// decode, or errKeyUnsupported for a key the port declines: a non-ASCII
// byte, or a set holding '&', which sanitize's '&' for a non-ASCII rune
// would satisfy where Postgres's rune does not (see keyMatcher). None is in
// the 2026_10 dump, whose alphabet is #*-[]_|0-9A-Z.
func validCharsInKey(keys string) ([]byteSet, error) {
	sets, err := appendValidCharsInKey(make([]byteSet, 0, len(keys)), keys)
	if err != nil {
		return nil, err
	}
	return sets, nil
}

// appendValidCharsInKey appends validCharsInKey(keys) to sets; on an error
// it returns sets as they were.
func appendValidCharsInKey(sets []byteSet, keys string) ([]byteSet, error) {
	start := len(sets)
	if !isASCII(keys) {
		return sets, errKeyUnsupported
	}
	open := -1 // the index of an unclosed '['
	for i := range len(keys) {
		c := keys[i]
		switch {
		case open < 0 && c == '[':
			open = i
		case open < 0:
			var s byteSet
			switch c {
			case '#':
				for d := byte('0'); d <= '9'; d++ {
					s.add(d)
				}
			case '*':
			default:
				s.add(c)
			}
			sets = append(sets, s)
		case c == ']':
			s, err := validCharsInRegex(keys[open : i+1])
			if err != nil {
				return sets[:start], err
			}
			s.remove('*')
			s.remove('|')
			sets = append(sets, s)
			open = -1
		}
	}
	for i := start; i < len(sets); i++ {
		if sets[i].has('&') {
			return sets[:start], errKeyUnsupported
		}
	}
	return sets, nil
}

// validCharsInRegex ports fValidCharsInRegEx (fvalidcharsinregex.sql) on
// one bracket expression of a key, '[' to the first ']'. Upper-cased, one
// without '-' or '^' is the list of its characters; any other is the
// regular expression '^' || str || '$', and the result is the validChars it
// matches. That expression is the key's own bracket, with none of
// sqlwild_to_regex's escaping or its "1-A" rewrite, so [1-A-JT], which the
// pattern pass reads as [1A-JT], is an invalid range here, and a leading '^'
// negates.
func validCharsInRegex(str string) (byteSet, error) {
	str = strings.ToUpper(str)
	var out byteSet
	if !strings.ContainsAny(str, "-^") {
		for i := range len(str) {
			if c := str[i]; c != '[' && c != ']' {
				out.add(c)
			}
		}
		return out, nil
	}
	i, negate := 1, false
	if len(str) > 1 && str[1] == '^' {
		i, negate = 2, true
	}
	set, _, err := bracket(str, i)
	if err != nil {
		return out, err
	}
	for j := range len(validChars) {
		if c := validChars[j]; set.has(c) != negate {
			out.add(c)
		}
	}
	return out, nil
}

// charsetIndex is every VinSchema's charset: the union of validCharsInKey
// over its distinct pattern keys, by VIN position (a key's position plus
// 3), what the VinSchema adds to fExtractValidCharsPerWmiYear. The engine
// builds it whole at load, like patternIndex. Equal sets are kept once: a
// VinSchema's charset is a run of indexes into sets.
type charsetIndex struct {
	sets []byteSet // the distinct sets
	// ids is, by VinSchema id s, ids[at[s]:at[s+1]]: s's sets for VIN
	// positions 4 on. A VinSchema with no set holds none.
	ids, at []int32
	// errs is, by VinSchema id, the first key validCharsInKey rejects;
	// Postgres raises on it. Such a VinSchema holds no sets.
	errs map[int32]error
}

// firstCharsetPosition is the VIN position of a key's first token.
const firstCharsetPosition = 4

// newCharsetIndex builds the charset of every VinSchema of a's pattern
// table; keys is numberPatternKeys of a.
func newCharsetIndex(a *artifact.Artifact, keys patternKeys) *charsetIndex {
	t := a.Table("pattern")
	n := t.Rows()
	schemaIDs := t.Int32s("vinschemaid")
	mustNonNegativeSchemas(schemaIDs)
	text := t.Strings("keys")
	c := &charsetIndex{at: make([]int32, keys.schemas+1)}
	// Most of a key's sets are one character or none, so those are looked
	// up by the character (256 for none) before the map.
	var small [257]int32 // 1 + the set's index in sets, 0 before it is kept
	setOf := map[byteSet]int32{}
	intern := func(s *byteSet) int32 {
		slot := -1
		switch n := s.len(); {
		case n == 0:
			slot = 256
		case n == 1:
			slot = int(s.first())
		}
		if slot >= 0 && small[slot] > 0 {
			return small[slot] - 1
		}
		id, ok := setOf[*s]
		if !ok {
			id = int32(len(c.sets))
			setOf[*s] = id
			c.sets = append(c.sets, *s)
		}
		if slot >= 0 {
			small[slot] = id + 1
		}
		return id
	}
	// keySets is each distinct key's validCharsInKey, read once: sets
	// keyIDs[lo:hi], or err. schema is 1 + the VinSchema that last read the
	// key, 0 before it is read.
	type keySets struct {
		lo, hi, schema int32
		null           bool
		err            error
	}
	of := make([]keySets, len(keys.first))
	var keyIDs []int32
	var scratch, cell []byteSet
	r := 0
	for s := range int32(keys.schemas) {
		c.at[s] = int32(len(c.ids))
		lo := r
		for r < n && schemaIDs[r] == s {
			r++
		}
		cell = cell[:0]
		for p := lo; p < r; p++ {
			ks := &of[keys.key[p]]
			if ks.schema == s+1 {
				continue
			}
			key, notNull := text.At(p)
			if ks.schema == 0 {
				ks.null = !notNull
				if notNull {
					var err error
					scratch, err = appendValidCharsInKey(scratch[:0], key)
					ks.lo, ks.err = int32(len(keyIDs)), err
					for i := range scratch {
						keyIDs = append(keyIDs, intern(&scratch[i]))
					}
					ks.hi = int32(len(keyIDs))
				}
			}
			ks.schema = s + 1
			if ks.null {
				continue // a NULL key yields no rows
			}
			if ks.err != nil {
				if c.errs == nil {
					c.errs = map[int32]error{}
				}
				c.errs[s] = fmt.Errorf("pattern key %q: %w", key, ks.err)
				cell = cell[:0]
				break
			}
			for j, id := range keyIDs[ks.lo:ks.hi] {
				for len(cell) <= j {
					cell = append(cell, byteSet{})
				}
				cell[j].union(&c.sets[id])
			}
		}
		for i := range cell {
			c.ids = append(c.ids, intern(&cell[i]))
		}
	}
	c.at[keys.schemas] = int32(len(c.ids))
	// Keep only the sets a VinSchema names, each slice at its length.
	renumber := make([]int32, len(c.sets)) // 1 + a set's index in sets, 0 for unused
	used := int32(0)
	for _, id := range c.ids {
		if renumber[id] == 0 {
			used++
			renumber[id] = used
		}
	}
	sets := make([]byteSet, used)
	for id, r := range renumber {
		if r > 0 {
			sets[r-1] = c.sets[id]
		}
	}
	for i, id := range c.ids {
		c.ids[i] = renumber[id] - 1
	}
	c.sets, c.ids = sets, slices.Clone(c.ids)
	return c
}

// schema is VinSchema s's sets for VIN positions 4 on, or its error.
func (c *charsetIndex) schema(s int32) ([]int32, error) {
	if s < 0 || int(s) >= len(c.at)-1 {
		return nil, nil
	}
	if err := c.errs[s]; err != nil {
		return nil, err
	}
	return c.ids[c.at[s]:c.at[s+1]], nil
}

// charset ports fExtractValidCharsPerWmiYear(var_wmi, year)
// (fextractvalidcharsperwmiyear.sql), the dump's fallback, which
// spvindecode_errorcode reads only for a (WMI, year) cell its
// wmiyearvalidchars cache lacks. nitrovin always takes it and never ships
// the cache (ADR 0006): the cache is stale in thousands of cells, see
// docs/deviations/stale-cache.md.
//
// The cell is the union of every VinSchema's charset (charsetIndex) in a
// band covering year of any wmi row with the WMI (rows [wlo, whi)), with no
// availability or TobeQCed filter; the result is indexed by VIN position.
// year 0 is NULL, which no band covers.
func (e *engine) charset(wlo, whi, year int) ([]byteSet, error) {
	if year == 0 {
		return nil, nil
	}
	var cell []byteSet
	wvs := &e.wmiVinSchema
	for r := wlo; r < whi; r++ {
		lo, hi := artifact.EqualRange(wvs.wmiID, 0, len(wvs.wmiID), e.wmi.id[r])
		for b := lo; b < hi; b++ {
			if !e.inBand(b, year) {
				continue
			}
			sid := wvs.vinSchemaID[b]
			if vs, vsEnd := artifact.EqualRange(e.vinSchema.id, 0, len(e.vinSchema.id), sid); vs == vsEnd {
				continue // inner join VinSchema
			}
			ids, err := e.charsets.schema(sid)
			if err != nil {
				return nil, fmt.Errorf("decoder: VinSchema %d: %w", sid, err)
			}
			if len(ids) == 0 {
				continue
			}
			for len(cell) < firstCharsetPosition+len(ids) {
				cell = append(cell, byteSet{})
			}
			for j, id := range ids {
				cell[firstCharsetPosition+j].union(&e.charsets.sets[id])
			}
		}
	}
	return cell, nil
}
