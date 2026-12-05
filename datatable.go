package datatables

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// DataTable answers DataTables requests from a source of rows of type T,
// which Q queries: a *db.Query, a *model.Builder[T], or a []T. Start one with
// Query, Model, or Slice, configure it, and answer the request with Make. A
// DataTable is built for one request and isn't safe for concurrent use.
type DataTable[T any, Q any] struct {
	query   Q
	backend backend[T, Q]
	err     error

	// declared are the columns that Columns and Column declare, by the
	// name a request knows them by, or nil to use derived.
	declared map[string]string
	// derived are the columns of T's fields, for a database source.
	derived map[string]string
	// anyKey lets a request name any key of a row, for a slice source.
	anyKey bool

	blacklist *[]string
	added     []string

	appends   []content[T]
	edits     []content[T]
	removed   []string
	only      []string
	raw       *[]string
	escape    *[]string
	withIndex bool

	rowID    rowValue[T]
	rowClass rowValue[T]
	rowData  []keyed[T]
	rowAttr  []keyed[T]

	extras []extra[Q]

	filter        func(q Q, req Request) Q
	autoFilter    bool
	columnFilters map[string]func(q Q, keyword string) Q
	columnOrders  map[string]func(q Q, dir db.Direction) Q
	order         func(q Q, req Request) Q
	nullsLast     bool

	total      *int
	filtered   *int
	skipTotal  bool
	skipPaging bool
	minSearch  int
	tweaks     []func(cfg *Config)
}

// content computes a column of a row from the row and its data so far.
type content[T any] struct {
	name string
	fn   func(row T, data map[string]any) any
}

// keyed is an entry of DT_RowData or DT_RowAttr.
type keyed[T any] struct {
	key string
	fn  func(row T) any
}

// extra is a key that With or WithQuery adds to the response.
type extra[Q any] struct {
	key   string
	value any
	query func(ctx context.Context, q Q) (any, error)
}

// rowValue is how DT_RowId or DT_RowClass is computed: from a function, or
// from a template that names a key of the row or is the value itself.
type rowValue[T any] struct {
	template string
	fn       func(row T) any
}

func newTable[T, Q any](query Q, b backend[T, Q]) *DataTable[T, Q] {
	return &DataTable[T, Q]{
		query:         query,
		backend:       b,
		autoFilter:    true,
		columnFilters: map[string]func(Q, string) Q{},
		columnOrders:  map[string]func(Q, db.Direction) Q{},
	}
}

// Query answers requests from a query builder query, whose rows Make reads
// into T. A request may search and sort by the columns of T's fields, by
// their JSON names, unless Columns or Column declare others.
func Query[T any](q *db.Query) *DataTable[T, *db.Query] {
	t := newTable(q, backend[T, *db.Query](sqlBackend[T, *db.Query]{
		get: func(ctx context.Context, q *db.Query) ([]T, error) { return q.Get[T](ctx) },
	}))
	t.derived = fieldColumns(reflect.TypeFor[T]())

	return t
}

// Model answers requests from a model query, loading the relationships its
// With asks for. A request may search and sort by the columns of T's fields,
// by their JSON names, unless Columns or Column declare others.
func Model[T any](q *model.Builder[T]) *DataTable[T, *model.Builder[T]] {
	t := newTable(q, backend[T, *model.Builder[T]](sqlBackend[T, *model.Builder[T]]{
		get: func(ctx context.Context, q *model.Builder[T]) ([]T, error) { return q.Get(ctx) },
	}))
	t.derived = fieldColumns(reflect.TypeFor[T]())

	return t
}

// Slice answers requests from rows in memory. A request may search and sort
// by any key of a row's JSON, including nested keys such as user.name, unless
// Columns or Column declare others. The slice isn't changed.
func Slice[T any](rows []T) *DataTable[T, []T] {
	t := newTable(rows, backend[T, []T](sliceBackend[T]{}))
	t.anyKey = true

	return t
}

// Columns declares the columns a request may search and sort by, each known
// to the request and the database by the same name. Once a table declares
// columns, a request may use no others.
func (d *DataTable[T, Q]) Columns(names ...string) *DataTable[T, Q] {
	for _, name := range names {
		d.Column(name, name)
	}

	return d
}

// Column declares a column a request may search and sort by: name is how the
// request knows it, by columns[i][name] or else columns[i][data], and column
// is the database column, such as users.name, or for a slice the key of the
// row. Once a table declares columns, a request may use no others.
func (d *DataTable[T, Q]) Column(name, column string) *DataTable[T, Q] {
	if err := d.backend.check(column); err != nil && d.err == nil {
		d.err = err
	}
	if d.declared == nil {
		d.declared = map[string]string{}
	}
	d.declared[name] = column

	return d
}

