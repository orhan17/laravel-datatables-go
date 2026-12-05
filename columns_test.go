package datatables_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/web"

	datatables "github.com/orhan17/laravel-datatables-go"
)

func table(configure func(t *datatables.DataTable[Post, *db.Query])) handler {
	return func(r *web.Request) *web.Response {
		t := datatables.Query[Post](db.Table("posts").OrderBy("id"))
		configure(t)
		return t.Make(r)
	}
}

func TestAddedAndEditedColumns(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddColumn("action", func(p Post) any { return fmt.Sprintf("edit %d", p.ID) }).
			EditColumn("title", func(p Post) any { return strings.ToUpper(p.Title) }).
			EditColumn("meta.length", func(p Post) any { return len(p.Title) }).
			FormatColumn("votes", func(value any, p Post) any { return fmt.Sprintf("%v votes for %s", value, p.Title) }).
			RemoveColumn("body", "created_at", "updated_at")
	}))
	insert(t, client, "posts", db.Values{"title": "hello", "body": "b", "votes": 3})

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertExactJSON(map[string]any{
		"draw": 1, "recordsTotal": 1, "recordsFiltered": 1,
		"data": []any{map[string]any{
			"id": 1, "user_id": 0, "title": "HELLO", "votes": 3, "status": nil,
			"action": "edit 1", "meta": map[string]any{"length": 5}, "votes_formatted": "3 votes for hello",
		}},
	})
}

func TestAddedColumnsCantBeSearchedOrSortedByDefault(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddColumn("title", func(p Post) any { return "added" })
	}))
	insert(t, client, "posts", db.Values{"title": "b"}, db.Values{"title": "a"})

	res := get(t, client, with(params("title"), "search[value]", "zzz", "order[0][column]", "0", "order[0][dir]", "asc"))

	assertCounts(t, res, 2, 2)
	if res.Data[0]["id"] != float64(idOf(t, client, "posts", "title", "b")) {
		t.Fatalf("got %v first, want post 1, unsorted", res.Data[0])
	}
}

func TestOnlyKeepsTheNamedKeysAndTheRowKeys(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.Only("title", "missing", "nested.key").SetRowID("id").SetRowClassFunc(func(Post) any { return "" })
	}))
	insert(t, client, "posts", db.Values{"title": "a"})

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertExactJSON(map[string]any{
		"draw": 1, "recordsTotal": 1, "recordsFiltered": 1,
		"data": []any{map[string]any{"title": "a", "missing": nil, "nested": map[string]any{"key": nil}, "DT_RowId": idOf(t, client, "posts", "title", "a")}},
	})
}

func TestTheIndexColumnCountsFromTheStart(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddIndexColumn().Only("title")
	}))
	seedPosts(t, client, 5)

	res := get(t, client, with(params("title"), "start", "3", "length", "2"))

	if res.Data[0]["DT_RowIndex"] != float64(4) || res.Data[1]["DT_RowIndex"] != float64(5) {
		t.Fatalf("got %v, want rows 4 and 5", res.Data)
	}
}

func TestTheIndexColumnCanBeEditedAndRenamed(t *testing.T) {
	client := newAppWith(t, datatables.New(func(cfg *datatables.Config) { cfg.IndexColumn = "n" }), table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddIndexColumn().EditColumn("n", func(p Post) any { return fmt.Sprintf("#%d", p.ID) }).Only("title")
	}))
	seedPosts(t, client, 1)

	client.Get("/table?"+params("title").Encode()).AssertOK().AssertJSONPath("data.0.n", fmt.Sprintf("#%d", idOf(t, client, "posts", "title", "Post 1"))).AssertJSONMissingPath("data.0.DT_RowIndex")

	plain := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.EditColumn("DT_RowIndex", func(p Post) any { return "edited" })
	}))
	seedPosts(t, plain, 1)
	plain.Get("/table?"+params("title").Encode()).AssertOK().AssertJSONPath("data.0.DT_RowIndex", "edited")
}

