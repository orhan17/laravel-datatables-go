package datatables_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"

	datatables "github.com/orhan17/laravel-datatables-go"
)

func TestAModelQuery(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Model(model.Query[Post]().WhereGe("votes", 2)).
			FilterColumn("hot", func(q *model.Builder[Post], keyword string) *model.Builder[Post] {
				return q.WhereGe("votes", 4)
			}).
			SetRowID("id").
			Make(r)
	})
	seedPosts(t, client, 5)

	res := get(t, client, with(params("title", "votes"), "search[value]", "post 3", "order[0][column]", "1", "order[0][dir]", "desc"))
	assertCounts(t, res, 4, 1)
	assertTitles(t, res, "Post 3")
	if res.Data[0]["DT_RowId"] != float64(idOf(t, client, "posts", "title", "Post 3")) {
		t.Fatalf("got %v, want the row ID", res.Data[0])
	}

	res = get(t, client, with(params("title", "hot"), "columns[1][search][value]", "yes", "order[0][column]", "0", "order[0][dir]", "desc"))
	assertTitles(t, res, "Post 5", "Post 4")
}

func TestRegexSearchesAreOffByDefault(t *testing.T) {
	client := newApp(t, posts)
	insert(t, client, "posts", db.Values{"title": "abc"}, db.Values{"title": "a.c"})

	assertTitles(t, get(t, client, with(params("title"), "columns[0][search][value]", "a.c", "columns[0][search][regex]", "true")), "a.c")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "a.c", "search[regex]", "true")), "a.c")
}

func TestRegexSearchesWhenTurnedOn(t *testing.T) {
	client := newApp(t, posts, laraveltestEnv("DATATABLES_SEARCH_REGEX", "true"))
	insert(t, client, "posts", db.Values{"title": "Abc"}, db.Values{"title": "a.c"}, db.Values{"title": "x y"}, db.Values{"title": "xzzy"})

	assertTitles(t, get(t, client, with(params("title"), "columns[0][search][value]", "^A.C$", "columns[0][search][regex]", "true")), "Abc", "a.c")
	assertTitles(t, get(t, client, with(params("title"), "columns[0][search][value]", "a.c", "columns[0][search][regex]", "false")), "a.c")
	// A regex global search isn't split into words.
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "^x y$", "search[regex]", "true")), "x y")
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "^x y$")))
}

func TestCaseSensitiveRegexSearches(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Query[Post](db.Table("posts").OrderBy("id")).
			Configure(func(cfg *datatables.Config) {
				cfg.Search.Regex = true
				cfg.Search.CaseInsensitive = false
			}).
			Make(r)
	})
	insert(t, client, "posts", db.Values{"title": "Abc"}, db.Values{"title": "abc"})

	assertTitles(t, get(t, client, with(params("title"), "columns[0][search][value]", "^A", "columns[0][search][regex]", "true")), "Abc")
}

func TestACaseInsensitiveRegexKeepsItsEscapes(t *testing.T) {
	client := newApp(t, posts, laraveltestEnv("DATATABLES_SEARCH_REGEX", "true"))
	insert(t, client, "posts", db.Values{"title": "a1"}, db.Values{"title": "AB"})

	// Lowercasing the pattern would turn \D, not a digit, into \d, a digit.
	assertTitles(t, get(t, client, with(params("title"), "columns[0][search][value]", `^a\D$`, "columns[0][search][regex]", "true")), "AB")
}

