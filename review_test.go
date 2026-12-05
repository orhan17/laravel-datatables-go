package datatables_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/web"

	datatables "github.com/orhan17/laravel-datatables-go"
)

const xss = `<img src=x onerror=alert(1)>`

const escaped = `&lt;img src=x onerror=alert(1)&gt;`

type status string

type owner struct {
	Name string `json:"name"`
}

type item struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func TestEveryStringAColumnFunctionReturnsIsEscaped(t *testing.T) {
	text := xss
	table := datatables.Slice([]item{{ID: 1, Name: "a"}}).
		AddColumn("pointer", func(item) any { return &text }).
		AddColumn("list", func(item) any { return []string{xss} }).
		AddColumn("map", func(item) any { return map[string]string{"k": xss} }).
		AddColumn("struct", func(item) any { return owner{Name: xss} }).
		AddColumn("named", func(item) any { return status(xss) }).
		AddColumn("raw", func(item) any { return &text }).
		EditColumn("name", func(item) any { return []any{owner{Name: xss}} }).
		AddRowAttr("title", func(item) any { return []string{xss} }).
		SetRowClassFunc(func(item) any { return status(xss) }).
		RawColumns("raw")

	res, err := table.Result(context.Background(), datatables.Request{Draw: 1, Length: 10})
	if err != nil {
		t.Fatal(err)
	}
	// Encoded as a browser's JSON.parse reads it, without \u003c escapes.
	var buf strings.Builder
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(res.Data); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if n := strings.Count(got, "onerror=alert(1)>"); n != 1 {
		t.Errorf("want only the raw column unescaped, found %d unescaped values in %s", n, got)
	}
	if n := strings.Count(got, escaped); n != 8 {
		t.Errorf("want 8 escaped values, found %d in %s", n, got)
	}
	if res.Data[0]["id"] == nil || fmt.Sprint(res.Data[0]["id"]) != "1" {
		t.Errorf("the row's own fields changed: %v", res.Data[0])
	}
}

func TestAColumnFunctionsValueThatJSONRefusesIsAnError(t *testing.T) {
	table := datatables.Slice([]item{{ID: 1}}).AddColumn("ch", func(item) any { return make(chan int) })

	if _, err := table.Result(context.Background(), datatables.Request{Draw: 1, Length: 10}); err == nil {
		t.Error("want an error for a value JSON can't encode")
	}
}

// searchColumns is a request that searches globally for value over the
// column name listed n times.
func searchColumns(name string, n int, value string) datatables.Request {
	req := datatables.Request{Draw: 1, Length: 10, Search: datatables.Search{Value: value}}
	for range n {
		req.Columns = append(req.Columns, datatables.Column{Data: name, Searchable: true, Orderable: true})
	}

	return req
}

func TestARepeatedColumnIsSearchedOnce(t *testing.T) {
	calls := 0
	table := datatables.Slice([]item{{ID: 1, Name: "a"}}).
		FilterColumn("name", func(rows []item, keyword string) []item {
			calls++
			return nil
		})

	if _, err := table.Result(context.Background(), searchColumns("name", 50, "zzz")); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("the filter ran %d times for one row and one word, want 1", calls)
	}
}

func TestTheGlobalSearchUsesAtMostMaxTermsWords(t *testing.T) {
	var keywords []string
	filter := func(rows []item, keyword string) []item {
		keywords = append(keywords, keyword)
		return rows
	}
	words := make([]string, 30)
	for i := range words {
		words[i] = fmt.Sprintf("w%d", i)
	}

	table := datatables.Slice([]item{{ID: 1}}).FilterColumn("name", filter)
	if _, err := table.Result(context.Background(), searchColumns("name", 1, strings.Join(words, " "))); err != nil {
		t.Fatal(err)
	}
	if len(keywords) != 10 || keywords[0] != "w0" || keywords[9] != "w9" {
		t.Errorf("searched for %v, want the first 10 words", keywords)
	}

	keywords = nil
	table = datatables.Slice([]item{{ID: 1}}).FilterColumn("name", filter).
		Configure(func(cfg *datatables.Config) { cfg.Search.MaxTerms = 0 })
	if _, err := table.Result(context.Background(), searchColumns("name", 1, strings.Join(words, " "))); err != nil {
		t.Fatal(err)
	}
	if len(keywords) != 30 {
		t.Errorf("searched for %d words with no limit, want 30", len(keywords))
	}
}

