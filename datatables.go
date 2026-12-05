// Package datatables is a port of yajra/laravel-datatables to Laravel Go: it
// answers the server-side processing requests of the DataTables jQuery
// plugin from a query, a model query, or a slice, with searching, sorting,
// paging, and column editing.
package datatables

import (
	"context"
	"errors"

	laravel "go.laravel.com"
)

// Config is the package's settings.
type Config struct {
	// Search holds the settings of searching.
	Search SearchConfig
	// MaxLength caps the rows of a page, and is the page size of a request
	// that asks for every row. Zero lets a request ask for any number of
	// rows. DATATABLES_MAX_LENGTH sets it, and it is 1000 unless set.
	MaxLength int
	// IndexColumn is the key of the row number that AddIndexColumn adds.
	// DATATABLES_INDEX_COLUMN sets it, and it is "DT_RowIndex" unless set.
	IndexColumn string
	// Error is what a response tells the browser when the query fails:
	// "" for the error's own message when APP_DEBUG is on, and a 500
	// response otherwise; "throw" for a 500 response always; or a message
	// of your own. DATATABLES_ERROR sets it.
	Error string
	// RawColumns are the keys whose strings are sent without HTML escaping.
	// Set it in code.
	RawColumns []string
	// Blacklist are the columns no request may search or sort by. Set it in
	// code; it is password and remember_token unless set.
	Blacklist []string
}

// SearchConfig is how a search value matches a column.
type SearchConfig struct {
	// Smart matches the value anywhere in a column, as in LIKE '%value%',
	// instead of the whole column. DATATABLES_SEARCH_SMART sets it, and it
	// is on unless set.
	Smart bool
	// MultiTerm splits the global search value at spaces and keeps the rows
	// that match every word. DATATABLES_SEARCH_MULTI_TERM sets it, and it
	// is on unless set.
	MultiTerm bool
	// CaseInsensitive lowercases both sides of a search.
	// DATATABLES_SEARCH_CASE_INSENSITIVE sets it, and it is on unless set.
	CaseInsensitive bool
	// UseWildcards lets any characters come between the value's characters,
	// as in LIKE '%v%a%l%u%e%'. DATATABLES_SEARCH_USE_WILDCARDS sets it, and
	// it is off unless set.
	UseWildcards bool
	// StartsWith matches the start of a column, as in LIKE 'value%'.
	// DATATABLES_SEARCH_STARTS_WITH sets it, and it is off unless set.
	StartsWith bool
	// Regex lets a request ask for a regular expression search with
	// search[regex]=true. It is off unless DATATABLES_SEARCH_REGEX turns it
	// on, because a regular expression from a browser can keep the database
	// busy. Without it a regex search matches the value as text.
	Regex bool
	// MaxTerms caps the words of a global search that MultiTerm splits:
	// the words past it are ignored, since each word searches every
	// searchable column. Zero means no limit. DATATABLES_SEARCH_MAX_TERMS
	// sets it, and it is 10 unless set.
	MaxTerms int
}

// DefaultConfig returns the settings the package uses unless the environment
// or code changes them.
func DefaultConfig() Config {
	return Config{
		Search:      SearchConfig{Smart: true, MultiTerm: true, CaseInsensitive: true, MaxTerms: 10},
		MaxLength:   1000,
		IndexColumn: "DT_RowIndex",
		Blacklist:   []string{"password", "remember_token"},
	}
}

// DataTables is the package. Installing it with laravel.Options.Packages
// lets the environment set its Config; without it, tables use
// DefaultConfig.
type DataTables struct {
	configure []func(cfg *Config)
	cfg       Config
}

// New returns the package. Each configure function changes the settings that
// the package read from the environment.
func New(configure ...func(cfg *Config)) *DataTables {
	return &DataTables{configure: configure}
}

// Register installs the package in an application.
func (d *DataTables) Register(app *laravel.Registrar) error {
	env := app.Env()
	defaults := DefaultConfig()
	cfg := defaults
	cfg.Search = SearchConfig{
		Smart:           env.Bool("DATATABLES_SEARCH_SMART", defaults.Search.Smart),
		MultiTerm:       env.Bool("DATATABLES_SEARCH_MULTI_TERM", defaults.Search.MultiTerm),
		CaseInsensitive: env.Bool("DATATABLES_SEARCH_CASE_INSENSITIVE", defaults.Search.CaseInsensitive),
		UseWildcards:    env.Bool("DATATABLES_SEARCH_USE_WILDCARDS", defaults.Search.UseWildcards),
		StartsWith:      env.Bool("DATATABLES_SEARCH_STARTS_WITH", defaults.Search.StartsWith),
		Regex:           env.Bool("DATATABLES_SEARCH_REGEX", defaults.Search.Regex),
		MaxTerms:        env.Int("DATATABLES_SEARCH_MAX_TERMS", defaults.Search.MaxTerms),
	}
	cfg.MaxLength = env.Int("DATATABLES_MAX_LENGTH", defaults.MaxLength)
	cfg.IndexColumn = env.String("DATATABLES_INDEX_COLUMN", defaults.IndexColumn)
	cfg.Error = env.String("DATATABLES_ERROR", "")
	for _, change := range d.configure {
		change(&cfg)
	}
	if cfg.MaxLength < 0 {
		return errors.New("datatables: the max length is negative: set DATATABLES_MAX_LENGTH to 0 for no limit, or to the most rows a page may have")
	}
	if cfg.Search.MaxTerms < 0 {
		return errors.New("datatables: the max search terms is negative: set DATATABLES_SEARCH_MAX_TERMS to 0 for no limit, or to the most words a global search may use")
	}
	if cfg.IndexColumn == "" {
		return errors.New("datatables: the index column is empty: set DATATABLES_INDEX_COLUMN or leave it unset for \"DT_RowIndex\"")
	}
	d.cfg = cfg

	app.Services(d)

	return nil
}

// Config returns the settings the package started with.
func (d *DataTables) Config() Config {
	return d.cfg
}

// configFrom returns the settings of the package installed in ctx's
// application, or DefaultConfig when it isn't installed.
func configFrom(ctx context.Context) (cfg Config) {
	defer func() {
		if recover() != nil {
			cfg = DefaultConfig()
		}
	}()

	return laravel.ServicesOf[*DataTables](ctx).cfg
}

var _ laravel.Package = (*DataTables)(nil)