func TestTheIndexColumnNameComesFromTheEnvironment(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddIndexColumn().Only("title")
	}), laraveltestEnv("DATATABLES_INDEX_COLUMN", "row"))
	seedPosts(t, client, 1)

	client.Get("/table?"+params("title").Encode()).AssertOK().AssertJSONPath("data.0.row", 1)
}

func TestStringsAreHTMLEscapedUnlessRaw(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddColumn("action", func(p Post) any { return `<a href="/posts/1">Edit</a>` }).
			AddColumn("tags", func(p Post) any { return []any{"<i>", map[string]any{"x": "<b>"}} }).
			Only("title", "body", "action", "tags", "votes")
	}))
	insert(t, client, "posts", db.Values{"title": `<script>alert('x') & "y"</script>`, "body": "<b>", "votes": 2})

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertJSON(map[string]any{"data": []any{map[string]any{
		"title":  "&lt;script&gt;alert(&#039;x&#039;) &amp; &quot;y&quot;&lt;/script&gt;",
		"body":   "&lt;b&gt;",
		"action": "&lt;a href=&quot;/posts/1&quot;&gt;Edit&lt;/a&gt;",
		"tags":   []any{"&lt;i&gt;", map[string]any{"x": "&lt;b&gt;"}},
		"votes":  2,
	}}})

	raw := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddColumn("action", func(p Post) any { return `<a href="/posts/1">Edit</a>` }).
			AddColumn("actions", func(p Post) any { return "<u>" }).
			AddColumn("tags", func(p Post) any { return []any{"<i>"} }).
			RawColumns("action", "tags").
			Only("title", "action", "actions", "tags")
	}))
	insert(t, raw, "posts", db.Values{"title": "<b>"})
	raw.Get("/table?" + params("title").Encode()).AssertOK().AssertJSON(map[string]any{"data": []any{map[string]any{
		"title": "&lt;b&gt;", "action": `<a href="/posts/1">Edit</a>`, "actions": "&lt;u&gt;", "tags": []any{"<i>"},
	}}})
}

func TestRawColumnsComeFromTheConfig(t *testing.T) {
	client := newAppWith(t, datatables.New(func(cfg *datatables.Config) { cfg.RawColumns = []string{"title"} }), table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.Only("title", "body")
	}))
	insert(t, client, "posts", db.Values{"title": "<b>", "body": "<i>"})

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertJSON(map[string]any{"data": []any{map[string]any{"title": "<b>", "body": "&lt;i&gt;"}}})
}

func TestEscapeColumnsEscapesOnlyThoseKeys(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.EscapeColumns("title", "nested").
			AddColumn("nested", func(p Post) any { return map[string]any{"a": "<a>"} }).
			Only("title", "body", "nested")
	}))
	insert(t, client, "posts", db.Values{"title": "<b>", "body": "<i>"})
	client.Get("/table?" + params("title").Encode()).AssertOK().AssertJSON(map[string]any{"data": []any{map[string]any{
		"title": "&lt;b&gt;", "body": "<i>", "nested": map[string]any{"a": "&lt;a&gt;"},
	}}})

	none := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.EscapeColumns().Only("title")
	}))
	insert(t, none, "posts", db.Values{"title": "<b>"})
	none.Get("/table?"+params("title").Encode()).AssertOK().AssertJSONPath("data.0.title", "<b>")

	all := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.EscapeColumns("*").RawColumns("body").Only("title", "body")
	}))
	insert(t, all, "posts", db.Values{"title": "<b>", "body": "<i>"})
	all.Get("/table?" + params("title").Encode()).AssertOK().AssertJSON(map[string]any{"data": []any{map[string]any{"title": "&lt;b&gt;", "body": "<i>"}}})
}

