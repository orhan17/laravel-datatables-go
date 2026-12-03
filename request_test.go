package datatables_test

import (
	"encoding/json"
	"net/url"
	"reflect"
	"testing"

	"go.laravel.com/web"

	datatables "github.com/orhan17/laravel-datatables-go"
)

func TestParseValuesReadsTheProtocol(t *testing.T) {
	req := datatables.ParseValues(url.Values{
		"draw":                       {"3"},
		"start":                      {"20"},
		"length":                     {"25"},
		"search[value]":              {"hello"},
		"search[regex]":              {"true"},
		"columns[0][data]":           {"id"},
		"columns[0][name]":           {"posts.id"},
		"columns[0][searchable]":     {"false"},
		"columns[0][orderable]":      {"true"},
		"columns[0][search][value]":  {"7"},
		"columns[0][search][regex]":  {"false"},
		"columns[1][data]":           {"title"},
		"columns[1][orderable]":      {"false"},
		"columns[1][search][regex]":  {"true"},
		"order[0][column]":           {"1"},
		"order[0][dir]":              {"ASC"},
		"order[1][column]":           {"0"},
		"order[1][dir]":              {"desc"},
		"order[2][column]":           {"0"},
		"order[2][dir]":              {"sideways"},
		"order[3][column]":           {"9"},
		"order[4][column]":           {"x"},
		"order[5][column]":           {"-1"},
		"order[6][column]":           {"2"},
		"columns[1][search][value]x": {"ignored"},
	})

	want := datatables.Request{
		Draw: 3, Start: 20, Length: 25,
		Search: datatables.Search{Value: "hello", Regex: true},
		Columns: []datatables.Column{
			{Data: "id", Name: "posts.id", Searchable: false, Orderable: true, Search: datatables.Search{Value: "7"}},
			{Data: "title", Searchable: true, Orderable: false, Search: datatables.Search{Regex: true}},
		},
		Order: []datatables.Order{{Column: 1}, {Column: 0, Desc: true}, {Column: 0, Desc: true}},
	}
	if !reflect.DeepEqual(req, want) {
		t.Fatalf("got %+v\nwant %+v", req, want)
	}
	if req.Columns[0].Key() != "posts.id" || req.Columns[1].Key() != "title" {
		t.Fatalf("got keys %q and %q, want the name, else the data", req.Columns[0].Key(), req.Columns[1].Key())
	}
}

func TestParseValuesFallsBackForMissingAndInvalidNumbers(t *testing.T) {
	cases := map[string]struct {
		values              url.Values
		draw, start, length int
	}{
		"missing":        {url.Values{}, 0, 0, -1},
		"not numbers":    {url.Values{"draw": {"x"}, "start": {"y"}, "length": {"z"}}, 0, 0, -1},
		"fractions":      {url.Values{"draw": {"2.9"}, "start": {"10.5"}, "length": {"25.0"}}, 2, 10, 25},
		"negative start": {url.Values{"start": {"-5"}, "length": {"-1"}}, 0, 0, -1},
		"spaces":         {url.Values{"draw": {" 4 "}}, 4, 0, -1},
		"huge":           {url.Values{"draw": {"1e300"}, "start": {"NaN"}, "length": {"Inf"}}, 0, 0, -1},
	}
	for name, c := range cases {
		req := datatables.ParseValues(c.values)
		if req.Draw != c.draw || req.Start != c.start || req.Length != c.length {
			t.Errorf("%s: got draw %d, start %d, length %d, want %d, %d, %d", name, req.Draw, req.Start, req.Length, c.draw, c.start, c.length)
		}
	}
}

func TestParseValuesCapsTheColumns(t *testing.T) {
	req := datatables.ParseValues(url.Values{
		"columns[2][data]":   {"c"},
		"columns[499][data]": {"last"},
		"columns[500][data]": {"over"},
		"columns[-1][data]":  {"negative"},
		"columns[x][data]":   {"x"},
		"order[0][column]":   {"499"},
		"order[500][column]": {"2"},
		"order[499][column]": {"2"},
	})

	if len(req.Columns) != 500 || req.Columns[2].Data != "c" || req.Columns[499].Data != "last" || req.Columns[0].Data != "" {
		t.Fatalf("got %d columns, want 500 with the last at 499", len(req.Columns))
	}
	if len(req.Order) != 2 || req.Order[0].Column != 499 || req.Order[1].Column != 2 {
		t.Fatalf("got orders %+v, want 499 then 2", req.Order)
	}
}