// Blacklist replaces the columns that no request may search or sort by,
// which are Config.Blacklist unless set.
func (d *DataTable[T, Q]) Blacklist(names ...string) *DataTable[T, Q] {
	d.blacklist = &names

	return d
}

// AddColumn adds a key to every row with the value fn returns. A request
// can't search or sort by an added column unless FilterColumn or OrderColumn
// say how.
func (d *DataTable[T, Q]) AddColumn(name string, fn func(row T) any) *DataTable[T, Q] {
	d.added = append(d.added, name)
	d.appends = append(d.appends, content[T]{name, func(row T, _ map[string]any) any { return fn(row) }})

	return d
}

// FormatColumn adds a name_formatted key to every row with the value fn
// returns for the row's name key.
func (d *DataTable[T, Q]) FormatColumn(name string, fn func(value any, row T) any) *DataTable[T, Q] {
	formatted := name + "_formatted"
	d.added = append(d.added, formatted)
	d.appends = append(d.appends, content[T]{formatted, func(row T, data map[string]any) any { return fn(get(data, name), row) }})

	return d
}

// EditColumn replaces a key of every row, or a nested key such as
// user.name, with the value fn returns.
func (d *DataTable[T, Q]) EditColumn(name string, fn func(row T) any) *DataTable[T, Q] {
	d.edits = append(d.edits, content[T]{name, func(row T, _ map[string]any) any { return fn(row) }})

	return d
}

// RemoveColumn removes keys from every row, such as a key that only an added
// column needs.
func (d *DataTable[T, Q]) RemoveColumn(names ...string) *DataTable[T, Q] {
	d.removed = append(d.removed, names...)

	return d
}

// Only keeps only these keys of every row, and the DT_Row keys.
func (d *DataTable[T, Q]) Only(names ...string) *DataTable[T, Q] {
	d.only = names

	return d
}

// RawColumns replaces the keys whose strings are sent without HTML escaping,
// which are Config.RawColumns unless set. Only list keys whose HTML you
// build yourself, because a raw column with a user's text in it lets them
// run scripts in other users' browsers.
func (d *DataTable[T, Q]) RawColumns(names ...string) *DataTable[T, Q] {
	d.raw = &names

	return d
}

// EscapeColumns makes only these keys HTML-escaped, where every string is
// unless set. "*" stands for every key, and no names escape nothing.
func (d *DataTable[T, Q]) EscapeColumns(names ...string) *DataTable[T, Q] {
	d.escape = &names

	return d
}

// AddIndexColumn adds the row's number, counted from 1 on the first page,
// under Config.IndexColumn.
func (d *DataTable[T, Q]) AddIndexColumn() *DataTable[T, Q] {
	d.withIndex = true

	return d
}

// SetRowID sets every row's DT_RowId, which DataTables makes the id of the
// row's tr, to the row's key template, or to template itself when the row
// has no such key.
func (d *DataTable[T, Q]) SetRowID(template string) *DataTable[T, Q] {
	d.rowID = rowValue[T]{template: template}

	return d
}

// SetRowIDFunc sets every row's DT_RowId to what fn returns.
func (d *DataTable[T, Q]) SetRowIDFunc(fn func(row T) any) *DataTable[T, Q] {
	d.rowID = rowValue[T]{fn: fn}

	return d
}

// SetRowClass sets every row's DT_RowClass, the class of the row's tr, to
// the row's key template, or to template itself when the row has no such
// key.
func (d *DataTable[T, Q]) SetRowClass(template string) *DataTable[T, Q] {
	d.rowClass = rowValue[T]{template: template}

	return d
}

// SetRowClassFunc sets every row's DT_RowClass to what fn returns.
func (d *DataTable[T, Q]) SetRowClassFunc(fn func(row T) any) *DataTable[T, Q] {
	d.rowClass = rowValue[T]{fn: fn}

	return d
}

// SetRowData replaces the DT_RowData of every row, which DataTables stores
// with jQuery's data on the row's tr, with the values the functions return.
func (d *DataTable[T, Q]) SetRowData(data map[string]func(row T) any) *DataTable[T, Q] {
	d.rowData = sortedKeyed(data)

	return d
}

// AddRowData adds a key to the DT_RowData of every row.
func (d *DataTable[T, Q]) AddRowData(key string, fn func(row T) any) *DataTable[T, Q] {
	d.rowData = append(d.rowData, keyed[T]{key, fn})

	return d
}

