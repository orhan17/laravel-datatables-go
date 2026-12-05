package datatables_test

import (
	"net/url"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/web"

	datatables "github.com/orhan17/laravel-datatables-go"
)

func posts(r *web.Request) *web.Response {
	return datatables.Query[Post](db.Table("posts").OrderBy("id")).Make(r)
}

func TestAnswersWithTheFirstPageAndTheCounts(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 25)

	res := get(t, client, with(params("id", "title"), "draw", "7"))

	if res.Draw != 7 {
		t.Errorf("got draw %d, want 7", res.Draw)
	}
	assertCounts(t, res, 25, 25)
	assertTitles(t, res, "Post 1", "Post 2", "Post 3", "Post 4", "Post 5", "Post 6", "Post 7", "Post 8", "Post 9", "Post 10")
	if res.Data[0]["votes"] != float64(1) || res.Data[0]["user_id"] != float64(1) {
		t.Errorf("got row %v, want every field of the post", res.Data[0])
	}
}

func TestPagesWithStartAndLength(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 25)

	res := get(t, client, with(params("title"), "start", "20", "length", "3"))

	assertCounts(t, res, 25, 25)
	assertTitles(t, res, "Post 21", "Post 22", "Post 23")
}

func TestAnEmptyTableAnswersWithAnEmptyList(t *testing.T) {
	client := newApp(t, posts)

	client.Get("/table?" + params("title").Encode()).AssertOK().AssertJSON(map[string]any{
		"draw": 1, "recordsTotal": 0, "recordsFiltered": 0, "data": []any{},
	})
}

func TestALengthOfMinusOneSendsEveryRowUpToTheMaximum(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 15)

	if res := get(t, client, with(params("title"), "length", "-1")); len(res.Data) != 15 {
		t.Fatalf("got %d rows, want all 15", len(res.Data))
	}

	capped := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).MaxLength(4).Make(r)
	})
	seedPosts(t, capped, 15)
	assertTitles(t, get(t, capped, with(params("title"), "length", "-1")), "Post 1", "Post 2", "Post 3", "Post 4")
	assertTitles(t, get(t, capped, with(params("title"), "length", "500", "start", "12")), "Post 13", "Post 14", "Post 15")
	assertTitles(t, get(t, capped, with(params("title"), "length", "2")), "Post 1", "Post 2")
	assertTitles(t, get(t, capped, with(params("title"), "length", "4")), "Post 1", "Post 2", "Post 3", "Post 4")
}

func TestTheMaximumLengthComesFromTheEnvironment(t *testing.T) {
	client := newApp(t, posts, laraveltestEnv("DATATABLES_MAX_LENGTH", "2"))
	seedPosts(t, client, 5)

	assertTitles(t, get(t, client, with(params("title"), "length", "100")), "Post 1", "Post 2")
}

func TestNoMaximumLengthSendsEveryRow(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).MaxLength(0).Make(r)
	})
	seedPosts(t, client, 12)

	if res := get(t, client, with(params("title"), "length", "-1", "start", "3")); len(res.Data) != 12 {
		t.Fatalf("got %d rows, want all 12 from the first", len(res.Data))
	}
	if res := get(t, client, with(params("title"), "length", "11")); len(res.Data) != 11 {
		t.Fatalf("got %d rows, want 11", len(res.Data))
	}
}

func TestTheGlobalSearchMatchesAnySearchableColumnIgnoringCase(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts",
		db.Values{"title": "Hello world", "body": "first"},
		db.Values{"title": "Second", "body": "says HELLO"},
		db.Values{"title": "Third", "body": "nothing"},
	)

	res := get(t, client, with(params("title", "body"), "search[value]", "hello"))

	assertCounts(t, res, 3, 2)
	assertTitles(t, res, "Hello world", "Second")
}

func TestTheGlobalSearchSkipsColumnsThatArentSearchable(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts",
		db.Values{"title": "Apple", "body": "pear"},
		db.Values{"title": "Pear", "body": "apple"},
	)

	res := get(t, client, with(params("title", "body"), "search[value]", "apple", "columns[1][searchable]", "false"))

	assertTitles(t, res, "Apple")
}

