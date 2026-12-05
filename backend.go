package datatables

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/db"
)

// backend runs a table's searches, sorts, and pages on a source of rows of
// type T that Q queries.
type backend[T, Q any] interface {
	// check reports whether a declared column may be used with the source.
	check(column string) error
	count(ctx context.Context, q Q) (int, error)
	rows(ctx context.Context, q Q) ([]T, error)
	// where keeps the rows that match any of the clauses.
	where(ctx context.Context, q Q, clauses []clause[Q], cfg Config) (Q, error)
	// order sorts by each sort in turn, the first the most significant.
	order(ctx context.Context, q Q, sorts []sorting[Q], nullsLast bool, cfg Config) (Q, error)
	page(q Q, start, limit int) Q
}

// clause searches a column for a keyword, or runs a FilterColumn function.
type clause[Q any] struct {
	// key tells clauses apart, so that a column a request lists twice is
	// searched once.
	key     string
	column  string
	keyword string
	regex   bool
	custom  func(q Q) Q
}

// sorting sorts by a column, or runs an OrderColumn function.
type sorting[Q any] struct {
	column string
	desc   bool
	custom func(q Q) Q
}

// builder is what a table needs of a database query: both *db.Query and
// *model.Builder[T] have it.
type builder[Q any] interface {
	OrWhereRaw(sql string, args ...any) Q
	WhereGroup(group func(Q) Q) Q
	OrWhereGroup(group func(Q) Q) Q
	OrderByRaw(sql string, args ...any) Q
	Limit(n int) Q
	Offset(n int) Q
	Count(ctx context.Context) (int, error)
}

// sqlBackend runs a table on a database query. Column names reach the SQL
// only from the table's own declarations, quoted, and search values only as
// bound parameters.
type sqlBackend[T any, Q builder[Q]] struct {
	get func(ctx context.Context, q Q) ([]T, error)
}

// identifier is a column name, optionally with its table, that a database
// source may name in SQL.
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

func (sqlBackend[T, Q]) check(column string) error {
	if !identifier.MatchString(column) {
		return fmt.Errorf("datatables: %q isn't a column name: declare a column as name or table.name, and use FilterColumn and OrderColumn for expressions", column)
	}

	return nil
}

func (sqlBackend[T, Q]) count(ctx context.Context, q Q) (int, error) {
	return q.Count(ctx)
}

func (b sqlBackend[T, Q]) rows(ctx context.Context, q Q) ([]T, error) {
	return b.get(ctx, q)
}

func (sqlBackend[T, Q]) where(ctx context.Context, q Q, clauses []clause[Q], cfg Config) (Q, error) {
	dialect, err := dialectOf(ctx)
	if err != nil {
		return q, err
	}

	return q.WhereGroup(func(group Q) Q {
		for _, c := range clauses {
			if c.custom != nil {
				group = group.OrWhereGroup(c.custom)
				continue
			}
			sql, arg := condition(dialect, c, cfg.Search)
			group = group.OrWhereRaw(sql, arg)
		}
		return group
	}), nil
}

func (sqlBackend[T, Q]) order(ctx context.Context, q Q, sorts []sorting[Q], nullsLast bool, _ Config) (Q, error) {
	dialect, err := dialectOf(ctx)
	if err != nil {
		return q, err
	}
	for _, s := range sorts {
		if s.custom != nil {
			q = s.custom(q)
			continue
		}
		q = q.OrderByRaw(orderSQL(dialect, s.column, s.desc, nullsLast))
	}

	return q, nil
}

// dialectOf returns the SQL dialect of ctx's connection, which the table's
// search and sort SQL is written in.
func dialectOf(ctx context.Context) (dialect db.Dialect, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("datatables: ctx carries no database connection: pass the request, or conn.Context(ctx) for a query that runs on conn with On")
		}
	}()

	return db.From(ctx).Dialect(), nil
}

// orderSQL returns the SQL that sorts by a column.
func orderSQL(dialect db.Dialect, column string, desc, nullsLast bool) string {
	column, dir := dialect.Quote(column), " asc"
	if desc {
		dir = " desc"
	}
	switch {
	case !nullsLast:
		return column + dir
	case dialect == db.MySQL || dialect == db.MariaDB:
		return "case when " + column + " is null then 1 else 0 end, " + column + dir
	}

	return column + dir + " nulls last"
}

