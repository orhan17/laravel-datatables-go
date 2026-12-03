package datatables

import (
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// MaxColumns is the most columns a request may describe. Columns and orders
// past it are ignored, so a request can't make the server allocate for an
// index such as columns[99999999].
const MaxColumns = 500

// Request is the server-side processing request that the DataTables plugin
// sends.
type Request struct {
	// Draw is the counter that the response echoes back.
	Draw int
	// Start is the index of the first row of the page.
	Start int
	// Length is the number of rows on the page. Zero or less, as the -1 of
	// an "All" option, asks for every row.
	Length int
	// Search is the global search.
	Search Search
	// Columns describes the table's columns in the order the browser shows
	// them.
	Columns []Column
	// Order lists the sorts, most significant first.
	Order []Order
}

// Search is a search value and whether the browser wants it read as a
// regular expression.
type Search struct {
	Value string
	Regex bool
}

// Column is one column of the request.
type Column struct {
	// Data is the column's data source, the key of the row it shows.
	Data string
	// Name is the column's name, which takes the place of Data when set.
	Name string
	// Searchable and Orderable are true unless the browser sends false.
	Searchable bool
	Orderable  bool
	// Search is the column's own search.
	Search Search
}

// Key returns the name the column is known by: its Name, or its Data
// without one.
func (c Column) Key() string {
	if c.Name != "" {
		return c.Name
	}

	return c.Data
}

// Order is one sort of the request.
type Order struct {
	// Column is the index of the sorted column in Request.Columns.
	Column int
	// Desc is true for a descending sort. Anything but "asc" sorts
	// descending, as in the Laravel package.
	Desc bool
}

// ParseRequest reads the DataTables parameters of r from its query string
// and, for a POST, its body (a form or JSON), where the body's values win.
func ParseRequest(r *web.Request) (Request, error) {
	input := nested(r.URL.Query())
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		body, err := r.Bind[map[string]any]()
		if err != nil {
			return Request{}, err
		}
		for key, value := range body {
			input[key] = value
		}
	}

	return parseInput(input), nil
}

// ParseValues reads the DataTables parameters from form or query string
// values, as in columns[0][data]=name.
func ParseValues(values url.Values) Request {
	return parseInput(nested(values))
}

func parseInput(input map[string]any) Request {
	req := Request{
		Draw:   integer(input["draw"], 0),
		Start:  max(integer(input["start"], 0), 0),
		Length: integer(input["length"], -1),
		Search: parseSearch(input["search"]),
	}

	for i, value := range indexed(input["columns"]) {
		if i >= len(req.Columns) {
			req.Columns = append(req.Columns, make([]Column, i+1-len(req.Columns))...)
		}
		column, _ := value.(map[string]any)
		req.Columns[i] = Column{
			Data:       text(column["data"]),
			Name:       text(column["name"]),
			Searchable: truthy(column["searchable"], true),
			Orderable:  truthy(column["orderable"], true),
			Search:     parseSearch(column["search"]),
		}
	}

	for _, value := range sortedIndexes(indexed(input["order"])) {
		order, _ := value.(map[string]any)
		column := integer(order["column"], -1)
		if column < 0 || column >= len(req.Columns) {
			continue
		}
		req.Order = append(req.Order, Order{Column: column, Desc: !strings.EqualFold(text(order["dir"]), "asc")})
	}

	return req
}

func parseSearch(value any) Search {
	search, _ := value.(map[string]any)

	return Search{Value: text(search["value"]), Regex: truthy(search["regex"], false)}
}

// indexed returns the entries of a list, sent as a JSON array or as a form's
// numbered keys, by index. Indexes past MaxColumns are dropped.
func indexed(value any) map[int]any {
	out := map[int]any{}
	switch value := value.(type) {
	case []any:
		for i, item := range value {
			if i >= MaxColumns {
				break
			}
			out[i] = item
		}
	case map[string]any:
		for key, item := range value {
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= MaxColumns {
				continue
			}
			out[i] = item
		}
	}

	return out
}

// sortedIndexes returns the entries in the order of their indexes.
func sortedIndexes(entries map[int]any) []any {
	out := make([]any, 0, len(entries))
	for i := range MaxColumns {
		if value, ok := entries[i]; ok {
			out = append(out, value)
		}
	}

	return out
}

// text returns a scalar input value as a string. A list of values, as from
// search[value][]=a&search[value][]=b, is joined with spaces, as the Laravel
// package does.
func text(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case json.Number:
		return value.String()
	case bool:
		return strconv.FormatBool(value)
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			parts = append(parts, text(item))
		}
		return strings.Join(parts, " ")
	}

	return ""
}

// integer returns a numeric input value as an int, truncating a fraction,
// or fallback when the value is missing or isn't a number.
func integer(value any, fallback int) int {
	s := strings.TrimSpace(text(value))
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > math.MaxInt32 {
		return fallback
	}

	return int(f)
}

// truthy reads a flag that DataTables sends as "true" or "false", or as a
// JSON boolean, with fallback when it is missing.
func truthy(value any, fallback bool) bool {
	switch value := value.(type) {
	case bool:
		return value
	case string:
		return value == "true"
	case nil:
		return fallback
	}

	return false
}

// nested turns form values into nested maps: columns[0][search][value]
// becomes the value key of the search map of the 0 key of the columns map.
// Only the first value of a key counts, and a nested key replaces a plain
// one, as search[value] replaces search.
func nested(values url.Values) map[string]any {
	out := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		list := values[key]
		if len(list) == 0 {
			continue
		}
		path := segments(key)
		if len(path) == 0 {
			continue
		}
		node := out
		for _, part := range path[:len(path)-1] {
			child, ok := node[part].(map[string]any)
			if !ok {
				child = map[string]any{}
				node[part] = child
			}
			node = child
		}
		node[path[len(path)-1]] = list[0]
	}

	return out
}

// maxNesting is the deepest key DataTables sends, columns[0][search][value],
// with room to spare.
const maxNesting = 8

// segments splits a form key such as columns[0][data] into its parts, or
// returns nil for a key nested deeper than maxNesting.
func segments(key string) []string {
	open := strings.IndexByte(key, '[')
	if open <= 0 || !strings.HasSuffix(key, "]") {
		return []string{key}
	}
	path := []string{key[:open]}
	for part := range strings.SplitSeq(key[open+1:len(key)-1], "][") {
		if len(path) >= maxNesting {
			return nil
		}
		path = append(path, part)
	}

	return path
}