func TestRowIDClassDataAndAttributes(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.SetRowID("id").
			SetRowClass("highlight").
			SetRowData(map[string]func(Post) any{"votes": func(p Post) any { return p.Votes }}).
			AddRowData("title", func(p Post) any { return p.Title }).
			SetRowAttr(map[string]func(Post) any{"data-x": func(p Post) any { return "<x>" }}).
			AddRowAttr("align", func(Post) any { return "center" }).
			Only("title")
	}))
	insert(t, client, "posts", db.Values{"title": "a", "votes": 7})

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertExactJSON(map[string]any{
		"draw": 1, "recordsTotal": 1, "recordsFiltered": 1,
		"data": []any{map[string]any{
			"title":       "a",
			"DT_RowId":    idOf(t, client, "posts", "title", "a"),
			"DT_RowClass": "highlight",
			"DT_RowData":  map[string]any{"votes": 7, "title": "a"},
			"DT_RowAttr":  map[string]any{"data-x": "&lt;x&gt;", "align": "center"},
		}},
	})
}

func TestRowValuesFromFunctionsAndEmptyColumns(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.SetRowIDFunc(func(p Post) any { return fmt.Sprintf("post-%d", p.ID) }).
			SetRowClassFunc(func(p Post) any { return "votes-" + fmt.Sprint(p.Votes) }).
			Only("title")
	}))
	insert(t, client, "posts", db.Values{"title": "a", "votes": 2})
	client.Get("/table?"+params("title").Encode()).AssertOK().
		AssertJSONPath("data.0.DT_RowId", fmt.Sprintf("post-%d", idOf(t, client, "posts", "title", "a"))).
		AssertJSONPath("data.0.DT_RowClass", "votes-2")

	// A key that is empty, zero, or "0" isn't used, so the template is.
	empty := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.SetRowID("votes").SetRowClass("status").AddRowData("x", func(Post) any { return 1 }).Only("title")
	}))
	insert(t, empty, "posts", db.Values{"title": "0", "votes": 0})
	empty.Get("/table?"+params("title").Encode()).AssertOK().
		AssertJSONPath("data.0.DT_RowId", "votes").
		AssertJSONPath("data.0.DT_RowClass", "status")

	titled := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.SetRowID("title").SetRowClass("body").Only("votes")
	}))
	insert(t, titled, "posts", db.Values{"title": "0", "body": "x"}, db.Values{"title": "", "body": "y"}, db.Values{"title": "t", "body": "z"})
	titled.Get("/table?"+params("votes").Encode()).AssertOK().
		AssertJSONPath("data.0.DT_RowId", "title").
		AssertJSONPath("data.1.DT_RowId", "title").
		AssertJSONPath("data.2.DT_RowId", "t").
		AssertJSONPath("data.0.DT_RowClass", "x")
}

func TestWithAddsKeysToTheResponse(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.With("currency", "EUR").
			With("draw", 99).
			WithQuery("votes", func(ctx context.Context, q *db.Query) (any, error) {
				return q.Sum[int64](ctx, "votes")
			})
	}))
	seedPosts(t, client, 12)

	res := client.Get("/table?" + with(params("title"), "search[value]", "Post 1", "length", "1").Encode()).AssertOK()

	res.AssertJSONPath("currency", "EUR").AssertJSONPath("draw", 99).AssertJSONPath("votes", 1+10+11+12)
}

var errNoSums = errors.New("no sums today")

func TestAFailingWithQueryFailsTheTable(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.WithQuery("broken", func(ctx context.Context, q *db.Query) (any, error) {
			return nil, errNoSums
		})
	}))

	client.Get("/table?"+params("title").Encode()).AssertOK().AssertJSONPath("error", "Exception Message:\n\nno sums today").AssertJSONMissingPath("broken")
	client.AssertReported(errNoSums)
}