func TestEveryWordOfTheGlobalSearchMustMatch(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts",
		db.Values{"title": "red apple", "body": ""},
		db.Values{"title": "red", "body": "apple"},
		db.Values{"title": "green apple", "body": ""},
		db.Values{"title": "apple red", "body": ""},
	)

	res := get(t, client, with(params("title", "body"), "search[value]", "  red \t apple "))

	assertCounts(t, res, 4, 3)
	assertTitles(t, res, "red apple", "red", "apple red")
}

func TestWithoutMultiTermTheGlobalSearchIsOnePhrase(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).MultiTerm(false).Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "red apple"}, db.Values{"title": "apple red"})

	assertTitles(t, get(t, client, with(params("title"), "search[value]", "red apple")), "red apple")
}

func TestSearchValuesMatchPercentAndUnderscoreLiterally(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts",
		db.Values{"title": "100% cotton"},
		db.Values{"title": "100 cotton"},
		db.Values{"title": "snake_case"},
		db.Values{"title": "snakeXcase"},
		db.Values{"title": "wow!"},
		db.Values{"title": "wow"},
		db.Values{"title": `back\slash`},
	)

	assertTitles(t, get(t, client, with(params("title"), "search[value]", "0%")), "100% cotton")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "e_c")), "snake_case")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "w!")), "wow!")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", `k\s`)), `back\slash`)
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "%")), "100% cotton")
}

func TestSearchValuesAreBoundParameters(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 3)

	res := get(t, client, with(params("title"), "search[value]", "' or 1=1 --"))
	assertCounts(t, res, 3, 0)
	res = get(t, client, with(params("title"), "columns[0][search][value]", "x') or ('1'='1"))
	assertCounts(t, res, 3, 0)
}

func TestAColumnSearchNarrowsByThatColumn(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts",
		db.Values{"title": "alpha", "body": "beta"},
		db.Values{"title": "beta", "body": "alpha"},
		db.Values{"title": "alpha beta", "body": "gamma"},
	)

	res := get(t, client, with(params("title", "body"), "columns[0][search][value]", "ALPHA", "columns[1][search][value]", "ta"))
	assertCounts(t, res, 3, 1)
	assertTitles(t, res, "alpha")

	res = get(t, client, with(params("title", "body"), "columns[0][search][value]", "alpha beta"))
	assertTitles(t, res, "alpha beta")

	res = get(t, client, with(params("title", "body"), "columns[0][search][value]", "alpha", "columns[0][searchable]", "false"))
	assertCounts(t, res, 3, 3)
}

func TestTheGlobalAndColumnSearchesCombine(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts",
		db.Values{"title": "alpha", "body": "one"},
		db.Values{"title": "alpha", "body": "two"},
		db.Values{"title": "beta", "body": "one"},
	)

	res := get(t, client, with(params("title", "body"), "search[value]", "one", "columns[0][search][value]", "alp"))

	assertCounts(t, res, 3, 1)
	if res.Data[0]["body"] != "one" {
		t.Fatalf("got %v, want the alpha post with body one", res.Data[0])
	}
}

func TestSmartOffMatchesTheWholeValue(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).Smart(false).Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "Apple"}, db.Values{"title": "Apple pie"})

	assertTitles(t, get(t, client, with(params("title"), "search[value]", "apple")), "Apple")
}

func TestStartsWithMatchesTheStartOfAColumn(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).StartsWithSearch(true).Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "apple pie"}, db.Values{"title": "pie of apple"}, db.Values{"title": "a_ple"})

	assertTitles(t, get(t, client, with(params("title"), "search[value]", "apple")), "apple pie")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "a_p")), "a_ple")
}

func TestWildcardsLetCharactersComeBetween(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).
			Configure(func(cfg *datatables.Config) { cfg.Search.UseWildcards = true }).
			Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "a big cat"}, db.Values{"title": "cab"}, db.Values{"title": "a%c"})

	assertTitles(t, get(t, client, with(params("title"), "search[value]", "abc")), "a big cat")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "%c")), "a%c")
}