// SetRowAttr replaces the DT_RowAttr of every row, the attributes of the
// row's tr, with the values the functions return.
func (d *DataTable[T, Q]) SetRowAttr(attrs map[string]func(row T) any) *DataTable[T, Q] {
	d.rowAttr = sortedKeyed(attrs)

	return d
}

// AddRowAttr adds an attribute to the DT_RowAttr of every row.
func (d *DataTable[T, Q]) AddRowAttr(key string, fn func(row T) any) *DataTable[T, Q] {
	d.rowAttr = append(d.rowAttr, keyed[T]{key, fn})

	return d
}

// With adds a key to the response beside draw and data.
func (d *DataTable[T, Q]) With(key string, value any) *DataTable[T, Q] {
	d.extras = append(d.extras, extra[Q]{key: key, value: value})

	return d
}

// WithQuery adds a key to the response with the value fn computes from the
// filtered query, before it is sorted and paged, such as a sum of the rows
// that match the search.
func (d *DataTable[T, Q]) WithQuery(key string, fn func(ctx context.Context, q Q) (any, error)) *DataTable[T, Q] {
	d.extras = append(d.extras, extra[Q]{key: key, query: fn})

	return d
}

// Filter adds conditions of your own to the query. It turns off the global
// search unless globalSearch is true.
func (d *DataTable[T, Q]) Filter(fn func(q Q, req Request) Q, globalSearch bool) *DataTable[T, Q] {
	d.filter = fn
	d.autoFilter = globalSearch

	return d
}

// FilterColumn says how to search the column a request knows as name: fn
// adds the conditions for keyword, the search value as the browser sent it.
// For the global search, the conditions are joined to the other columns'
// with or.
func (d *DataTable[T, Q]) FilterColumn(name string, fn func(q Q, keyword string) Q) *DataTable[T, Q] {
	d.columnFilters[name] = fn

	return d
}

// OrderColumn says how to sort by the column a request knows as name. A nil
// fn ignores requests to sort by it.
func (d *DataTable[T, Q]) OrderColumn(name string, fn func(q Q, dir db.Direction) Q) *DataTable[T, Q] {
	d.columnOrders[name] = fn

	return d
}

// Order replaces the sorting a request asks for with fn's.
func (d *DataTable[T, Q]) Order(fn func(q Q, req Request) Q) *DataTable[T, Q] {
	d.order = fn

	return d
}

// OrderByNullsLast sorts empty values last in both directions.
func (d *DataTable[T, Q]) OrderByNullsLast() *DataTable[T, Q] {
	d.nullsLast = true

	return d
}

// SetTotalRecords sets recordsTotal instead of counting the rows.
func (d *DataTable[T, Q]) SetTotalRecords(total int) *DataTable[T, Q] {
	d.total = &total

	return d
}

// SetFilteredRecords sets recordsFiltered instead of counting the rows.
func (d *DataTable[T, Q]) SetFilteredRecords(total int) *DataTable[T, Q] {
	d.filtered = &total

	return d
}

// SkipTotalRecords skips counting every row and reports the filtered count
// as the total, which saves a query on a large table.
func (d *DataTable[T, Q]) SkipTotalRecords() *DataTable[T, Q] {
	d.skipTotal = true

	return d
}

// SkipPaging sends every row that matches, ignoring start and length.
func (d *DataTable[T, Q]) SkipPaging() *DataTable[T, Q] {
	d.skipPaging = true

	return d
}

// MinSearchLength answers a global search shorter than length characters
// with an error message instead of rows.
func (d *DataTable[T, Q]) MinSearchLength(length int) *DataTable[T, Q] {
	d.minSearch = length

	return d
}

// MaxLength replaces Config.MaxLength for this table. Zero lets a request
// ask for every row, as the Laravel package's ignoreMaxLength does.
func (d *DataTable[T, Q]) MaxLength(length int) *DataTable[T, Q] {
	return d.Configure(func(cfg *Config) { cfg.MaxLength = max(length, 0) })
}

// Smart replaces Config.Search.Smart for this table.
func (d *DataTable[T, Q]) Smart(on bool) *DataTable[T, Q] {
	return d.Configure(func(cfg *Config) { cfg.Search.Smart = on })
}

// StartsWithSearch replaces Config.Search.StartsWith for this table.
func (d *DataTable[T, Q]) StartsWithSearch(on bool) *DataTable[T, Q] {
	return d.Configure(func(cfg *Config) { cfg.Search.StartsWith = on })
}

// MultiTerm replaces Config.Search.MultiTerm for this table.
func (d *DataTable[T, Q]) MultiTerm(on bool) *DataTable[T, Q] {
	return d.Configure(func(cfg *Config) { cfg.Search.MultiTerm = on })
}

