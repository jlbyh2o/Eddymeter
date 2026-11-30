package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

// WithFilter adds the filter language API, which the filter builder and text
// mode use to parse, render, and autocomplete filters. Every endpoint is
// read-only and open to any signed-in user. SQL never leaves the server:
// filters are compiled only when a report runs.
//
//	GET  /api/filter/fields                         field catalog
//	POST /api/filter/parse     {text}               text -> AST, builder, problems
//	POST /api/filter/render    {ast}                AST -> canonical text, builder
//	GET  /api/filter/values?field=&op=&q=&limit=    value suggestions
//	POST /api/filter/complete  {text, cursor}       text-mode completions
func WithFilter(logger *slog.Logger, eng *query.Engine) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/filter/fields", handleFilterFields)
		rt.user(http.MethodPost, "/api/filter/parse", handleFilterParse(logger, eng))
		rt.user(http.MethodPost, "/api/filter/render", handleFilterRender(logger, eng))
		rt.user(http.MethodGet, "/api/filter/values", handleFilterValues(logger, eng))
		rt.user(http.MethodPost, "/api/filter/complete", handleFilterComplete(logger, eng))
	}
}

type fieldsResponse struct {
	Fields []query.Field `json:"fields"`
	// Operators maps each operator to its words in the builder.
	Operators map[query.Op]string `json:"operators"`
}

func handleFilterFields(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, fieldsResponse{Fields: query.Fields(), Operators: query.OpLabels})
}

// filterResponse describes a checked filter.
type filterResponse struct {
	// AST is the filter's JSON form, or null if the text has a syntax error.
	AST *query.Filter `json:"ast"`
	// Canonical is the canonical text.
	Canonical string `json:"canonical"`
	// Builder is the builder model (null if AST is null).
	Builder    []query.BuilderItem `json:"builder"`
	Problems   []query.Problem     `json:"problems"`
	FieldsUsed []string            `json:"fields_used"`
	NeedsRaw   bool                `json:"needs_raw"`
	// Valid is true if the filter has no errors and can be run.
	Valid bool `json:"valid"`
}

func newFilterResponse(eng *query.Engine, res *query.Result) filterResponse {
	out := filterResponse{
		AST:        res.Filter,
		Canonical:  res.Canonical,
		Problems:   res.Problems,
		FieldsUsed: res.FieldsUsed,
		NeedsRaw:   res.NeedsRaw,
		Valid:      res.OK(),
	}
	if out.Problems == nil {
		out.Problems = []query.Problem{}
	}
	if out.FieldsUsed == nil {
		out.FieldsUsed = []string{}
	}
	if res.Filter != nil {
		out.Builder = eng.Builder(res.Filter)
	}
	// A filter with errors can't be encoded if it holds values that
	// failed to check; send no AST then.
	if res.Filter != nil {
		if _, err := json.Marshal(res.Filter); err != nil {
			out.AST = nil
		}
	}
	return out
}

func handleFilterParse(logger *slog.Logger, eng *query.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text string `json:"text"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		res, err := eng.Analyze(r.Context(), req.Text)
		if err != nil {
			writeInternalError(w, logger, "parse filter", err)
			return
		}
		writeJSON(w, http.StatusOK, newFilterResponse(eng, res))
	}
}

func handleFilterRender(logger *slog.Logger, eng *query.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			AST json.RawMessage `json:"ast"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		f, ok := decodeFilterAST(w, req.AST)
		if !ok {
			return
		}
		res, err := eng.Check(r.Context(), f)
		if err != nil {
			writeInternalError(w, logger, "check filter", err)
			return
		}
		writeJSON(w, http.StatusOK, newFilterResponse(eng, res))
	}
}

// decodeFilterAST decodes a filter's JSON form; empty or null means "match
// everything".
func decodeFilterAST(w http.ResponseWriter, raw json.RawMessage) (*query.Filter, bool) {
	f := &query.Filter{}
	if len(raw) == 0 || string(raw) == "null" {
		return f, true
	}
	if err := json.Unmarshal(raw, f); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: strings.TrimPrefix(err.Error(), "query: ")})
		return nil, false
	}
	return f, true
}

type valuesResponse struct {
	Values []query.Suggestion `json:"values"`
}

func handleFilterValues(logger *slog.Logger, eng *query.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		field := q.Get("field")
		if _, ok := query.LookupField(field); !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "unknown field"})
			return
		}
		limit, ok := parseLimit(w, q.Get("limit"))
		if !ok {
			return
		}
		vals, err := eng.Values(r.Context(), field, query.Op(q.Get("op")), q.Get("q"), limit)
		if err != nil {
			writeInternalError(w, logger, "suggest filter values", err)
			return
		}
		writeJSON(w, http.StatusOK, valuesResponse{Values: vals})
	}
}

func parseLimit(w http.ResponseWriter, s string) (int, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > query.MaxSuggestions {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "limit must be between 1 and " + strconv.Itoa(query.MaxSuggestions)})
		return 0, false
	}
	return n, true
}

func handleFilterComplete(logger *slog.Logger, eng *query.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Text   string `json:"text"`
			Cursor int    `json:"cursor"`
			Limit  int    `json:"limit"`
		}
		if !decodeJSON(w, r, &req) {
			return
		}
		if req.Limit < 0 || req.Limit > query.MaxSuggestions {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "limit must be between 1 and " + strconv.Itoa(query.MaxSuggestions)})
			return
		}
		c, err := eng.Complete(r.Context(), req.Text, req.Cursor, req.Limit)
		if err != nil {
			writeInternalError(w, logger, "complete filter", err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	}
}

// writeInternalError logs an unexpected error and reports it without
// details. A canceled request (the browser moved on) isn't logged.
func writeInternalError(w http.ResponseWriter, logger *slog.Logger, what string, err error) {
	if !errors.Is(err, context.Canceled) {
		logger.Error(what, slog.Any("error", err))
	}
	writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal error"})
}
