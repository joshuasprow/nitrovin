package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/joshuasprow/nitrovin/pkg/contract"
	"github.com/joshuasprow/nitrovin/pkg/stock"
	"github.com/joshuasprow/nitrovin/pkg/vocab"
)

func init() {
	register(command{
		name:     "acceptance",
		synopsis: "[flags] [rows.csv | -]",
		summary:  "Score an inventory against the loaded partner profiles: each partner's parts and list-price dollars accepted and dropped, the drop reasons ranked by dollars, and each row's verdict. Rows come from a CSV whose header names the row fields, from --stock sources, or, with -, one acceptance request object on stdin.",
		setup:    acceptanceSetup,
	})
}

// acceptanceSetup is `nitrovin acceptance`: one acceptance request, of the
// flags and a CSV of rows, or read whole from stdin, answered as one
// object.
func acceptanceSetup(fs *flag.FlagSet) func(*env, []string) error {
	var req contract.AcceptanceRequest
	var now string
	flags := 0
	nonEmpty := func(into *[]string) func(string) error {
		return func(s string) error {
			if s == "" {
				return errors.New("must not be empty")
			}
			*into = append(*into, s)
			flags++
			return nil
		}
	}
	fs.Func("profile", "score against profile `name`; repeatable (default: every loaded profile)", nonEmpty(&req.Profiles))
	fs.Func("stock", "score the rows of stock source `name` too; repeatable", nonEmpty(&req.Stock))
	for _, field := range contract.AcceptanceVocabularyFields {
		usage := "the rows' " + field + "s are entries of part vocabulary `name`"
		if field == "vehicle" {
			usage = "the rows' vehicles are entries of vehicle vocabulary `name`: one field's value, or make=…&model=… for several"
		}
		fs.Func(strings.ReplaceAll(field, "_", "-")+"-vocabulary", usage, func(s string) error {
			if s == "" {
				return errors.New("must not be empty")
			}
			if req.Vocabularies == nil {
				req.Vocabularies = map[string]string{}
			}
			req.Vocabularies[field] = s
			flags++
			return nil
		})
	}
	fs.BoolFunc("unpriced", "the CSV's rows carry no price: leave their dollars out, and score no rule on price", func(s string) error {
		b, err := strconv.ParseBool(s)
		req.Unpriced = b
		flags++
		return err
	})
	fs.Func("holds", "the CSV's rows are `shelf` parts (the default) or yard vehicles, judged by the rules about the vehicle alone", func(s string) error {
		if s != string(stock.Shelf) && s != string(stock.Yard) {
			return fmt.Errorf("must be shelf or yard")
		}
		req.Holds = stock.Holds(s)
		flags++
		return nil
	})
	fs.Func("limit", fmt.Sprintf("answer `N` rows, 0 to %d (default %d; 0 answers the scoreboards alone)", contract.MaxAcceptanceLimit, contract.DefaultAcceptanceLimit), func(s string) error {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > contract.MaxAcceptanceLimit {
			return fmt.Errorf("must be an integer from 0 to %d", contract.MaxAcceptanceLimit)
		}
		req.Limit = contract.Value(int32(n))
		flags++
		return nil
	})
	fs.Func("after", "answer the rows after `cursor`, a previous answer's next", func(s string) error {
		req.After = s
		flags++
		return nil
	})
	fs.Func("now", "decode the rows' VINs as of `instant`, RFC 3339 or YYYY-MM-DD (default: the clock, read once)", func(s string) error {
		now = s
		flags++
		return nil
	})
	return func(e *env, args []string) error {
		switch {
		case len(args) > 1:
			return usageError("acceptance takes one CSV of rows, or -")
		case len(args) == 1 && args[0] == "-":
			if flags > 0 {
				return usageError("acceptance - reads the whole request from stdin: give its fields there, not as flags")
			}
			b, err := io.ReadAll(e.stdin)
			if err != nil {
				return err
			}
			r, err := contract.ParseAcceptanceRequest(b)
			if err != nil {
				return refusal{contract.AsProblem(err)}
			}
			req = r
		case len(args) == 1:
			rows, err := readRowsCSV(args[0])
			if err != nil {
				return err
			}
			req.Rows = rows
		case len(req.Stock) == 0:
			return usageError("acceptance needs rows: a CSV, - for a request on stdin, or --stock")
		}
		if now != "" {
			t, err := clock(now)
			if err != nil {
				return err
			}
			req.Now = t
		}
		t, err := e.translator()
		if err != nil {
			return err
		}
		a, err := t.Acceptance(context.Background(), req)
		if err != nil {
			if p := contract.AsProblem(err); p.Type != contract.Internal {
				return refusal{p}
			}
			return err
		}
		return writeObject(e, a)
	}
}

// readRowsCSV reads the CSV at path as rows: its header names a row field
// per column (contract's fixed set; another name is a usage error), and
// each line after it is a row, an empty cell absent. A line with more
// cells than the header names is the row's problem, its extra cells
// dropped. Past contract.MaxAcceptanceRows lines it stops reading, a
// usage error.
func readRowsCSV(path string) ([]contract.AcceptanceRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, usageError(err.Error())
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		return nil, usageError(fmt.Sprintf("%s: reading its header: %v", path, err))
	}
	for i, name := range header {
		header[i] = strings.TrimSpace(strings.TrimPrefix(name, "\ufeff"))
		if !slices.Contains(vocab.RowFields, header[i]) {
			return nil, usageError(fmt.Sprintf("%s: column %d is %q: a column is one of %s", path, i+1, header[i], strings.Join(vocab.RowFields, ", ")))
		}
		if slices.Index(header, header[i]) < i {
			return nil, usageError(fmt.Sprintf("%s: column %q is named twice", path, header[i]))
		}
	}
	rows := []contract.AcceptanceRow{}
	for {
		cells, err := r.Read()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, usageError(fmt.Sprintf("%s: %v", path, err))
		}
		if len(rows) == contract.MaxAcceptanceRows {
			return nil, usageError(fmt.Sprintf("%s: more than %d rows; score a larger inventory as a stock source", path, contract.MaxAcceptanceRows))
		}
		row := contract.AcceptanceRow{Fields: map[string]string{}}
		for i, c := range cells {
			if i >= len(header) {
				row.Problems = append(row.Problems, contract.AcceptanceProblem{Detail: fmt.Sprintf("the line has %d cells; the header names %d columns", len(cells), len(header))})
				break
			}
			if c = strings.TrimSpace(c); c != "" {
				row.Fields[header[i]] = c
			}
		}
		rows = append(rows, row)
	}
}