func TestCaseSensitiveSearchesKeepTheCase(t *testing.T) {
	// SQLite's like ignores the case of ASCII letters either way, so this
	// checks the parameter: a lowercased value would match "ÄPFEL" no more.
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).
			Configure(func(cfg *datatables.Config) { cfg.Search.CaseInsensitive = false }).
			Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "ÄPFEL"}, db.Values{"title": "äpfel"})

	assertTitles(t, get(t, client, with(params("title"), "search[value]", "ÄPF")), "ÄPFEL")
}

func TestSortsByTheRequestedColumns(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).Make(r)
	})
	insert(t, client, "posts",
		db.Values{"title": "b", "votes": 1},
		db.Values{"title": "a", "votes": 2},
		db.Values{"title": "c", "votes": 2},
	)

	assertTitles(t, get(t, client, with(params("title", "votes"), "order[0][column]", "0", "order[0][dir]", "asc")), "a", "b", "c")
	assertTitles(t, get(t, client, with(params("title", "votes"), "order[0][column]", "0", "order[0][dir]", "DESC")), "c", "b", "a")
	assertTitles(t, get(t, client, with(params("title", "votes"),
		"order[0][column]", "1", "order[0][dir]", "desc",
		"order[1][column]", "0", "order[1][dir]", "desc",
	)), "c", "a", "b")
}

func TestColumnsThatArentOrderableAreNotSorted(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "b"}, db.Values{"title": "a"})

	assertTitles(t, get(t, client, with(params("title"), "order[0][column]", "0", "order[0][dir]", "asc", "columns[0][orderable]", "false")), "b", "a")
}

func TestUnknownAndInjectedColumnsAreIgnored(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts", db.Values{"title": "b", "body": "x"}, db.Values{"title": "a", "body": "y"})

	attacks := []string{
		"title desc, (select 1)",
		`title" or 1=1 --`,
		"title; drop table posts",
		"(select password from users)",
		"posts.title",
		"nope",
	}
	for _, attack := range attacks {
		v := with(params(attack), "search[value]", "b", "columns[0][search][value]", "zzz", "order[0][column]", "0", "order[0][dir]", "desc")
		res := get(t, client, v)
		assertCounts(t, res, 2, 2)
		assertTitles(t, res, "b", "a")

		v = with(params("title"), "columns[0][name]", attack, "search[value]", "b", "order[0][column]", "0")
		assertCounts(t, get(t, client, v), 2, 2)
	}
	client.AssertDatabaseCount("posts", 2)
}

func TestHiddenAndBlacklistedFieldsCantBeSearched(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[User](db.Table("users").OrderBy("id")).Make(r)
	})
	insert(t, client, "users",
		db.Values{"name": "Taylor", "email": "t@example.com", "password": "secret-hash"},
		db.Values{"name": "Jess", "email": "j@example.com", "password": "other"},
	)

	res := get(t, client, with(params("name", "password"), "search[value]", "secret"))
	assertCounts(t, res, 2, 0)
	res = get(t, client, with(params("name", "password"), "columns[1][search][value]", "secret"))
	assertCounts(t, res, 2, 2)
	if _, leaked := res.Data[0]["password"]; leaked {
		t.Fatalf("got %v, want no password", res.Data[0])
	}

	declared := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[User](db.Table("users").OrderBy("id")).Columns("name", "password").Make(r)
	})
	insert(t, declared, "users", db.Values{"name": "Taylor", "email": "t@example.com", "password": "secret-hash"})
	assertCounts(t, get(t, declared, with(params("password"), "search[value]", "zzz")), 1, 1)

	blacklisted := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[User](db.Table("users").OrderBy("id")).Blacklist("email").Make(r)
	})
	insert(t, blacklisted, "users", db.Values{"name": "Taylor", "email": "t@example.com"})
	assertCounts(t, get(t, blacklisted, with(params("email"), "search[value]", "zzz")), 1, 1)
	assertCounts(t, get(t, blacklisted, with(params("name"), "search[value]", "zzz")), 1, 0)
}

func TestTheBlacklistComesFromTheConfig(t *testing.T) {
	client := newAppWith(t, datatables.New(func(cfg *datatables.Config) { cfg.Blacklist = []string{"body"} }), posts)
	insert(t, client, "posts", db.Values{"title": "a", "body": "x"})

	assertCounts(t, get(t, client, with(params("body"), "search[value]", "zzz")), 1, 1)
	assertCounts(t, get(t, client, with(params("title"), "search[value]", "zzz")), 1, 0)
}