func TestFilterAddsConditionsAndTurnsOffTheGlobalSearch(t *testing.T) {
	onlyTwo := func(q *db.Query, req datatables.Request) *db.Query {
		return q.WhereIn("votes", []int{2, 3})
	}
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) { t.Filter(onlyTwo, false) }))
	seedPosts(t, client, 3)

	res := get(t, client, with(params("title"), "search[value]", "Post 2"))
	assertCounts(t, res, 3, 2)
	assertTitles(t, res, "Post 2", "Post 3")

	both := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) { t.Filter(onlyTwo, true) }))
	seedPosts(t, both, 3)
	res = get(t, both, with(params("title"), "search[value]", "Post 2"))
	assertCounts(t, res, 3, 1)

	res = get(t, both, params("title"))
	assertCounts(t, res, 3, 2)
}

func TestFilterColumnSaysHowToSearchAColumn(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.AddColumn("popularity", func(p Post) any { return p.Votes }).
			FilterColumn("popularity", func(q *db.Query, keyword string) *db.Query {
				return q.WhereGe("votes", keyword)
			})
	}))
	seedPosts(t, client, 5)

	res := get(t, client, with(params("title", "popularity"), "columns[1][search][value]", "4"))
	assertCounts(t, res, 5, 2)
	assertTitles(t, res, "Post 4", "Post 5")

	// In the global search, a filter column is joined with or.
	res = get(t, client, with(params("title", "popularity"), "search[value]", "5"))
	assertTitles(t, res, "Post 5")
	res = get(t, client, with(params("title", "popularity"), "search[value]", "1"))
	assertTitles(t, res, "Post 1", "Post 2", "Post 3", "Post 4", "Post 5")
}

func TestFilterColumnWorksForBlacklistedColumns(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.Blacklist("title").FilterColumn("title", func(q *db.Query, keyword string) *db.Query {
			return q.WhereEq("title", keyword)
		})
	}))
	seedPosts(t, client, 3)

	assertTitles(t, get(t, client, with(params("title"), "columns[0][search][value]", "Post 2")), "Post 2")
}

func TestOrderColumnSaysHowToSortAColumn(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).
			OrderColumn("title", func(q *db.Query, dir db.Direction) *db.Query {
				return q.OrderByDirection("votes", dir)
			}).
			OrderColumn("body", nil).
			Make(r)
	})
	insert(t, client, "posts",
		db.Values{"title": "a", "body": "2", "votes": 2},
		db.Values{"title": "b", "body": "1", "votes": 1},
		db.Values{"title": "c", "body": "3", "votes": 3},
	)

	assertTitles(t, get(t, client, with(params("title"), "order[0][column]", "0", "order[0][dir]", "asc")), "b", "a", "c")
	assertTitles(t, get(t, client, with(params("title"), "order[0][column]", "0", "order[0][dir]", "desc")), "c", "a", "b")
	assertTitles(t, get(t, client, with(params("body"), "order[0][column]", "0", "order[0][dir]", "desc")), "a", "b", "c")
}

func TestOrderReplacesTheRequestedSorting(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).
			Order(func(q *db.Query, req datatables.Request) *db.Query { return q.OrderByDesc("votes") }).
			Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "a", "votes": 1}, db.Values{"title": "b", "votes": 2})

	assertTitles(t, get(t, client, with(params("title"), "order[0][column]", "0", "order[0][dir]", "asc")), "b", "a")
}

func TestNullsSortLast(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).OrderByNullsLast().Make(r)
	})
	insert(t, client, "posts",
		db.Values{"title": "none", "status": nil},
		db.Values{"title": "b", "status": "b"},
		db.Values{"title": "a", "status": "a"},
	)

	assertTitles(t, get(t, client, with(params("status"), "order[0][column]", "0", "order[0][dir]", "asc")), "a", "b", "none")
	assertTitles(t, get(t, client, with(params("status"), "order[0][column]", "0", "order[0][dir]", "desc")), "b", "a", "none")
}

