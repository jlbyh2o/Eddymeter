// Package query implements Flowalyzer's filter language: a lexer and
// recursive-descent parser that turn filter text into an AST, a checker that
// type-checks the AST against the field catalog and resolves friendly names
// (AS names, countries, services, devices, interfaces, subnet labels) to
// values, a renderer that writes the canonical text form, a versioned JSON
// form for saved views, and a compiler that turns a filter into a
// parameterized ClickHouse WHERE clause.
//
// The usual flow is:
//
//	eng := query.NewEngine(sources)
//	res, err := eng.Analyze(ctx, text) // parse + check
//	// res.Problems has errors and notices with positions;
//	// res.Filter is the checked AST; res.Canonical its canonical text.
//	sql, err := eng.Compile(ctx, res.Filter)
//	// sql.Where goes into a query; sql.Params are its typed parameters.
//
// User input never reaches SQL text: fields map to fixed SQL expressions
// defined in this package, and every value becomes a ClickHouse query
// parameter ({p1:UInt16}).
//
// Derived fields (direction, interface roles, internal and remote host,
// subnet labels, names for "contains") read ClickHouse dictionaries at query
// time. Their names and layouts are part of this package's contract; see the
// Dict constants.
package query
