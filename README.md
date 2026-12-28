# DataTables for Laravel Go

A port of [yajra/laravel-datatables](https://github.com/yajra/laravel-datatables) to [Laravel Go](https://laravel.com/go): the server side of the [DataTables](https://datatables.net) jQuery plugin's [server-side processing](https://datatables.net/manual/server-side), with searching, sorting, and paging done by your database.

- Answers from a query builder query, a model query, or a slice
- Reads the plugin's request from the query string, a posted form, or a JSON body
- Global and per-column search, every word of the global search matching, with LIKE wildcards in the search value escaped
- Sorting by several columns, nulls last if you like, and paging with a maximum page size
- Added, edited, formatted, and removed columns, `Only`, and a row number column
- HTML escaping of every string unless you mark a column raw
- `DT_RowId`, `DT_RowClass`, `DT_RowData`, and `DT_RowAttr`
- Custom filters and sorts per column, extra keys in the response, and errors answered the way the plugin shows them
- Column names from the browser are only looked up in the columns the table allows, never written into SQL

> **Status:** early release (`v0.x`). The API may change before `v1.0.0`; breaking changes will be listed in the release notes.

## Do you need this package?

The author of the PHP package now has a Go port too: [yajra/laravel-datatables-go](https://github.com/yajra/laravel-datatables-go). It covers more, such as to-many relationships, SearchPanes, ColumnControl, CSV export and Editor, so look at it first. This package stays with the server side of the table: searching, sorting, paging and columns. The two have different APIs.

## Installation

```shell
go get github.com/orhan17/laravel-datatables-go
```

Tables work without any setup. To set the package's options from the environment, list it in `bootstrap/app.go`:

```go
import datatables "github.com/orhan17/laravel-datatables-go"

Packages: []laravel.Package{datatables.New()},
```

## Usage

Point the plugin at a route with `serverSide: true`:

```js
new DataTable('#posts', {
    serverSide: true,
    ajax: '/posts/table',
    columns: [
        { data: 'id' },
        { data: 'title' },
        { data: 'votes' },
        { data: 'action', orderable: false, searchable: false },
    ],
});
```

And answer it with `Make`:

```go
func Table(r *web.Request) *web.Response {
	return datatables.Query[Post](db.Table("posts")).Make(r)
}
```

`Make` reads the request, counts the rows, applies the searches, sorting, and page, and answers with the JSON the plugin reads:

```json
{"draw": 1, "recordsTotal": 57, "recordsFiltered": 12, "data": [{"id": 1, "title": "Hello", "votes": 3}]}
```

Each row is the JSON of your struct, so `json` tags name the keys and `json:"-"` keeps a field out of the response.

### Sources

```go
datatables.Query[Post](db.Table("posts").WhereNotNull("published_at"))
datatables.Model(model.Query[Post]().With("Author"))
datatables.Slice(posts)
```

`Query` reads the rows into `T`. `Model` loads the relationships the query asks for. `Slice` answers from rows in memory, searching and sorting by the keys of each row's JSON, including nested keys such as `author.name`, and leaves your slice as it is.

To answer outside a handler, parse the request yourself and call `Result`, which returns the response and any error:

```go
req, err := datatables.ParseRequest(r)
res, err := datatables.Query[Post](db.Table("posts")).Result(ctx, req)
```

The search and sort SQL is written for the connection `ctx` carries. For a query that runs on another connection with `On(conn)`, pass `conn.Context(ctx)`, so the SQL matches that connection's database.

### Which columns a request may use

The browser names the columns it searches and sorts by, in `columns[i][name]`, or `columns[i][data]` without a name. A database table only accepts names it knows:

- By default, the JSON keys of `T`'s fields, each standing for the field's column. A field with `json:"-"`, or a key that `RemoveColumn` removes or `Only` leaves out, can't be searched or sorted, so the filtered count can't tell its values.
- Once you call `Columns` or `Column`, only the names you declare:

```go
q := db.Table("posts").Join("users", "users.id", "=", "posts.user_id").
	Select("posts.id", "posts.title", "users.name as author")

datatables.Query[PostRow](q).
	Columns("posts.id").                 // the browser's name is the column
	Column("title", "posts.title").      // the browser's "title" is posts.title
	Column("author", "users.name")
```

A declared column must be a name or `table.name`. For an expression or a JSON path, use `FilterColumn` and `OrderColumn`.

The default columns are unqualified names, as `id` or `author`, so a query with a join needs declared columns: otherwise a column both tables have is ambiguous, and PostgreSQL and MySQL don't accept a select alias such as `author` in `WHERE`.

A name the table doesn't know, such as `title desc, (select ...)`, is left out of the search and the sort, and only a known name's column, quoted, reaches the SQL. Search values are always bound parameters. `password` and `remember_token` can't be used even when declared, whether by the browser's name or by the database column, as in `users.password` or an alias of `password`; change that list with `Blacklist` or `Config.Blacklist`. A slice table accepts any key of its rows unless you declare columns.

### Searching

The global search, `search[value]`, keeps the rows where any searchable column contains the value, ignoring case. With `MultiTerm` on, as it is by default, each word must match some column. A column's own search, `columns[i][search][value]`, narrows by that column. A `%`, `_`, or `!` in a search value matches itself.

| Setting | Variable | Default | Effect |
| --- | --- | --- | --- |
| `Search.Smart` | `DATATABLES_SEARCH_SMART` | on | `LIKE '%value%'`; off matches the whole value |
| `Search.MultiTerm` | `DATATABLES_SEARCH_MULTI_TERM` | on | Every word of the global search must match |
| `Search.CaseInsensitive` | `DATATABLES_SEARCH_CASE_INSENSITIVE` | on | `lower(column) LIKE lower(value)`; off, MySQL and MariaDB compare the bytes, since their default collations ignore case and accents |
| `Search.UseWildcards` | `DATATABLES_SEARCH_USE_WILDCARDS` | off | `LIKE '%v%a%l%u%e%'` |
| `Search.StartsWith` | `DATATABLES_SEARCH_STARTS_WITH` | off | `LIKE 'value%'` |
| `Search.Regex` | `DATATABLES_SEARCH_REGEX` | off | Honors `search[regex]=true` |
| `Search.MaxTerms` | `DATATABLES_SEARCH_MAX_TERMS` | 10 | The most words of a global search; the rest are ignored. `0` for no limit |

Each word of the global search searches every searchable column, so `MaxTerms` keeps one request from building thousands of conditions. A column the request lists more than once is searched once.

A table changes them for itself with `Smart`, `MultiTerm`, `StartsWithSearch`, or `Configure`:

```go
datatables.Query[Post](q).StartsWithSearch(true).MultiTerm(false)
```

Regular expression searches are off unless you turn them on, because a pattern from the browser can keep the database busy. On, they use `REGEXP` on MySQL and MariaDB, `~*` on PostgreSQL, and Go's `regexp` for slices. SQLite has no `regexp` function of its own, so register one with `modernc.org/sqlite` if you need it there. The case is a flag at the start of the pattern, `(?i)` or `(?-i)` on MySQL and MariaDB, so a function you register must understand it, as Go's `regexp` does.

To search a column your own way, such as an added column or an expression, use `FilterColumn`. It receives the search value as the browser sent it, and in the global search its conditions are joined to the other columns' with `or`:

```go
table.FilterColumn("author", func(q *db.Query, keyword string) *db.Query {
	return q.WhereEq("users.name", keyword)
})
```

`Filter` adds conditions of your own to every request, and turns off the global search unless you pass `true`:

```go
table.Filter(func(q *db.Query, req datatables.Request) *db.Query {
	return q.WhereEq("status", "published")
}, true)
```

`MinSearchLength(3)` answers a shorter global search with an error message the plugin shows.

### Sorting and paging

The plugin's `order[i][column]` and `order[i][dir]` sort by the columns the table accepts, in turn. `OrderByNullsLast` puts empty values last in both directions. `OrderColumn` sorts a column your own way, and a `nil` function ignores requests to sort by it. `Order` replaces the requested sorting altogether:

```go
table.OrderColumn("author", func(q *db.Query, dir db.Direction) *db.Query {
	return q.OrderByDirection("users.name", dir)
})
```

`start` and `length` pick the page. A `length` of `-1`, the plugin's "All", sends every row, and no page is larger than `Config.MaxLength`, 1000 unless `DATATABLES_MAX_LENGTH` says otherwise. `MaxLength(n)` changes it for one table, and `MaxLength(0)` removes it. `SkipPaging` sends every matching row.

`recordsTotal` and `recordsFiltered` are counted with `Count`, which handles grouped and distinct queries. `SetTotalRecords` and `SetFilteredRecords` set them instead, and `SkipTotalRecords` saves the first count on a large table by reporting the filtered count as the total.

### Shaping the rows

```go
datatables.Model(model.Query[Post]()).
	AddColumn("action", func(p Post) any {
		return fmt.Sprintf(`<a href="/posts/%d/edit">Edit</a>`, p.ID)
	}).
	EditColumn("created_at", func(p Post) any { return p.CreatedAt.Format("2006-01-02") }).
	EditColumn("author.name", func(p Post) any { return strings.ToUpper(p.Author.Name) }).
	FormatColumn("votes", func(value any, p Post) any { return fmt.Sprint(value, " votes") }).
	RemoveColumn("body").
	AddIndexColumn().
	RawColumns("action")
```

- `AddColumn` adds a key. A request can't search or sort by it unless `FilterColumn` or `OrderColumn` say how.
- `EditColumn` replaces a key, and a dot edits a nested key.
- `FormatColumn("votes", fn)` adds `votes_formatted`.
- `RemoveColumn` removes keys, and `Only` keeps only the keys you name.
- `AddIndexColumn` adds the row's number, counted across pages, as `DT_RowIndex`, or the key in `DATATABLES_INDEX_COLUMN`.

Every string in a row is HTML-escaped, nested ones too, so a title like `<script>` shows as text. That includes what your column functions return, whatever its Go type: a `*string`, a slice, a map, a struct, or a named string type. `RawColumns` lists the keys you build HTML for yourself; never list a key that holds a user's text. `EscapeColumns` escapes only the keys you name instead, with `"*"` for every key.

### Row attributes

```go
table.SetRowID("id").
	SetRowClassFunc(func(p Post) any {
		if p.Votes > 100 {
			return "popular"
		}
		return ""
	}).
	AddRowData("votes", func(p Post) any { return p.Votes }).
	AddRowAttr("data-url", func(p Post) any { return fmt.Sprintf("/posts/%d", p.ID) })
```

`SetRowID` and `SetRowClass` take a row's key, or a value used as it is when the row has no such key; `SetRowIDFunc` and `SetRowClassFunc` take functions. `SetRowData` and `SetRowAttr` replace all the keys at once.

### Extra keys

```go
table.With("currency", "EUR").
	WithQuery("total_votes", func(ctx context.Context, q *db.Query) (any, error) {
		return q.Sum[int64](ctx, "votes")
	})
```

`WithQuery` receives the query with the searches applied, before sorting and paging.

### Errors

When a query fails, `Make` answers as `DATATABLES_ERROR` says:

| `DATATABLES_ERROR` | `APP_DEBUG` on | `APP_DEBUG` off |
| --- | --- | --- |
| unset | JSON with the error's message, which the plugin shows | 500 |
| `throw` | 500 | 500 |
| a message | JSON with the message | JSON with the message |

The error is reported to your logs whenever the response is JSON.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `DATATABLES_MAX_LENGTH` | `1000` | The most rows of a page, and the page size of "All"; `0` for no limit |
| `DATATABLES_INDEX_COLUMN` | `DT_RowIndex` | The key of `AddIndexColumn` |
| `DATATABLES_ERROR` | | What a failed query answers, as above |
| `DATATABLES_SEARCH_*` | | The search settings above |

`datatables.New` takes functions that change the `datatables.Config` read from these variables, which is also where `RawColumns` and `Blacklist` are set for every table:

```go
datatables.New(func(cfg *datatables.Config) {
	cfg.RawColumns = []string{"action"}
})
```

## Testing

Send the plugin's parameters with your test client:

```go
v := url.Values{"draw": {"1"}, "start": {"0"}, "length": {"10"}, "search[value]": {"hello"}}
v.Set("columns[0][data]", "title")

client.Get("/posts/table?"+v.Encode()).AssertOK().AssertJSONPath("recordsFiltered", 1)
```

The package's own tests run against SQLite with `go test -race ./...`. To run them on PostgreSQL or MySQL, set `DATATABLES_TEST_DATABASE_URL`, such as `postgres://postgres:secret@localhost:5432/datatables?sslmode=disable`; CI runs them on all three.

## Differences from the Laravel package

- **Allowed columns:** the Laravel package searches and sorts by any column the browser names unless it is blacklisted, and checks the name's characters. Here a database table only uses the columns of `T`'s fields or the ones you declare, so a browser can't sort by a column the response hides or name a column of a joined table you didn't mean to expose.
- **Escaped search values:** `%`, `_`, and `!` in a search value match themselves, with `ESCAPE '!'`. The Laravel package passes them on as wildcards.
- **Maximum length:** 1000 rows by default instead of no limit, and a request without `length` gets the maximum, not 10.
- **Search words:** at most 10 words of a global search are used unless `MaxTerms` says otherwise, and a repeated column is searched once. PHP's `max_input_vars` bounds the Laravel package's requests; Go has no such limit.
- **Escaping:** every string a column function returns is escaped, nested ones and those in pointers, slices, maps, structs, and named string types too, since each value is turned into its JSON first.
- **Regex searches:** off unless turned on. When on, the global search honors `search[regex]` too, which the Laravel package's query engine ignores.
- **Raw columns:** none by default. The Laravel package's config makes `action` raw.
- **Content:** columns are Go functions of the row. Blade strings and views as column content are not ported, since Laravel Go views are Go templates.
- **Slices:** a slice is searched and sorted by its rows' JSON before added and edited columns, as database tables are, where the Laravel package's collection engine works on the processed rows. `FilterColumn` and `OrderColumn` work on slices too, as functions of the slice.
- **Row JSON:** rows are your struct's JSON, so `json` tags replace `makeHidden`, `makeVisible`, and `ignoreGetters`, and times keep Laravel Go's RFC 3339 format instead of `Y-m-d H:i:s`.
- **`WithQuery`:** receives the filtered query before sorting and paging; the Laravel package passes the query with the page applied.
- **`MinSearchLength`:** always answers with the message as JSON, whatever `DATATABLES_ERROR` says.
- **Nested raw columns:** a raw key also leaves the strings nested under it unescaped.
- **Not ported:** relationship columns such as `posts.author.name` resolved through eager loads (declare the joined column with `Column` instead), Scout search, SearchPanes, ColumnControl, the array mode of `make(false)`, the `addColumn` position argument, `editOnlySelectedColumns`, `orderColumn` with a raw SQL string (use a function), the `limit` callback, the debug output of queries and input, Fractal transformers, the paginator and API resource engines, and the separate html builder and buttons and export plugins. The Oracle and Firebird specifics don't apply, since Laravel Go supports PostgreSQL, MySQL, MariaDB, and SQLite.

## Contributing

Contributions are welcome, from bug reports to the features of the Laravel package that aren't ported yet. If you use the package and miss something, open an issue or send a pull request. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the checks.

## License

MIT. See [LICENSE.md](LICENSE.md).