func TestTheCountsCanBeSetOrSkipped(t *testing.T) {
	set := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) {
		t.SetTotalRecords(100).SetFilteredRecords(50)
	}))
	seedPosts(t, set, 3)
	assertCounts(t, get(t, set, params("title")), 100, 50)
	assertCounts(t, get(t, set, with(params("title"), "search[value]", "Post 1")), 100, 50)

	total := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) { t.SetTotalRecords(100) }))
	seedPosts(t, total, 3)
	assertCounts(t, get(t, total, params("title")), 100, 100)
	assertCounts(t, get(t, total, with(params("title"), "search[value]", "Post 1")), 100, 1)

	skipped := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) { t.SkipTotalRecords() }))
	seedPosts(t, skipped, 3)
	assertCounts(t, get(t, skipped, params("title")), 3, 3)
	assertCounts(t, get(t, skipped, with(params("title"), "search[value]", "Post 1")), 1, 1)
}

func TestSkipPagingSendsEveryMatchingRow(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) { t.SkipPaging() }))
	seedPosts(t, client, 15)

	if res := get(t, client, with(params("title"), "start", "10", "length", "2")); len(res.Data) != 15 {
		t.Fatalf("got %d rows, want 15", len(res.Data))
	}
}

func TestAShortSearchIsRefused(t *testing.T) {
	client := newApp(t, table(func(t *datatables.DataTable[Post, *db.Query]) { t.MinSearchLength(3) }))
	seedPosts(t, client, 2)

	res := get(t, client, with(params("title"), "search[value]", "ab"))
	if res.Error != "Please enter at least 3 characters to search." || len(res.Data) != 0 {
		t.Fatalf("got %+v, want the error", res)
	}
	assertCounts(t, res, 0, 0)
	assertCounts(t, get(t, client, with(params("title"), "search[value]", "abc")), 2, 0)
	assertCounts(t, get(t, client, with(params("title"), "search[value]", "äöü")), 2, 0)
	assertCounts(t, get(t, client, params("title")), 2, 2)
}

func broken(r *web.Request) *web.Response {
	return datatables.Query[Post](db.Table("missing_table")).Make(r)
}

func TestAFailedQueryShowsItsMessageInDebugMode(t *testing.T) {
	client := newApp(t, broken)

	res := get(t, client, with(params("title"), "draw", "4"))

	if res.Draw != 4 || !strings.HasPrefix(res.Error, "Exception Message:\n\n") || !strings.Contains(res.Error, "missing_table") {
		t.Fatalf("got %+v, want the error's message", res)
	}
}

func TestAFailedQueryAnswers500OutsideDebugMode(t *testing.T) {
	client := newApp(t, broken, laraveltestEnv("APP_DEBUG", "false"))

	client.Get("/table?" + params("title").Encode()).AssertInternalServerError()
}

func TestAFailedQueryShowsTheConfiguredMessage(t *testing.T) {
	client := newApp(t, broken, laraveltestEnv("APP_DEBUG", "false"), laraveltestEnv("DATATABLES_ERROR", "Something went wrong."))

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertExactJSON(map[string]any{
		"draw": 1, "recordsTotal": 0, "recordsFiltered": 0, "data": []any{}, "error": "Something went wrong.",
	})
}

func TestAFailedQueryAnswers500WhenConfiguredToThrow(t *testing.T) {
	client := newApp(t, broken, laraveltestEnv("DATATABLES_ERROR", "throw"))

	client.Get("/table?" + params("title").Encode()).AssertInternalServerError()
}

func TestAFailureAfterCountingKeepsTheTotal(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).
			Order(func(q *db.Query, _ datatables.Request) *db.Query { return q.OrderByRaw("no_such_column") }).
			With("kept", true).
			Make(r)
	})
	seedPosts(t, client, 2)

	client.Get("/table?"+params("title").Encode()).AssertOK().
		AssertJSONPath("recordsTotal", 2).
		AssertJSONPath("recordsFiltered", 0).
		AssertJSONCount("data", 0).
		AssertJSONMissingPath("kept")
}