func TestParseValuesReadsFlagsStrictly(t *testing.T) {
	req := datatables.ParseValues(url.Values{
		"columns[0][data]":       {"a"},
		"columns[0][searchable]": {"1"},
		"columns[0][orderable]":  {"TRUE"},
		"columns[1][data]":       {"b"},
	})

	if req.Columns[0].Searchable || req.Columns[0].Orderable || !req.Columns[1].Searchable || !req.Columns[1].Orderable {
		t.Fatalf("got %+v, want only \"true\" or a missing flag to count", req.Columns)
	}
}

func TestParseValuesIgnoresKeysNestedTooDeep(t *testing.T) {
	req := datatables.ParseValues(url.Values{
		"columns[0][data]":                               {"a"},
		"columns[0][search][value][a][b][c][d]":          {"deep"},
		"columns[0][search][value][a][b][c][d][e][f][g]": {"too deep"},
		"columns[1][search][value]":                      {"kept"},
		"columns[1][search][value][a][b][c][d][e]":       {"one level too deep"},
		"search":         {"plain"},
		"search[value]":  {"nested"},
		"[value]":        {"no name"},
		"search[value][": {"broken"},
	})

	if req.Search.Value != "nested" || req.Columns[0].Search.Value != "" || req.Columns[1].Search.Value != "kept" {
		t.Fatalf("got %+v, want the nested search value only", req)
	}
}

func TestParseValuesKeepsTheFirstValue(t *testing.T) {
	req := datatables.ParseValues(url.Values{"search[value]": {"one", "two"}, "draw": {}})

	if req.Search.Value != "one" {
		t.Fatalf("got %q, want the first value", req.Search.Value)
	}
}

func TestJSONBodiesMayUseListsNumbersAndBooleans(t *testing.T) {
	client := newApp(t, posts)
	seedPosts(t, client, 3)

	res := client.PostJSON("/api/table", map[string]any{
		"draw": 2.0, "start": 1, "length": 1,
		"search":  map[string]any{"value": []any{"Post", 2}},
		"columns": []any{map[string]any{"data": "title", "searchable": true, "orderable": false, "search": map[string]any{"value": json.Number("2")}}},
	}).AssertOK().JSON[response]()

	assertCounts(t, res, 3, 1)
	if res.Draw != 2 || len(res.Data) != 0 {
		t.Fatalf("got %+v, want draw 2 and no row on the second page", res)
	}
}

func TestResponseEncodesTheProtocol(t *testing.T) {
	encoded, err := json.Marshal(datatables.Response{Draw: 1, RecordsTotal: 2, RecordsFiltered: 1, Extra: map[string]any{"recordsTotal": 9, "sum": 3}})
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"data":[],"draw":1,"recordsFiltered":1,"recordsTotal":9,"sum":3}` {
		t.Fatalf("got %s", encoded)
	}

	encoded, _ = json.Marshal(datatables.Response{Error: "oops", Data: []map[string]any{{"a": 1}}})
	if string(encoded) != `{"data":[{"a":1}],"draw":0,"error":"oops","recordsFiltered":0,"recordsTotal":0}` {
		t.Fatalf("got %s", encoded)
	}
}

func TestAJSONListOfColumnsIsCapped(t *testing.T) {
	client := newApp(t, func(r *web.Request) *web.Response {
		req, err := datatables.ParseRequest(r)
		if err != nil {
			return web.Fail(err)
		}
		return web.JSON(len(req.Columns))
	})
	columns := make([]any, 501)
	for i := range columns {
		columns[i] = "x"
	}

	client.PostJSON("/api/table", map[string]any{"columns": columns}).AssertOK().AssertExactJSON(500)
}
