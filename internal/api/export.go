package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/explore"
	"github.com/jlbyh2o/Flowalyzer/internal/export"
	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

// RecordStream is a validated raw record query. *explore.Records
// implements it.
type RecordStream interface {
	// Range returns the time range after clamping.
	Range() (from, to time.Time)
	// Each streams records to fn, at most the query's limit, and reports
	// how many it sent and whether more matched.
	Each(ctx context.Context, fn func(*explore.Record) error) (n int, capped bool, err error)
}

// RecordSource validates a raw record query.
type RecordSource func(ctx context.Context, req explore.RecordsRequest) (RecordStream, error)

// ServiceRecords returns the RecordSource of an Explore service.
func ServiceRecords(svc *explore.Service) RecordSource {
	return func(ctx context.Context, req explore.RecordsRequest) (RecordStream, error) {
		return svc.Records(ctx, req)
	}
}

// ExportOptions configure the export API.
type ExportOptions struct {
	// Engine parses filters.
	Engine *query.Engine
	// Reports runs the report behind a summary export.
	Reports Reporter
	// Records runs raw record queries.
	Records RecordSource
	// RawRowCap returns the most records a raw export has.
	RawRowCap func() int
	// Location returns the organization's time zone, for the
	// time_received_local column; nil means UTC.
	Location func() *time.Location
}

// Response headers of a raw export. The row cap is a header; whether the
// cap was hit and how many rows were sent are only known at the end, so
// they are HTTP trailers.
const (
	headerRowCap = "X-Flowalyzer-Row-Cap"
	trailerRows  = "X-Flowalyzer-Rows"
	trailerCap   = "X-Flowalyzer-Capped"
)

// WithExport adds the CSV export API. Any signed-in user can export.
// Downloads are GET requests, so a browser can save them as it receives
// them, and take the same parameters as a report, as URL query
// parameters: range (such as 1h) or from and to (RFC 3339), filter (the
// filter text), group_by (comma-separated or repeated), metric, limit, and
// include_ignored (1 or true).
//
//	GET /api/export/summary   the report's top-N table as CSV
//	GET /api/export/flows     flow records as CSV, oldest first, at most the
//	                          row cap (settings.Export.RawRowCap)
func WithExport(logger *slog.Logger, opts ExportOptions) Option {
	return func(rt *router) {
		rt.user(http.MethodGet, "/api/export/summary", handleExportSummary(logger, opts))
		rt.user(http.MethodGet, "/api/export/flows", handleExportFlows(logger, opts))
	}
}

// exportRequest reads report parameters from a URL query. If they are
// invalid, it writes an error response and returns false.
func exportRequest(w http.ResponseWriter, r *http.Request, logger *slog.Logger, eng *query.Engine) (explore.Request, bool) {
	q := r.URL.Query()
	req := exploreRequest{
		Range:  q.Get("range"),
		Filter: q.Get("filter"),
		Metric: explore.Metric(q.Get("metric")),
	}
	for _, name := range []string{"from", "to"} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{Error: name + " must be an RFC 3339 time, such as 2026-11-30T12:00:00Z"})
				return explore.Request{}, false
			}
			if name == "from" {
				req.From = &t
			} else {
				req.To = &t
			}
		}
	}
	for _, v := range q["group_by"] {
		for g := range strings.SplitSeq(v, ",") {
			if g = strings.TrimSpace(g); g != "" {
				req.GroupBy = append(req.GroupBy, g)
			}
		}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "limit must be a number"})
			return explore.Request{}, false
		}
		req.Limit = n
	}
	include, ok := boolParam(q, "include_ignored")
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "include_ignored must be 1, 0, true, or false"})
		return explore.Request{}, false
	}
	req.IncludeIgnored = include
	return req.report(w, r, logger, eng)
}

func boolParam(q url.Values, name string) (bool, bool) {
	switch q.Get(name) {
	case "", "0", "false":
		return false, true
	case "1", "true":
		return true, true
	}
	return false, false
}

