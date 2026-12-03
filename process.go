package datatables

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"go.laravel.com/db"
)

// The keys DataTables reads from a row to set up its tr, which Only keeps.
const (
	rowIDKey    = "DT_RowId"
	rowClassKey = "DT_RowClass"
	rowDataKey  = "DT_RowData"
	rowAttrKey  = "DT_RowAttr"
)

// process turns rows into the data of a response: each row's JSON with the
// added and edited columns, the DT_Row keys, Only and RemoveColumn applied,
// the index, and its strings HTML-escaped.
func (d *DataTable[T, Q]) process(rows []T, start int, cfg Config) ([]map[string]any, error) {
	raw := cfg.RawColumns
	if d.raw != nil {
		raw = *d.raw
	}

	out := make([]map[string]any, 0, len(rows))
	for i, row := range rows {
		data, err := toMap(row)
		if err != nil {
			return nil, err
		}
		for _, c := range d.appends {
			data[c.name] = c.fn(row, data)
		}
		for _, c := range d.edits {
			if !d.withIndex || c.name != cfg.IndexColumn {
				set(data, c.name, c.fn(row, data))
			}
		}

		if value, ok := d.rowID.value(row, data); ok {
			data[rowIDKey] = value
		}
		if value, ok := d.rowClass.value(row, data); ok {
			data[rowClassKey] = value
		}
		if len(d.rowData) > 0 {
			data[rowDataKey] = keyedValues(d.rowData, row)
		}
		if len(d.rowAttr) > 0 {
			data[rowAttrKey] = keyedValues(d.rowAttr, row)
		}

		if d.only != nil {
			data = onlyKeys(data, d.only)
		}
		for _, name := range d.removed {
			forget(data, name)
		}

		if d.withIndex {
			data[cfg.IndexColumn] = start + i + 1
			for _, c := range d.edits {
				if c.name == cfg.IndexColumn {
					data[cfg.IndexColumn] = c.fn(row, data)
				}
			}
		}

		escapeMap(data, "", raw, d.escape)
		out = append(out, data)
	}

	return out, nil
}

// value returns the DT_RowId or DT_RowClass of a row, or false when it isn't
// set.
func (v rowValue[T]) value(row T, data map[string]any) (any, bool) {
	switch {
	case v.fn != nil:
		return v.fn(row), true
	case v.template == "":
		return nil, false
	}
	if value := get(data, v.template); filled(value) {
		return value, true
	}

	return v.template, true
}

func keyedValues[T any](entries []keyed[T], row T) map[string]any {
	out := make(map[string]any, len(entries))
	for _, e := range entries {
		out[e.key] = e.fn(row)
	}

	return out
}

// onlyKeys returns the keys of data that names list, and the DT_Row keys
// that are filled.
func onlyKeys(data map[string]any, names []string) map[string]any {
	out := map[string]any{}
	for _, name := range names {
		set(out, name, get(data, name))
	}
	for _, key := range []string{rowIDKey, rowClassKey, rowDataKey, rowAttrKey} {
		if value := get(data, key); filled(value) {
			out[key] = value
		}
	}

	return out
}

// toMap returns a row as its JSON object, keeping numbers as they are.
func toMap(row any) (map[string]any, error) {
	encoded, err := jsonv2.Marshal(row)
	if err != nil {
		return nil, fmt.Errorf("datatables: encoding a row as JSON: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var data map[string]any
	if err := decoder.Decode(&data); err != nil || data == nil {
		return nil, fmt.Errorf("datatables: a row must encode as a JSON object, but a %T encodes as %s", row, encoded)
	}

	return data, nil
}

// get returns the value of a key, or of a nested key such as user.name, or
// nil.
func get(data map[string]any, key string) any {
	if value, ok := data[key]; ok {
		return value
	}
	first, rest, nested := strings.Cut(key, ".")
	if !nested {
		return nil
	}
	switch child := data[first].(type) {
	case map[string]any:
		return get(child, rest)
	case []any:
		index, after, _ := strings.Cut(rest, ".")
		i, err := strconv.Atoi(index)
		if err != nil || i < 0 || i >= len(child) {
			return nil
		}
		if after == "" {
			return child[i]
		}
		if m, ok := child[i].(map[string]any); ok {
			return get(m, after)
		}
	}

	return nil
}

// set sets a key, with a dot setting a nested key and making the maps on
// its way.
func set(data map[string]any, key string, value any) {
	first, rest, nested := strings.Cut(key, ".")
	if !nested {
		data[key] = value
		return
	}
	child, ok := data[first].(map[string]any)
	if !ok {
		child = map[string]any{}
		data[first] = child
	}
	set(child, rest, value)
}

// forget removes a key, or a nested key such as user.password.
func forget(data map[string]any, key string) {
	if _, ok := data[key]; ok {
		delete(data, key)
		return
	}
	first, rest, nested := strings.Cut(key, ".")
	if child, ok := data[first].(map[string]any); ok && nested {
		forget(child, rest)
	}
}

// filled reports whether a value counts as set, as PHP's truthiness does.
func filled(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return value != "" && value != "0"
	case bool:
		return value
	case json.Number:
		n, err := value.Float64()
		return err != nil || n != 0
	case map[string]any:
		return len(value) > 0
	case []any:
		return len(value) > 0
	}
	v := reflect.ValueOf(value)

	return !v.IsZero()
}

// htmlEscaper escapes as Laravel's e() does.
var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")

// escapeMap HTML-escapes the strings of data, at any depth, except under the
// raw keys. With only set, it escapes only under those keys, "*" standing
// for every key.
func escapeMap(data map[string]any, prefix string, raw []string, only *[]string) {
	for key, value := range data {
		data[key] = escapeValue(value, prefix+key, raw, only)
	}
}

func escapeValue(value any, path string, raw []string, only *[]string) any {
	switch value := value.(type) {
	case string:
		if under(path, raw) || (only != nil && !under(path, *only)) {
			return value
		}
		return htmlEscaper.Replace(value)
	case map[string]any:
		escapeMap(value, path+".", raw, only)
	case []any:
		for i, item := range value {
			value[i] = escapeValue(item, path+"."+strconv.Itoa(i), raw, only)
		}
	}

	return value
}

// under reports whether path is one of the keys, or nested in one.
func under(path string, keys []string) bool {
	for _, key := range keys {
		if key == "*" || path == key || strings.HasPrefix(path, key+".") {
			return true
		}
	}

	return false
}

// fieldColumns returns the columns of a struct type's fields by the names of
// their JSON keys, leaving out the fields that JSON hides. It is empty for
// a type that isn't a struct.
func fieldColumns(t reflect.Type) map[string]string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	columns := map[string]string{}
	if t.Kind() != reflect.Struct {
		return columns
	}
	for _, field := range db.Fields(t) {
		if name, ok := jsonName(t, field.Index); ok {
			columns[name] = field.Column
		}
	}

	return columns
}

// jsonName returns the top-level JSON key of the field at index, or false
// when JSON hides it or nests it under another key.
func jsonName(t reflect.Type, index []int) (string, bool) {
	for i, at := range index {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		f := t.Field(at)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if i < len(index)-1 {
			// Only a struct embedded without a JSON name has its fields at
			// the top level.
			if !f.Anonymous || name != "" {
				return "", false
			}
			t = f.Type
			continue
		}
		switch {
		case name == "-" && f.Tag.Get("json") == "-":
			return "", false
		case name == "":
			return f.Name, true
		}
		return name, true
	}

	return "", false
}
