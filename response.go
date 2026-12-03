package datatables

import "encoding/json"

// Response is the answer to a DataTables request.
type Response struct {
	// Draw echoes the request's draw counter.
	Draw int
	// RecordsTotal counts the rows before any search.
	RecordsTotal int
	// RecordsFiltered counts the rows that match the searches.
	RecordsFiltered int
	// Data holds the rows of the page.
	Data []map[string]any
	// Error is a message DataTables shows instead of the rows, or "".
	Error string
	// Extra holds the keys that With and WithQuery add, which replace the
	// keys above if they share a name.
	Extra map[string]any
}

// MarshalJSON encodes the response with the keys DataTables reads: draw,
// recordsTotal, recordsFiltered, data, and error when there is one.
func (r Response) MarshalJSON() ([]byte, error) {
	data := r.Data
	if data == nil {
		data = []map[string]any{}
	}
	out := map[string]any{
		"draw":            r.Draw,
		"recordsTotal":    r.RecordsTotal,
		"recordsFiltered": r.RecordsFiltered,
		"data":            data,
	}
	if r.Error != "" {
		out["error"] = r.Error
	}
	for key, value := range r.Extra {
		out[key] = value
	}

	return json.Marshal(out)
}
