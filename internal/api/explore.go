package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

// Reporter runs Explore reports. *explore.Service implements it.
type Reporter interface {
	Run(ctx context.Context, req explore.Request) (*explore.Result, error)
}

// WithExplore adds POST /api/explore/query, which runs an Explore report:
// traffic over time and a top-N table. Any signed-in user can run reports.
func WithExplore(logger *slog.Logger, eng *query.Engine, rep Reporter) Option {
	return func(rt *router) {
		rt.user(http.MethodPost, "/api/explore/query", handleExploreQuery(logger, eng, rep))
	}
}

// exploreRequest is the body of a report request. The time range is either
// a preset relative to now (range, such as "1h", "24h", or "7d") or an
// absolute from/to (RFC 3339). The filter is its JSON form (ast) or text
// (filter); ast wins if both are set.
type exploreRequest struct {
	Range          string          `json:"range"`
	From           *time.Time      `json:"from"`
	To             *time.Time      `json:"to"`
	AST            json.RawMessage `json:"ast"`
	Filter         string          `json:"filter"`
	GroupBy        []string        `json:"group_by"`
	Metric         explore.Metric  `json:"metric"`
	Limit          int             `json:"limit"`
	IncludeIgnored bool            `json:"include_ignored"`
}

// problemsResponse is an error response for a filter with errors.
type problemsResponse struct {
	Error    string          `json:"error"`
	Problems []query.Problem `json:"problems"`
}

var rangePattern = regexp.MustCompile(`^([1-9][0-9]{0,4})([mhd])$`)

// ParseRange parses a relative time range such as "15m", "24h", or "7d".
func ParseRange(s string) (time.Duration, bool) {
	m := rangePattern.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
	return time.Duration(n) * unit, true
}

func handleExploreQuery(logger *slog.Logger, eng *query.Engine, rep Reporter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req exploreRequest
		if !decodeJSON(w, r, &req) {
			return
		}
		ereq, ok := req.report(w, r, logger, eng)
		if !ok {
			return
		}
		res, err := rep.Run(r.Context(), ereq)
		if err != nil {
			writeExploreError(w, logger, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

// report converts the request to a report request. If the request is
// invalid, it writes an error response and returns false.
func (req exploreRequest) report(w http.ResponseWriter, r *http.Request, logger *slog.Logger, eng *query.Engine) (explore.Request, bool) {
	ereq := explore.Request{
		GroupBy: req.GroupBy, Metric: req.Metric, Limit: req.Limit, IncludeIgnored: req.IncludeIgnored,
	}
	switch {
	case req.Range != "":
		d, ok := ParseRange(req.Range)
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "range must be a number followed by m, h, or d, such as 1h"})
			return ereq, false
		}
		ereq.To = time.Now()
		ereq.From = ereq.To.Add(-d)
	case req.From != nil && req.To != nil:
		ereq.From, ereq.To = *req.From, *req.To
	default:
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "set range, or from and to"})
		return ereq, false
	}

	// The filter: its JSON form, or text to parse.
	if len(req.AST) > 0 && string(req.AST) != "null" {
		f, ok := decodeFilterAST(w, req.AST)
		if !ok {
			return ereq, false
		}
		ereq.Filter = f
	} else if req.Filter != "" {
		res, err := eng.Analyze(r.Context(), req.Filter)
		if err != nil {
			writeInternalError(w, logger, "parse filter", err)
			return ereq, false
		}
		if !res.OK() {
			writeJSON(w, http.StatusBadRequest, problemsResponse{Error: "the filter has errors", Problems: res.Problems})
			return ereq, false
		}
		ereq.Filter = res.Filter
	}
	return ereq, true
}

func writeExploreError(w http.ResponseWriter, logger *slog.Logger, err error) {
	var (
		perr *query.ProblemsError
		rerr *explore.RequestError
	)
	switch {
	case errors.As(err, &perr):
		writeJSON(w, http.StatusBadRequest, problemsResponse{Error: "the filter has errors", Problems: perr.Problems})
	case errors.As(err, &rerr):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: rerr.Message})
	case errors.Is(err, explore.ErrNamesUnavailable):
		writeJSON(w, http.StatusConflict, errorResponse{Error: err.Error()})
	case errors.Is(err, explore.ErrTimeout), errors.Is(err, explore.ErrTooMuchMemory), errors.Is(err, explore.ErrTooManyGroups):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: err.Error()})
	default:
		writeInternalError(w, logger, "explore query", err)
	}
}