func TestTheSearchSettingsComeFromTheEnvironment(t *testing.T) {
	client := newApp(t, posts,
		laraveltestEnv("DATATABLES_SEARCH_SMART", "false"),
		laraveltestEnv("DATATABLES_SEARCH_MULTI_TERM", "false"),
	)
	insert(t, client, "posts", db.Values{"title": "red apple"}, db.Values{"title": "red apple pie"})
	assertTitles(t, get(t, client, with(params("title"), "search[value]", "red apple")), "red apple")

	starts := newApp(t, posts, laraveltestEnv("DATATABLES_SEARCH_STARTS_WITH", "true"))
	insert(t, starts, "posts", db.Values{"title": "apple"}, db.Values{"title": "pineapple"})
	assertTitles(t, get(t, starts, with(params("title"), "search[value]", "apple")), "apple")

	wild := newApp(t, posts, laraveltestEnv("DATATABLES_SEARCH_USE_WILDCARDS", "true"))
	insert(t, wild, "posts", db.Values{"title": "a-b-c"}, db.Values{"title": "cba"})
	assertTitles(t, get(t, wild, with(params("title"), "search[value]", "abc")), "a-b-c")

	sensitive := newApp(t, posts, laraveltestEnv("DATATABLES_SEARCH_CASE_INSENSITIVE", "false"))
	insert(t, sensitive, "posts", db.Values{"title": "ÄPFEL"}, db.Values{"title": "äpfel"})
	assertTitles(t, get(t, sensitive, with(params("title"), "search[value]", "äpf")), "äpfel")
}

func TestTheConfigKeepsWhatTheEnvironmentAndCodeSay(t *testing.T) {
	pkg := datatables.New(func(cfg *datatables.Config) { cfg.Search.StartsWith = true })
	newAppWith(t, pkg, posts, laraveltest.Env(map[string]string{
		"DATATABLES_MAX_LENGTH": "50",
		"DATATABLES_ERROR":      "Oops.",
	}))

	cfg := pkg.Config()
	want := datatables.DefaultConfig()
	want.MaxLength, want.Error, want.Search.StartsWith = 50, "Oops.", true
	if cfg.MaxLength != want.MaxLength || cfg.Error != want.Error || cfg.Search != want.Search ||
		cfg.IndexColumn != "DT_RowIndex" || strings.Join(cfg.Blacklist, ",") != "password,remember_token" {
		t.Fatalf("got %+v, want %+v", cfg, want)
	}
}

func TestInvalidSettingsStopTheApplication(t *testing.T) {
	for name, configure := range map[string]func(cfg *datatables.Config){
		"negative max length": func(cfg *datatables.Config) { cfg.MaxLength = -1 },
		"empty index column":  func(cfg *datatables.Config) { cfg.IndexColumn = "" },
	} {
		_, err := laravel.New(laravel.Options{
			Config:   laraveltest.Config(),
			Env:      config.NewEnv(nil),
			Packages: []laravel.Package{datatables.New(configure)},
		})
		if err == nil || !strings.Contains(err.Error(), "datatables:") {
			t.Errorf("%s: got %v, want the package's error", name, err)
		}
	}
}

func TestTablesWorkWithoutThePackage(t *testing.T) {
	client := newAppWith(t, nil, posts)
	seedPosts(t, client, 1005)

	res := get(t, client, with(params("title"), "length", "-1"))

	if len(res.Data) != 1000 || res.RecordsFiltered != 1005 {
		t.Fatalf("got %d rows of %d, want the default maximum of 1000 rows", len(res.Data), res.RecordsFiltered)
	}
}

func TestResultAnswersAParsedRequest(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 3)

	req := datatables.ParseValues(with(params("title"), "draw", "2", "search[value]", "Post 2"))
	res, err := datatables.Query[Post](db.Table("posts")).Result(client.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Draw != 2 || res.RecordsTotal != 3 || res.RecordsFiltered != 1 || res.Data[0]["title"] != "Post 2" {
		t.Fatalf("got %+v, want post 2", res)
	}
}

// Item is a row in memory.
type Item struct {
	Name  string         `json:"name"`
	Price float64        `json:"price"`
	Tags  []string       `json:"tags"`
	Owner map[string]any `json:"owner"`
	Note  *string        `json:"note"`
	Code  string         `json:"-"`
}

func note(s string) *string { return &s }

func items() []Item {
	return []Item{
		{Name: "item 10", Price: 5, Owner: map[string]any{"name": "Taylor"}, Code: "secret"},
		{Name: "Item 9", Price: 20, Owner: map[string]any{"name": "Abigail"}, Note: note("<b>sale</b>")},
		{Name: "item 100", Price: 7.5, Owner: map[string]any{"name": "Jess"}, Note: note("b")},
		{Name: "gadget", Price: 1, Tags: []string{"x"}, Owner: map[string]any{"name": "Nuno"}},
	}
}