func handleExportSummary(logger *slog.Logger, opts ExportOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, ok := exportRequest(w, r, logger, opts.Engine)
		if !ok {
			return
		}
		if r.Method == http.MethodHead {
			// A check that the request is valid, without running it.
			w.Header().Set("Content-Type", export.ContentType)
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			return
		}
		res, err := opts.Reports.Run(r.Context(), req)
		if err != nil {
			writeExploreError(w, logger, err)
			return
		}
		// A summary has at most explore.MaxLimit+2 rows.
		var buf bytes.Buffer
		if err := export.WriteSummary(&buf, res); err != nil {
			writeInternalError(w, logger, "write summary CSV", err)
			return
		}
		h := w.Header()
		h.Set("Content-Type", export.ContentType)
		h.Set("Content-Disposition", export.ContentDisposition(export.SummaryFilename(res)))
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Length", strconv.Itoa(buf.Len()))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
	}
}

// sentWriter records whether anything was written to the response.
type sentWriter struct {
	w    http.ResponseWriter
	sent bool
}

func (s *sentWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		s.sent = true
	}
	return s.w.Write(p)
}

func handleExportFlows(logger *slog.Logger, opts ExportOptions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, ok := exportRequest(w, r, logger, opts.Engine)
		if !ok {
			return
		}
		limit := opts.RawRowCap()
		stream, err := opts.Records(r.Context(), explore.RecordsRequest{
			From: req.From, To: req.To, Filter: req.Filter, IncludeIgnored: req.IncludeIgnored, Limit: limit,
		})
		if err != nil {
			writeExportError(w, logger, err)
			return
		}
		from, to := stream.Range()
		h := w.Header()
		h.Set("Content-Type", export.ContentType)
		h.Set("Content-Disposition", export.ContentDisposition(export.RecordsFilename(from, to)))
		h.Set("Cache-Control", "no-store")
		h.Set(headerRowCap, strconv.Itoa(limit))
		h.Set("Trailer", trailerRows+", "+trailerCap)
		if r.Method == http.MethodHead {
			// A check that the request is valid, without running it.
			w.WriteHeader(http.StatusOK)
			return
		}
		// An export may take longer than the server's read timeout, which
		// would otherwise still apply to the connection.
		_ = http.NewResponseController(w).SetReadDeadline(time.Time{})

		var loc *time.Location
		if opts.Location != nil {
			loc = opts.Location()
		}
		// Rows are buffered by the CSV writer and the response, and sent
		// as the buffers fill, so memory use doesn't grow with the export.
		out := &sentWriter{w: w}
		cw := export.NewRecordWriter(out, loc)
		_ = cw.WriteHeader() // Buffered; errors surface in Flush.
		n, capped, err := stream.Each(r.Context(), cw.Write)
		if err == nil {
			err = cw.Flush()
		}
		if err != nil {
			canceled := r.Context().Err() != nil
			if !out.sent {
				if canceled {
					return // The client went away; the query was canceled.
				}
				// Nothing was sent yet, so the error can still be a
				// normal response.
				h.Del("Content-Disposition")
				h.Del("Trailer")
				h.Del(headerRowCap)
				writeExportError(w, logger, err)
				return
			}
			// The status is already sent. Breaking the connection makes
			// the download fail instead of ending in a file that looks
			// complete, whatever stopped the export.
			if !canceled {
				logger.Error("raw export failed", slog.Int("rows", n), slog.Any("error", err))
			}
			panic(http.ErrAbortHandler)
		}
		h.Set(trailerRows, strconv.Itoa(n))
		h.Set(trailerCap, strconv.FormatBool(capped))
		if capped {
			logger.Info("raw export reached the row cap", slog.Int("rows", n))
		}
	}
}

// writeExportError writes an error of a raw export, in words that fit an
// export, or as for a report.
func writeExportError(w http.ResponseWriter, logger *slog.Logger, err error) {
	switch {
	case errors.Is(err, explore.ErrTimeout):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "the export took too long; narrow the time range or the filter"})
	case errors.Is(err, explore.ErrTooMuchMemory):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: "the export needs too much memory; narrow the time range or the filter, or lower the raw export row limit"})
	default:
		writeExploreError(w, logger, err)
	}
}
