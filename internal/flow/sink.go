package flow

// Sink receives decoded flow records. Push takes ownership of the slice and
// must not block the caller for long: an implementation that cannot keep up
// drops records and counts the drops instead of growing without bound.
type Sink interface {
	Push(records []Record)
}

// SinkFunc adapts a function to a Sink.
type SinkFunc func(records []Record)

// Push implements Sink.
func (f SinkFunc) Push(records []Record) { f(records) }
