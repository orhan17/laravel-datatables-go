package datatables

import (
	"encoding/json"
	"reflect"
	"testing"

	"go.laravel.com/db"
)

func TestConditionWritesTheSearchForEachDatabase(t *testing.T) {
	insensitive := SearchConfig{Smart: true, CaseInsensitive: true}
	sensitive := SearchConfig{Smart: true}
	cases := []struct {
		dialect  db.Dialect
		clause   clause[any]
		search   SearchConfig
		sql      string
		argument any
	}{
		{db.SQLite, clause[any]{column: "posts.title", keyword: "A%b"}, insensitive, `lower("posts"."title") like ? escape '!'`, "%a!%b%"},
		{db.MySQL, clause[any]{column: "title", keyword: "A_b"}, insensitive, "lower(`title`) like ? escape '!'", "%a!_b%"},
		{db.MariaDB, clause[any]{column: "title", keyword: "A!"}, sensitive, "cast(`title` as binary) like cast(? as binary) escape '!'", "%A!!%"},
		{db.SQLite, clause[any]{column: "title", keyword: "A"}, sensitive, `"title" like ? escape '!'`, "%A%"},
		{db.Postgres, clause[any]{column: "votes", keyword: "A"}, insensitive, `lower(cast("votes" as text)) like ? escape '!'`, "%a%"},
		{db.Postgres, clause[any]{column: "votes", keyword: "A"}, sensitive, `cast("votes" as text) like ? escape '!'`, "%A%"},
		{db.Postgres, clause[any]{column: "title", keyword: "^A", regex: true}, insensitive, `cast("title" as text) ~* ?`, "^A"},
		{db.Postgres, clause[any]{column: "title", keyword: "^A", regex: true}, sensitive, `cast("title" as text) ~ ?`, "^A"},
		{db.MySQL, clause[any]{column: "title", keyword: `^A\D`, regex: true}, insensitive, "`title` regexp ?", `(?i)^A\D`},
		{db.MariaDB, clause[any]{column: "title", keyword: "^A", regex: true}, sensitive, "`title` regexp ?", "(?-i)^A"},
		{db.SQLite, clause[any]{column: "title", keyword: "^A", regex: true}, insensitive, `"title" regexp ?`, "(?i)^A"},
		{db.SQLite, clause[any]{column: "title", keyword: "^A", regex: true}, sensitive, `"title" regexp ?`, "^A"},
	}
	for _, c := range cases {
		sql, argument := condition(c.dialect, c.clause, c.search)
		if sql != c.sql || argument != c.argument {
			t.Errorf("%s %+v: got %s with %v, want %s with %v", c.dialect, c.clause, sql, argument, c.sql, c.argument)
		}
	}
}

func TestLikePatternFollowsTheSearchSettings(t *testing.T) {
	cases := []struct {
		search SearchConfig
		want   string
	}{
		{SearchConfig{}, "a!%b"},
		{SearchConfig{Smart: true}, "%a!%b%"},
		{SearchConfig{StartsWith: true, Smart: true, UseWildcards: true}, "a!%b%"},
		{SearchConfig{UseWildcards: true}, "%a%!%%b%"},
		{SearchConfig{UseWildcards: true, Smart: true}, "%%a%!%%b%%"},
		{SearchConfig{CaseInsensitive: true}, "a!%b"},
	}
	for _, c := range cases {
		if got := likePattern("a%b", c.search); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.search, got, c.want)
		}
	}
	if got := likePattern("ÄB", SearchConfig{CaseInsensitive: true}); got != "äb" {
		t.Errorf("got %q, want the keyword lowercased", got)
	}
}

func TestOrderSQLSortsNullsLastOnEachDatabase(t *testing.T) {
	cases := []struct {
		dialect         db.Dialect
		desc, nullsLast bool
		want            string
	}{
		{db.SQLite, false, false, `"posts"."title" asc`},
		{db.Postgres, true, false, `"posts"."title" desc`},
		{db.Postgres, true, true, `"posts"."title" desc nulls last`},
		{db.SQLite, false, true, `"posts"."title" asc nulls last`},
		{db.MySQL, true, true, "case when `posts`.`title` is null then 1 else 0 end, `posts`.`title` desc"},
		{db.MariaDB, false, true, "case when `posts`.`title` is null then 1 else 0 end, `posts`.`title` asc"},
	}
	for _, c := range cases {
		if got := orderSQL(c.dialect, "posts.title", c.desc, c.nullsLast); got != c.want {
			t.Errorf("%s desc=%v nullsLast=%v: got %s, want %s", c.dialect, c.desc, c.nullsLast, got, c.want)
		}
	}
}

func TestDeclaredColumnsMustBeNames(t *testing.T) {
	b := sqlBackend[struct{}, *db.Query]{}
	for _, column := range []string{"title", "posts.title", "_x1", "Users.Name_2"} {
		if err := b.check(column); err != nil {
			t.Errorf("%s: got %v, want no error", column, err)
		}
	}
	for _, column := range []string{"", "1abc", "a.b.c", "title desc", "a-b", `a"b`, "options->lang", "count(*)", "posts.", ".title", "a\n"} {
		if err := b.check(column); err == nil {
			t.Errorf("%q: got no error, want one", column)
		}
	}
}

func TestNaturalCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"item 9", "item 10", -1},
		{"item 10", "item 9", 1},
		{"item 007", "item 7", 0},
		{"item 08", "item 9", -1},
		{"a", "b", -1},
		{"b", "a", 1},
		{"a", "ab", -1},
		{"ab", "a", 1},
		{"", "", 0},
		{"x2y", "x2z", -1},
		{"x10y", "x9z", 1},
		{"é", "e", 1},
		{"\xff", "\xfe", 0},
		{"12", "12", 0},
		{"1٣", "1٢", 1},
	}
	for _, c := range cases {
		if got := naturalCompare(c.a, c.b); got != c.want {
			t.Errorf("naturalCompare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestCompareValues(t *testing.T) {
	cases := []struct {
		a, b                    any
		desc, nullsLast, ignore bool
		want                    int
	}{
		{"10", "9", false, false, false, 1},
		{"10", "9x", false, false, false, 1},
		{"1.5", "1.25", false, false, false, 1},
		{"1.5", "1.25x", false, false, false, -1},
		{2.5, "2.4", false, false, false, 1},
		{true, false, false, false, false, 1},
		{nil, "a", false, false, false, -1},
		{nil, "a", false, true, false, 1},
		{"a", nil, true, true, false, -1},
		{nil, nil, false, true, false, 0},
		{"B", "a", false, false, true, 1},
		{"B", "a", false, false, false, -1},
		{"B", "a", true, false, true, -1},
	}
	for _, c := range cases {
		if got := compareValues(c.a, c.b, c.desc, c.nullsLast, c.ignore); got != c.want {
			t.Errorf("compareValues(%v, %v, desc=%v, nullsLast=%v, ci=%v) = %d, want %d", c.a, c.b, c.desc, c.nullsLast, c.ignore, got, c.want)
		}
	}
}

type embedded struct {
	Shared string `json:"shared"`
}

type money struct {
	Amount int64 `json:"amount"`
}

type fields struct {
	embedded
	money    `json:"money"`
	ID       int64   `json:"id"`
	FullName string  `db:"name"`
	Secret   string  `json:"-"`
	Ignored  string  `db:"-" json:"ignored"`
	Total    money   `db:",embed" json:"total"`
	Owner    *fields `model:"belongs_to" json:"owner"`
}

func TestFieldColumnsMapJSONKeysToColumns(t *testing.T) {
	want := map[string]string{"shared": "shared", "id": "id", "FullName": "name"}
	if got := fieldColumns(reflect.TypeFor[*fields]()); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := fieldColumns(reflect.TypeFor[string]()); len(got) != 0 {
		t.Fatalf("got %v, want no columns", got)
	}
}

func TestFilled(t *testing.T) {
	for _, value := range []any{nil, "", "0", false, 0, map[string]any{}, []any{}, json.Number("0"), json.Number("0.0")} {
		if filled(value) {
			t.Errorf("%#v: got filled, want empty", value)
		}
	}
	for _, value := range []any{"a", "00", true, 1, map[string]any{"a": 1}, []any{1}, json.Number("2"), json.Number("x")} {
		if !filled(value) {
			t.Errorf("%#v: got empty, want filled", value)
		}
	}
}

func TestGetSetAndForgetNestedKeys(t *testing.T) {
	data := map[string]any{
		"a.b":  "dotted",
		"user": map[string]any{"name": "Taylor", "roles": []any{"admin", map[string]any{"x": 1}}},
		"tags": []any{"x", "y"},
	}
	cases := map[string]any{
		"a.b":            "dotted",
		"user.name":      "Taylor",
		"user.roles.0":   "admin",
		"user.roles.1.x": 1,
		"user.roles.0.x": nil,
		"user.roles.9":   nil,
		"user.roles.-1":  nil,
		"user.roles.x":   nil,
		"tags.1":         "y",
		"user.missing":   nil,
		"missing.key":    nil,
		"missing":        nil,
		"tags.1.deeper":  nil,
	}
	for key, want := range cases {
		if got := get(data, key); !reflect.DeepEqual(got, want) {
			t.Errorf("get(%q) = %v, want %v", key, got, want)
		}
	}

	set(data, "user.address.city", "Baku")
	set(data, "tags.extra", 1)
	if get(data, "user.address.city") != "Baku" || get(data, "tags.extra") != 1 {
		t.Fatalf("got %v, want the nested keys set", data)
	}

	forget(data, "user.name")
	forget(data, "a.b")
	forget(data, "tags.extra.more")
	forget(data, "nothing.here")
	if _, ok := data["user"].(map[string]any)["name"]; ok {
		t.Fatalf("got %v, want user.name forgotten", data)
	}
	if _, ok := data["a.b"]; ok {
		t.Fatalf("got %v, want a.b forgotten", data)
	}
	if get(data, "tags.extra") != 1 {
		t.Fatalf("got %v, want tags.extra kept", data)
	}
}

func TestTextAndTruthyReadEveryInputType(t *testing.T) {
	for value, want := range map[any]string{"a": "a", 1.5: "1.5", json.Number("7"): "7", true: "true", nil: "", 3: ""} {
		if got := text(value); got != want {
			t.Errorf("text(%#v) = %q, want %q", value, got, want)
		}
	}
	if got := text([]any{"a", 2.0, true}); got != "a 2 true" {
		t.Errorf("got %q, want the list joined", got)
	}
	if truthy(1.0, true) || truthy("false", true) || !truthy(nil, true) || truthy(nil, false) || !truthy(true, false) {
		t.Error("truthy reads a flag only from \"true\", true, or its fallback")
	}
}

func TestARowThatDoesntEncodeFails(t *testing.T) {
	if _, err := toMap(struct{ F func() }{}); err == nil {
		t.Fatal("got no error, want one for a func field")
	}
	if _, err := toMap((*struct{})(nil)); err == nil {
		t.Fatal("got no error, want one for a nil row")
	}
}