func sliceApp(t testing.TB, configure func(t *datatables.DataTable[Item, []Item]), with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return newApp(t, func(r *web.Request) *web.Response {
		table := datatables.Slice(items())
		if configure != nil {
			configure(table)
		}
		return table.Make(r)
	}, with...)
}

func names(res response) []string {
	out := make([]string, len(res.Data))
	for i, row := range res.Data {
		out[i], _ = row["name"].(string)
	}

	return out
}

func assertNames(t testing.TB, res response, want ...string) {
	t.Helper()

	if strings.Join(names(res), "|") != strings.Join(want, "|") {
		t.Fatalf("got names %q, want %q", names(res), want)
	}
}

func TestASliceIsSearchedSortedAndPaged(t *testing.T) {
	client := sliceApp(t, nil)

	res := get(t, client, with(params("name", "price", "owner.name"), "search[value]", "ITEM", "order[0][column]", "0", "order[0][dir]", "asc"))
	assertCounts(t, res, 4, 3)
	assertNames(t, res, "Item 9", "item 10", "item 100")

	res = get(t, client, with(params("name", "price"), "order[0][column]", "1", "order[0][dir]", "desc", "start", "1", "length", "2"))
	assertNames(t, res, "item 100", "item 10")

	assertNames(t, get(t, client, with(params("name", "owner.name"), "search[value]", "abig")), "Item 9")
	assertNames(t, get(t, client, with(params("name", "owner.name"), "columns[1][search][value]", "j")), "item 100")
	assertNames(t, get(t, client, with(params("name", "price"), "columns[1][search][value]", "7.5")), "item 100")
	assertNames(t, get(t, client, with(params("name", "code"), "search[value]", "secret")))
	assertNames(t, get(t, client, with(params("name", "price"), "start", "9")))
}

func TestASliceSortsWithTiesBrokenByTheNextSort(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Slice([]Item{
			{Name: "b", Price: 1}, {Name: "a", Price: 2}, {Name: "c", Price: 1}, {Name: "a", Price: 1},
		}).Make(r)
	})

	res := get(t, client, with(params("name", "price"),
		"order[0][column]", "0", "order[0][dir]", "asc",
		"order[1][column]", "1", "order[1][dir]", "desc"))

	got := ""
	for _, row := range res.Data {
		got += fmt.Sprint(row["name"], row["price"])
	}
	if got != "a2a1b1c1" {
		t.Fatalf("got %s, want a2a1b1c1", got)
	}
}

func TestASliceSortsCaseSensitively(t *testing.T) {
	client := sliceApp(t, func(t *datatables.DataTable[Item, []Item]) {
		t.Configure(func(cfg *datatables.Config) { cfg.Search.CaseInsensitive = false })
	})

	assertNames(t, get(t, client, with(params("name"), "order[0][column]", "0", "order[0][dir]", "asc")), "Item 9", "gadget", "item 10", "item 100")
	assertNames(t, get(t, client, with(params("name"), "search[value]", "Item")), "Item 9")
}

func TestASliceSortsNullsLast(t *testing.T) {
	client := sliceApp(t, func(t *datatables.DataTable[Item, []Item]) { t.OrderByNullsLast() })
	assertNames(t, get(t, client, with(params("note"), "order[0][column]", "0", "order[0][dir]", "desc")), "item 100", "Item 9", "item 10", "gadget")
	assertNames(t, get(t, client, with(params("note"), "order[0][column]", "0", "order[0][dir]", "asc")), "Item 9", "item 100", "item 10", "gadget")

	plain := sliceApp(t, nil)
	assertNames(t, get(t, plain, with(params("note"), "order[0][column]", "0", "order[0][dir]", "asc")), "item 10", "gadget", "Item 9", "item 100")
}