// Configure changes the settings for this table, after the package's.
func (d *DataTable[T, Q]) Configure(change func(cfg *Config)) *DataTable[T, Q] {
	d.tweaks = append(d.tweaks, change)

	return d
}

// Make answers the DataTables request r with JSON. When the query fails, it
// answers as Config.Error says.
func (d *DataTable[T, Q]) Make(r *web.Request) *web.Response {
	req, err := ParseRequest(r)
	if err != nil {
		return web.Fail(err)
	}
	res, err := d.Result(r, req)
	if err == nil {
		return web.JSON(res)
	}

	cfg := d.settings(r)
	if cfg.Error == "throw" || (cfg.Error == "" && !config.From(r).App.Debug) {
		return web.Fail(err)
	}
	r.Report(err)
	res.Error = cfg.Error
	if res.Error == "" {
		res.Error = "Exception Message:\n\n" + err.Error()
	}
	res.RecordsFiltered, res.Data, res.Extra = 0, []map[string]any{}, nil

	return web.JSON(res)
}

// Result answers req with ctx's database. When the query fails, it returns
// the error with a response that holds what it knew by then.
func (d *DataTable[T, Q]) Result(ctx context.Context, req Request) (*Response, error) {
	res := &Response{Draw: req.Draw, Data: []map[string]any{}}
	if d.err != nil {
		return res, d.err
	}
	cfg := d.settings(ctx)

	if d.minSearch > 0 && req.Search.Value != "" && utf8.RuneCountInString(req.Search.Value) < d.minSearch {
		res.Error = fmt.Sprintf("Please enter at least %d characters to search.", d.minSearch)
		return res, nil
	}

	q := d.query
	switch {
	case d.total != nil:
		res.RecordsTotal = *d.total
	case !d.skipTotal:
		total, err := d.backend.count(ctx, q)
		if err != nil {
			return res, err
		}
		res.RecordsTotal = total
	}

	q, filtered, err := d.filtering(ctx, q, req, cfg)
	if err != nil {
		return res, err
	}
	switch {
	case d.filtered != nil:
		res.RecordsFiltered = *d.filtered
	case !filtered && !d.skipTotal:
		res.RecordsFiltered = res.RecordsTotal
	default:
		if res.RecordsFiltered, err = d.backend.count(ctx, q); err != nil {
			return res, err
		}
	}
	if d.skipTotal {
		res.RecordsTotal = res.RecordsFiltered
	}

	if res.Extra, err = d.extraValues(ctx, q); err != nil {
		return res, err
	}

	if q, err = d.ordering(ctx, q, req, cfg); err != nil {
		return res, err
	}
	if limit, ok := pageSize(req, cfg); ok && !d.skipPaging {
		q = d.backend.page(q, req.Start, limit)
	}

	rows, err := d.backend.rows(ctx, q)
	if err != nil {
		return res, err
	}
	if res.Data, err = d.process(rows, req.Start, cfg); err != nil {
		return res, err
	}

	return res, nil
}

// settings returns the package's settings with the table's changes.
func (d *DataTable[T, Q]) settings(ctx context.Context) Config {
	cfg := configFrom(ctx)
	cfg.RawColumns = slices.Clone(cfg.RawColumns)
	cfg.Blacklist = slices.Clone(cfg.Blacklist)
	for _, change := range d.tweaks {
		change(&cfg)
	}

	return cfg
}

// pageSize returns the rows of the page that req asks for, or false for
// every row.
func pageSize(req Request, cfg Config) (int, bool) {
	switch {
	case req.Length > 0 && (cfg.MaxLength == 0 || req.Length <= cfg.MaxLength):
		return req.Length, true
	case cfg.MaxLength > 0:
		return cfg.MaxLength, true
	}

	return 0, false
}

