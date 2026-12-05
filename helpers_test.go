package datatables_test

import (
	"context"
	"database/sql/driver"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"
	modernc "modernc.org/sqlite"

	datatables "github.com/orhan17/laravel-datatables-go"
)

// User is an author. Its password hash never reaches JSON.
type User struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Email     string     `json:"email"`
	Password  string     `json:"-"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// Post is a blog post.
type Post struct {
	ID        int64      `json:"id"`
	UserID    int64      `json:"user_id"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	Votes     int64      `json:"votes"`
	Status    *string    `json:"status"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// AuthoredPost is a post with its author's name, read through a join.
type AuthoredPost struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Author string `json:"author"`
}

func createTables(ctx context.Context) error {
	err := schema.Create(ctx, "users", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
		table.String("email")
		table.String("password").Default("")
		table.Timestamps()
	})
	if err != nil {
		return err
	}

	return schema.Create(ctx, "posts", func(table *schema.Blueprint) {
		table.ID()
		table.BigInteger("user_id").Default(0)
		table.String("title")
		table.Text("body").Default("")
		table.BigInteger("votes").Default(0)
		table.String("status").Nullable()
		table.Timestamps()
	})
}

// A handler answers the table route, the same handler for GET and POST.
type handler = func(r *web.Request) *web.Response

// newApp starts an application with the package installed, a sqlite
// database in a temporary file, and the handler at GET /table and POST
// /api/table.
func newApp(t testing.TB, h handler, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	return newAppWith(t, datatables.New(), h, with...)
}

func newAppWith(t testing.TB, pkg laravel.Package, h handler, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()

	url := "sqlite://" + filepath.Join(t.TempDir(), "database.sqlite")
	if server := os.Getenv("DATATABLES_TEST_DATABASE_URL"); server != "" {
		url = server
	}
	with = append([]laraveltest.Option{
		laraveltest.Env(map[string]string{"DATABASE_URL": url}),
		laraveltest.RefreshDatabase,
	}, with...)
	var packages []laravel.Package
	if pkg != nil {
		packages = append(packages, pkg)
	}

	return laraveltest.New(t, laravel.Options{
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Packages:   packages,
		Migrations: []db.Migration{{Name: "0001_01_01_000000_create_tables", Run: createTables}},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/table", h)
			},
			API: func(route *routing.Router, _ *config.Config) {
				route.Post("/table", h)
			},
		},
	}, with...)
}

// seedPosts inserts posts titled "Post 1" to "Post n", with votes equal to
// their number, by user 1.
func seedPosts(t testing.TB, client *laraveltest.Client, n int) {
	t.Helper()

	rows := make([]db.Values, n)
	for i := range rows {
		rows[i] = db.Values{"user_id": 1, "title": fmt.Sprintf("Post %d", i+1), "body": "body", "votes": i + 1}
	}
	if err := db.Table("posts").Insert(client.Context(), rows...); err != nil {
		t.Fatal(err)
	}
}

// idOf returns the id of the row of table whose column holds value. On
// PostgreSQL and MySQL, ids don't start at 1 in every test, since a rolled
// back transaction keeps the ids it used.
func idOf(t testing.TB, client *laraveltest.Client, table, column string, value any) int64 {
	t.Helper()

	id, err := db.Table(table).WhereEq(column, value).Value[int64](client.Context(), "id")
	if err != nil {
		t.Fatal(err)
	}

	return id
}

func insert(t testing.TB, client *laraveltest.Client, table string, rows ...db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(client.Context(), rows...); err != nil {
		t.Fatal(err)
	}
}

// params returns a DataTables request for the columns, as the plugin sends
// it: draw 1, the first 10 rows, every column searchable and orderable.
func params(columns ...string) url.Values {
	v := url.Values{"draw": {"1"}, "start": {"0"}, "length": {"10"}, "search[value]": {""}, "search[regex]": {"false"}}
	for i, column := range columns {
		prefix := "columns[" + strconv.Itoa(i) + "]"
		v.Set(prefix+"[data]", column)
		v.Set(prefix+"[name]", "")
		v.Set(prefix+"[searchable]", "true")
		v.Set(prefix+"[orderable]", "true")
		v.Set(prefix+"[search][value]", "")
		v.Set(prefix+"[search][regex]", "false")
	}

	return v
}

// with returns a copy of v with the pairs set.
func with(v url.Values, pairs ...string) url.Values {
	out := url.Values{}
	for key, values := range v {
		out[key] = append([]string(nil), values...)
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		out.Set(pairs[i], pairs[i+1])
	}

	return out
}

// response is the JSON of an answer.
type response struct {
	Draw            int              `json:"draw"`
	RecordsTotal    int              `json:"recordsTotal"`
	RecordsFiltered int              `json:"recordsFiltered"`
	Data            []map[string]any `json:"data"`
	Error           string           `json:"error"`
}

// get requests the table with v in the query string and decodes the answer.
func get(t testing.TB, client *laraveltest.Client, v url.Values) response {
	t.Helper()

	return client.Get("/table?" + v.Encode()).AssertOK().JSON[response]()
}

// titles returns the title of each row.
func titles(res response) []string {
	out := make([]string, len(res.Data))
	for i, row := range res.Data {
		out[i] = fmt.Sprint(row["title"])
	}

	return out
}

func assertTitles(t testing.TB, res response, want ...string) {
	t.Helper()

	got := titles(res)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got titles %q, want %q", got, want)
	}
}

func assertCounts(t testing.TB, res response, total, filtered int) {
	t.Helper()

	if res.RecordsTotal != total || res.RecordsFiltered != filtered {
		t.Fatalf("got recordsTotal %d and recordsFiltered %d, want %d and %d (error %q)", res.RecordsTotal, res.RecordsFiltered, total, filtered, res.Error)
	}
}

func init() {
	// SQLite has no regexp function of its own, so the tests register one,
	// as an application that turns on regex searches on SQLite would.
	modernc.MustRegisterDeterministicScalarFunction("regexp", 2, func(_ *modernc.FunctionContext, args []driver.Value) (driver.Value, error) {
		pattern, _ := args[0].(string)
		var subject string
		switch value := args[1].(type) {
		case string:
			subject = value
		case []byte:
			subject = string(value)
		case nil:
			return false, nil
		default:
			subject = fmt.Sprint(value)
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, err
		}
		return re.MatchString(subject), nil
	})
}

// laraveltestEnv sets one environment variable.
func laraveltestEnv(key, value string) laraveltest.Option {
	return laraveltest.Env(map[string]string{key: value})
}