func TestTheMaxTermsComeFromTheEnvironment(t *testing.T) {
	pkg := datatables.New()
	newAppWith(t, pkg, posts, laraveltestEnv("DATATABLES_SEARCH_MAX_TERMS", "3"))
	if got := pkg.Config().Search.MaxTerms; got != 3 {
		t.Errorf("MaxTerms = %d, want 3", got)
	}

	pkg = datatables.New()
	newAppWith(t, pkg, posts)
	if got := pkg.Config().Search.MaxTerms; got != 10 {
		t.Errorf("MaxTerms = %d, want 10 unless set", got)
	}

	_, err := laravel.New(laravel.Options{
		Config:   laraveltest.Config(),
		Env:      config.NewEnv(map[string]string{"DATATABLES_SEARCH_MAX_TERMS": "-1"}),
		Packages: []laravel.Package{datatables.New()},
	})
	if err == nil || !strings.Contains(err.Error(), "DATATABLES_SEARCH_MAX_TERMS") {
		t.Errorf("want a negative max terms refused, got %v", err)
	}
}

// filteredBy returns recordsFiltered for a search of column by value.
func filteredBy(t *testing.T, table *datatables.DataTable[item, []item], column, value string) int {
	t.Helper()

	req := datatables.Request{Draw: 1, Length: 10, Columns: []datatables.Column{
		{Data: "name", Searchable: true, Orderable: true},
		{Data: column, Searchable: true, Orderable: true, Search: datatables.Search{Value: value}},
	}}
	res, err := table.Result(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}

	return res.RecordsFiltered
}

func TestARemovedColumnCantBeSearchedInASlice(t *testing.T) {
	rows := []item{{ID: 1, Name: "a", Email: "ceo@example.com"}, {ID: 2, Name: "b", Email: "dev@example.com"}}

	removed := datatables.Slice(rows).RemoveColumn("email")
	if got := filteredBy(t, removed, "email", "ceo"); got != 2 {
		t.Errorf("a search of the removed email kept %d rows, want it ignored (2)", got)
	}
	only := datatables.Slice(rows).Only("id", "name")
	if got := filteredBy(t, only, "email", "ceo"); got != 2 {
		t.Errorf("a search of email outside Only kept %d rows, want it ignored (2)", got)
	}
	if got := filteredBy(t, only, "name", "a"); got != 1 {
		t.Errorf("a search of name inside Only kept %d rows, want 1", got)
	}

	// A declared column stays searchable, removed or not.
	declared := datatables.Slice(rows).Columns("name", "email").RemoveColumn("email")
	if got := filteredBy(t, declared, "email", "ceo"); got != 1 {
		t.Errorf("a search of the declared email kept %d rows, want 1", got)
	}
}

func TestARemovedColumnCantBeSearchedOrSortedInAQuery(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[User](db.Table("users").OrderBy("id")).RemoveColumn("email").Make(r)
	})
	insert(t, client, "users",
		db.Values{"name": "a", "email": "z-ceo@example.com"},
		db.Values{"name": "b", "email": "a-dev@example.com"})

	res := get(t, client, with(params("name", "email"), "columns[1][search][value]", "ceo"))
	assertCounts(t, res, 2, 2)

	res = get(t, client, with(params("name", "email"), "order[0][column]", "1", "order[0][dir]", "asc"))
	if len(res.Data) != 2 || res.Data[0]["name"] != "a" {
		t.Errorf("sorted by the removed email: %v", res.Data)
	}
}

func TestTheBlacklistAppliesToTheDatabaseColumn(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[User](db.Table("users").OrderBy("id")).
			Columns("users.name", "users.password").
			Column("pw", "password").
			Make(r)
	})
	insert(t, client, "users",
		db.Values{"name": "a", "email": "a@example.com", "password": "$2y$10$a"},
		db.Values{"name": "b", "email": "b@example.com", "password": "$2y$10$b"})

	for _, column := range []string{"users.password", "pw"} {
		res := get(t, client, with(params("users.name", column), "columns[1][search][value]", "$2y$10$a"))
		assertCounts(t, res, 2, 2)
	}
}

func TestAQueryOutsideTheAppsContextFailsWithAnError(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 3)
	conn := db.From(client.Context())

	req := searchColumns("title", 1, "Post")
	_, err := datatables.Query[Post](db.Table("posts").On(conn)).Result(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "Context") {
		t.Errorf("want an error that says to pass the connection's context, got %v", err)
	}

	res, err := datatables.Query[Post](db.Table("posts").On(conn)).Result(conn.Context(context.Background()), req)
	if err != nil || res.RecordsFiltered != 3 {
		t.Errorf("with conn.Context: %v, %v", res, err)
	}
}

func TestARepeatedColumnSearchRunsOnce(t *testing.T) {
	calls := 0
	table := datatables.Slice([]item{{ID: 1, Name: "a"}}).
		FilterColumn("name", func(rows []item, keyword string) []item {
			calls++
			return rows
		})
	req := searchColumns("name", 50, "")
	for i := range req.Columns {
		req.Columns[i].Search.Value = fmt.Sprintf("v%d", i)
	}

	if _, err := table.Result(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("the column's filter ran %d times, want 1", calls)
	}
}