func (sqlBackend[T, Q]) page(q Q, start, limit int) Q {
	return q.Offset(start).Limit(limit)
}

// likeEscape is the character that escapes % and _ in a like pattern.
// Unlike a backslash, it means the same on every database and in MySQL's
// NO_BACKSLASH_ESCAPES mode.
const likeEscape = "!"

var likeEscaper = strings.NewReplacer(likeEscape, likeEscape+likeEscape, "%", likeEscape+"%", "_", likeEscape+"_")

// condition returns the SQL that searches a column for a clause's keyword,
// and the keyword's parameter.
func condition[Q any](dialect db.Dialect, c clause[Q], s SearchConfig) (string, any) {
	column := dialect.Quote(c.column)
	if dialect == db.Postgres {
		column = "cast(" + column + " as text)"
	}

	mysql := dialect == db.MySQL || dialect == db.MariaDB
	if c.regex {
		// The case is a flag of the pattern, since lowercasing the pattern
		// would change escapes such as \D into \d. MySQL and MariaDB match
		// as the column's collation says unless the flag says otherwise,
		// and their default collations ignore the case.
		switch {
		case dialect == db.Postgres && s.CaseInsensitive:
			return column + " ~* ?", c.keyword
		case dialect == db.Postgres:
			return column + " ~ ?", c.keyword
		case s.CaseInsensitive:
			return column + " regexp ?", "(?i)" + c.keyword
		case mysql:
			return column + " regexp ?", "(?-i)" + c.keyword
		}
		return column + " regexp ?", c.keyword
	}

	pattern := "?"
	switch {
	case s.CaseInsensitive:
		column = "lower(" + column + ")"
	case mysql:
		// The default collations of MySQL and MariaDB ignore the case and
		// accents, so a search that keeps the case compares the bytes.
		column, pattern = "cast("+column+" as binary)", "cast(? as binary)"
	}

	return column + " like " + pattern + " escape '" + likeEscape + "'", likePattern(c.keyword, s)
}

// likePattern returns the like pattern that matches keyword as the search
// settings say, with the keyword's own % and _ escaped.
func likePattern(keyword string, s SearchConfig) string {
	if s.CaseInsensitive {
		keyword = strings.ToLower(keyword)
	}
	if s.StartsWith {
		return likeEscaper.Replace(keyword) + "%"
	}
	pattern := likeEscaper.Replace(keyword)
	if s.UseWildcards {
		var sb strings.Builder
		sb.WriteByte('%')
		for _, r := range keyword {
			sb.WriteString(likeEscaper.Replace(string(r)))
			sb.WriteByte('%')
		}
		pattern = sb.String()
	}
	if s.Smart {
		pattern = "%" + pattern + "%"
	}

	return pattern
}

// sliceBackend runs a table on rows in memory, matching and sorting by the
// keys of each row's JSON.
type sliceBackend[T any] struct{}

func (sliceBackend[T]) check(string) error { return nil }

func (sliceBackend[T]) count(_ context.Context, q []T) (int, error) {
	return len(q), nil
}

func (sliceBackend[T]) rows(_ context.Context, q []T) ([]T, error) {
	return q, nil
}

func (sliceBackend[T]) where(_ context.Context, q []T, clauses []clause[[]T], cfg Config) ([]T, error) {
	patterns := make([]*regexp.Regexp, len(clauses))
	for i, c := range clauses {
		if c.regex && c.custom == nil {
			flags := ""
			if cfg.Search.CaseInsensitive {
				flags = "(?i)"
			}
			// A pattern that doesn't compile matches nothing.
			patterns[i], _ = regexp.Compile(flags + c.keyword)
		}
	}

	out := make([]T, 0, len(q))
	for _, row := range q {
		var data map[string]any
		for i, c := range clauses {
			if c.custom != nil {
				if len(c.custom([]T{row})) > 0 {
					out = append(out, row)
					break
				}
				continue
			}
			if data == nil {
				var err error
				if data, err = toMap(row); err != nil {
					return nil, err
				}
			}
			if matches(get(data, c.column), c, patterns[i], cfg.Search) {
				out = append(out, row)
				break
			}
		}
	}

	return out, nil
}