func TestASliceDeclaresColumnsAndCustomFiltersAndSorts(t *testing.T) {
	client := sliceApp(t, func(t *datatables.DataTable[Item, []Item]) {
		t.Column("owner", "owner.name").
			FilterColumn("cheap", func(rows []Item, keyword string) []Item {
				var out []Item
				for _, row := range rows {
					if row.Price < 6 {
						out = append(out, row)
					}
				}
				return out
			}).
			OrderColumn("length", func(rows []Item, dir db.Direction) []Item {
				out := append([]Item(nil), rows...)
				for i := range out {
					for j := i + 1; j < len(out); j++ {
						if (len(out[j].Name) < len(out[i].Name)) == (dir == db.Asc) && len(out[j].Name) != len(out[i].Name) {
							out[i], out[j] = out[j], out[i]
						}
					}
				}
				return out
			})
	})

	assertNames(t, get(t, client, with(params("name", "owner"), "search[value]", "tay")), "item 10")
	assertNames(t, get(t, client, with(params("name", "cheap"), "search[value]", "gadget")), "item 10", "gadget")
	assertNames(t, get(t, client, with(params("name", "cheap"), "columns[1][search][value]", "y")), "item 10", "gadget")
	assertNames(t, get(t, client, with(params("length"), "order[0][column]", "0", "order[0][dir]", "desc")), "item 100", "item 10", "Item 9", "gadget")
}

func TestASliceRegexSearch(t *testing.T) {
	client := sliceApp(t, nil, laraveltestEnv("DATATABLES_SEARCH_REGEX", "true"))

	assertNames(t, get(t, client, with(params("name"), "columns[0][search][value]", `^item \d$`, "columns[0][search][regex]", "true")), "Item 9")
	assertNames(t, get(t, client, with(params("name"), "columns[0][search][value]", `(`, "columns[0][search][regex]", "true")))

	sensitive := sliceApp(t, func(t *datatables.DataTable[Item, []Item]) {
		t.Configure(func(cfg *datatables.Config) { cfg.Search.Regex, cfg.Search.CaseInsensitive = true, false })
	})
	assertNames(t, get(t, sensitive, with(params("name"), "columns[0][search][value]", `^i`, "columns[0][search][regex]", "true")), "item 10", "item 100")
}

func TestASliceSkipsListsInSearches(t *testing.T) {
	client := sliceApp(t, nil)

	assertNames(t, get(t, client, with(params("tags", "owner"), "search[value]", "x")))
}

func TestASliceKeepsTheCallersSlice(t *testing.T) {
	rows := items()
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Slice(rows).Make(r)
	})

	get(t, client, with(params("name"), "order[0][column]", "0", "order[0][dir]", "desc"))

	if rows[0].Name != "item 10" {
		t.Fatalf("got %q first, want the slice unchanged", rows[0].Name)
	}
}

func TestARowThatIsntAnObjectFails(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Slice([]string{"a"}).Make(r)
	})

	res := get(t, client, params("name"))
	if !strings.Contains(res.Error, "must encode as a JSON object") {
		t.Fatalf("got %+v, want an error about the row", res)
	}

	searched := newApp(t, func(r *web.Request) *web.Response {
		return datatables.Slice([]string{"a"}).Make(r)
	})
	res = get(t, searched, with(params("name"), "search[value]", "a"))
	if !strings.Contains(res.Error, "must encode as a JSON object") {
		t.Fatalf("got %+v, want an error about the row", res)
	}
	res = get(t, searched, with(params("name"), "order[0][column]", "0"))
	if !strings.Contains(res.Error, "must encode as a JSON object") {
		t.Fatalf("got %+v, want an error about the row", res)
	}
}

func TestASliceAnswersWithoutAnApplication(t *testing.T) {
	res, err := datatables.Slice(items()).Result(context.Background(), datatables.ParseValues(with(params("name"), "search[value]", "gadget")))
	if err != nil {
		t.Fatal(err)
	}
	if res.RecordsTotal != 4 || res.RecordsFiltered != 1 || res.Data[0]["name"] != "gadget" {
		t.Fatalf("got %+v, want the gadget", res)
	}
}