func TestDeclaredColumnsReplaceTheFields(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		q := db.Table("posts").Join("users", "users.id", "=", "posts.user_id").
			Select("posts.id", "posts.title", "users.name as author")
		return datatables.Query[AuthoredPost](q).
			Column("author", "users.name").
			Column("title", "posts.title").
			Make(r)
	})
	insert(t, client, "users", db.Values{"name": "Taylor", "email": "t"}, db.Values{"name": "Abigail", "email": "a"})
	taylor, abigail := idOf(t, client, "users", "name", "Taylor"), idOf(t, client, "users", "name", "Abigail")
	insert(t, client, "posts",
		db.Values{"user_id": taylor, "title": "one"},
		db.Values{"user_id": abigail, "title": "two"},
		db.Values{"user_id": taylor, "title": "three"},
	)

	res := get(t, client, with(params("title", "author", "id"), "search[value]", "tay", "order[0][column]", "0", "order[0][dir]", "desc"))
	assertCounts(t, res, 3, 2)
	assertTitles(t, res, "three", "one")
	if res.Data[0]["author"] != "Taylor" {
		t.Fatalf("got %v, want the author", res.Data[0])
	}

	// id isn't declared, so it can't be searched or sorted.
	res = get(t, client, with(params("id", "title"), "columns[0][search][value]", "2", "order[0][column]", "0", "order[0][dir]", "desc", "order[1][column]", "1", "order[1][dir]", "asc"))
	assertCounts(t, res, 3, 3)
	assertTitles(t, res, "one", "three", "two")
}

func TestTheNameOfAColumnTakesThePlaceOfItsData(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).Column("headline", "title").Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "apple", "body": "pear"}, db.Values{"title": "pear", "body": "apple"})

	res := get(t, client, with(params("body"), "columns[0][name]", "headline", "search[value]", "apple"))

	assertTitles(t, res, "apple")
}

func TestAColumnThatIsntANameFailsTheTable(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).Column("x", "title); drop table posts; --").Make(r)
	}, laraveltestEnv("APP_DEBUG", "true"))

	res := client.Get("/table?" + params("x").Encode()).AssertOK().JSON[response]()
	if res.Error == "" || len(res.Data) != 0 {
		t.Fatalf("got %+v, want an error", res)
	}
	client.AssertDatabaseCount("posts", 0)
}

func TestPostedFormsAndJSONAreRead(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts")).Make(r)
	})
	seedPosts(t, client, 12)

	res := client.Post("/api/table", with(params("title"), "draw", "3", "start", "10", "search[value]", "Post 1")).AssertOK().JSON[response]()
	if res.Draw != 3 {
		t.Fatalf("got draw %d, want 3", res.Draw)
	}
	assertCounts(t, res, 12, 4)
	assertTitles(t, res)

	res = client.PostJSON("/api/table", map[string]any{
		"draw": 4, "start": 0, "length": 2,
		"search":  map[string]any{"value": "Post 1", "regex": false},
		"columns": []any{map[string]any{"data": "title", "searchable": true, "orderable": true}},
		"order":   []any{map[string]any{"column": 0, "dir": "desc"}},
	}).AssertOK().JSON[response]()
	if res.Draw != 4 {
		t.Fatalf("got draw %d, want 4", res.Draw)
	}
	assertCounts(t, res, 12, 4)
	assertTitles(t, res, "Post 12", "Post 11")
}

func TestAPostedBodyWinsOverTheQueryString(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 3)

	res := client.Post("/api/table?draw=9&length=1", url.Values{"draw": {"5"}}).AssertOK().JSON[response]()

	if res.Draw != 5 || len(res.Data) != 1 {
		t.Fatalf("got draw %d and %d rows, want draw 5 and 1 row", res.Draw, len(res.Data))
	}
}

func TestAMalformedJSONBodyIsRefused(t *testing.T) {
	client := newApp(t, posts)

	client.PostBody("/api/table", "application/json", []byte("{")).AssertClientError()
}