// matches reports whether a row's value matches a clause, as the Laravel
// package's collection engine does: by containing the keyword, or matching
// the pattern.
func matches[Q any](value any, c clause[Q], pattern *regexp.Regexp, s SearchConfig) bool {
	text, ok := scalar(value)
	switch {
	case !ok:
		return false
	case c.regex:
		return pattern != nil && pattern.MatchString(text)
	case s.CaseInsensitive:
		return strings.Contains(strings.ToLower(text), strings.ToLower(c.keyword))
	}

	return strings.Contains(text, c.keyword)
}

func (sliceBackend[T]) order(_ context.Context, q []T, sorts []sorting[[]T], nullsLast bool, cfg Config) ([]T, error) {
	q = slices.Clone(q)
	// Stable sorts from the least significant to the most give the order
	// of all the sorts together, and let OrderColumn functions take part.
	for i := len(sorts) - 1; i >= 0; i-- {
		s := sorts[i]
		if s.custom != nil {
			q = s.custom(q)
			continue
		}
		type entry struct {
			row   T
			value any
		}
		entries := make([]entry, len(q))
		for j, row := range q {
			data, err := toMap(row)
			if err != nil {
				return nil, err
			}
			entries[j] = entry{row, get(data, s.column)}
		}
		slices.SortStableFunc(entries, func(a, b entry) int {
			return compareValues(a.value, b.value, s.desc, nullsLast, cfg.Search.CaseInsensitive)
		})
		for j, e := range entries {
			q[j] = e.row
		}
	}

	return q, nil
}

func (sliceBackend[T]) page(q []T, start, limit int) []T {
	start = min(start, len(q))

	return q[start:min(start+limit, len(q))]
}

// compareValues compares two values of a key for a sort: numbers as numbers,
// and anything else as text in natural order, so "item 9" comes before
// "item 10".
func compareValues(a, b any, desc, nullsLast, caseInsensitive bool) int {
	if nullsLast && (a == nil) != (b == nil) {
		if a == nil {
			return 1
		}
		return -1
	}

	var result int
	x, xNumber := number(a)
	y, yNumber := number(b)
	if xNumber && yNumber {
		result = cmp.Compare(x, y)
	} else {
		s, _ := scalar(a)
		t, _ := scalar(b)
		if caseInsensitive {
			s, t = strings.ToLower(s), strings.ToLower(t)
		}
		result = naturalCompare(s, t)
	}
	if desc {
		return -result
	}

	return result
}

// number returns a value as a number when it is one, or text that is one.
func number(value any) (float64, bool) {
	if _, isBool := value.(bool); isBool || value == nil {
		return 0, false
	}
	text, ok := scalar(value)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.TrimSpace(text), 64)

	return n, err == nil
}

// scalar returns a row's value as text, with a boolean as 1 or 0 and nil as
// "", or false for a list or an object.
func scalar(value any) (string, bool) {
	switch value := value.(type) {
	case nil:
		return "", true
	case string:
		return value, true
	case bool:
		if value {
			return "1", true
		}
		return "0", true
	case map[string]any, []any:
		return "", false
	}

	return fmt.Sprint(value), true
}

// naturalCompare compares two strings with runs of digits compared by their
// numbers, as PHP's strnatcmp does.
func naturalCompare(a, b string) int {
	for a != "" && b != "" {
		if isDigit(a[0]) && isDigit(b[0]) {
			x, y := digits(a), digits(b)
			a, b = a[len(x):], b[len(y):]
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if c := cmp.Compare(len(x), len(y)); c != 0 {
				return c
			}
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
			continue
		}
		ra, sa := utf8.DecodeRuneInString(a)
		rb, sb := utf8.DecodeRuneInString(b)
		if c := cmp.Compare(ra, rb); c != 0 {
			return c
		}
		a, b = a[sa:], b[sb:]
	}

	return cmp.Compare(len(a), len(b))
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func digits(s string) string {
	end := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsDigit(r) || r > unicode.MaxASCII })
	if end < 0 {
		return s
	}

	return s[:end]
}