// filtering applies the global search, the Filter function, and the column
// searches, and reports whether any of them could narrow the rows.
func (d *DataTable[T, Q]) filtering(ctx context.Context, q Q, req Request, cfg Config) (Q, bool, error) {
	filtered := false
	var err error

	if d.autoFilter && req.Search.Value != "" {
		regex := req.Search.Regex && cfg.Search.Regex
		terms := []string{req.Search.Value}
		if cfg.Search.MultiTerm && !regex {
			terms = terms[:0]
			for term := range strings.SplitSeq(req.Search.Value, " ") {
				if cfg.Search.MaxTerms > 0 && len(terms) == cfg.Search.MaxTerms {
					break
				}
				if strings.TrimSpace(term) != "" {
					terms = append(terms, term)
				}
			}
		}
		for _, term := range terms {
			var clauses []clause[Q]
			seen := map[string]bool{}
			for _, column := range req.Columns {
				if !column.Searchable {
					continue
				}
				if c, ok := d.clause(column, term, regex, cfg); ok && !seen[c.key] {
					seen[c.key] = true
					clauses = append(clauses, c)
				}
			}
			if len(clauses) == 0 {
				continue
			}
			if q, err = d.backend.where(ctx, q, clauses, cfg); err != nil {
				return q, false, err
			}
			filtered = true
		}
	}

	if d.filter != nil {
		q = d.filter(q, req)
		filtered = true
	}

	searched := map[string]bool{}
	for _, column := range req.Columns {
		if !column.Searchable || column.Search.Value == "" {
			continue
		}
		c, ok := d.clause(column, column.Search.Value, column.Search.Regex && cfg.Search.Regex, cfg)
		if !ok || searched[c.key] {
			continue
		}
		searched[c.key] = true
		if q, err = d.backend.where(ctx, q, []clause[Q]{c}, cfg); err != nil {
			return q, false, err
		}
		filtered = true
	}

	return q, filtered, nil
}

// clause returns the condition that searches column for keyword, or false
// when the request may not search it.
func (d *DataTable[T, Q]) clause(column Column, keyword string, regex bool, cfg Config) (clause[Q], bool) {
	name := column.Key()
	if fn, ok := d.columnFilters[name]; ok {
		return clause[Q]{key: "filter " + name, custom: func(q Q) Q { return fn(q, keyword) }}, true
	}
	resolved, ok := d.column(name, cfg)
	if !ok {
		return clause[Q]{}, false
	}

	return clause[Q]{key: resolved, column: resolved, keyword: keyword, regex: regex}, true
}

// ordering applies the Order function, or else the sorts the request asks
// for.
func (d *DataTable[T, Q]) ordering(ctx context.Context, q Q, req Request, cfg Config) (Q, error) {
	if d.order != nil {
		return d.order(q, req), nil
	}

	var sorts []sorting[Q]
	for _, order := range req.Order {
		column := req.Columns[order.Column]
		if !column.Orderable {
			continue
		}
		name := column.Key()
		dir := db.Asc
		if order.Desc {
			dir = db.Desc
		}
		if fn, ok := d.columnOrders[name]; ok {
			if fn != nil {
				sorts = append(sorts, sorting[Q]{custom: func(q Q) Q { return fn(q, dir) }})
			}
			continue
		}
		if resolved, ok := d.column(name, cfg); ok {
			sorts = append(sorts, sorting[Q]{column: resolved, desc: order.Desc})
		}
	}
	if len(sorts) == 0 {
		return q, nil
	}

	return d.backend.order(ctx, q, sorts, d.nullsLast, cfg)
}

// column returns the column of the source that a request's name stands for,
// or false when the request may not search or sort by it.
func (d *DataTable[T, Q]) column(name string, cfg Config) (string, bool) {
	blacklist := cfg.Blacklist
	if d.blacklist != nil {
		blacklist = *d.blacklist
	}
	if name == "" || slices.Contains(d.added, name) || slices.Contains(blacklist, name) {
		return "", false
	}

	column, ok := name, d.anyKey
	switch declared, isDeclared := d.declared[name]; {
	case d.declared != nil:
		column, ok = declared, isDeclared
	case under(name, d.removed) || (d.only != nil && !under(name, d.only)):
		// A key the response hides can't be searched or sorted, or the
		// filtered count would tell its values.
		return "", false
	default:
		if derived, isDerived := d.derived[name]; isDerived {
			column, ok = derived, true
		}
	}
	if !ok {
		return "", false
	}

	// The blacklist also holds for the database column, so a declaration
	// such as users.password or an alias of password can't reach it.
	_, last, _ := strings.Cut(column, ".")
	if slices.Contains(blacklist, column) || slices.Contains(blacklist, last) {
		return "", false
	}

	return column, true
}

// extraValues computes the keys that With and WithQuery add.
func (d *DataTable[T, Q]) extraValues(ctx context.Context, q Q) (map[string]any, error) {
	if len(d.extras) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(d.extras))
	for _, e := range d.extras {
		if e.query == nil {
			out[e.key] = e.value
			continue
		}
		value, err := e.query(ctx, q)
		if err != nil {
			return nil, err
		}
		out[e.key] = value
	}

	return out, nil
}

func sortedKeyed[T any](entries map[string]func(row T) any) []keyed[T] {
	out := make([]keyed[T], 0, len(entries))
	for _, key := range slices.Sorted(maps.Keys(entries)) {
		out = append(out, keyed[T]{key, entries[key]})
	}

	return out
}
