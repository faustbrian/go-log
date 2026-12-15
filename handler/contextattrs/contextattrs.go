// Package contextattrs carries request-scoped slog attributes in a
// context.Context and appends them to every record handled with that context.
//
// Place the Handler before structural redaction, so redaction sees the
// appended attributes like any other record attribute. The root log.ContextAttrs
// option does this for loggers built with log.New or log.TrustedNew; a
// Handler placed after redaction bypasses it. The package starts no workers and
// owns no lifecycle.
package contextattrs

import (
	"context"
	"errors"
	"log/slog"

	"github.com/faustbrian/go-log/v2/internal/slogrecord"
)

// ErrNilHandler is returned when New is called without a downstream handler.
var ErrNilHandler = errors.New("contextattrs: nil handler")

type contextKey struct{}

// stored is immutable once placed in a context. overLimit marks attributes
// that exceeded the record limits in With; Handle then omits them.
type stored struct {
	attrs     []slog.Attr
	overLimit bool
}

// With returns a child of ctx whose attributes are the ones already carried by
// ctx followed by attrs. ctx must be non-nil. The group structure of attrs is
// copied without resolving LogValuer values; opaque objects stay shared and
// callers must not mutate them. When the combined attributes exceed the
// package record limits, the child carries no attributes, later With calls on
// it add none, and Handle delivers records without them. No attributes
// returns ctx.
func With(ctx context.Context, attrs ...slog.Attr) context.Context {
	if len(attrs) == 0 {
		return ctx
	}
	previous, _ := ctx.Value(contextKey{}).(stored)
	if previous.overLimit {
		return ctx
	}
	combined := make([]slog.Attr, 0, len(previous.attrs)+len(attrs))
	combined = append(combined, previous.attrs...)
	combined = append(combined, attrs...)
	owned, err := slogrecord.CloneRawAttrs(combined)
	if err != nil {
		return context.WithValue(ctx, contextKey{}, stored{overLimit: true})
	}
	return context.WithValue(ctx, contextKey{}, stored{attrs: owned})
}

// Attrs returns a copy of the attributes carried by ctx, or nil when it
// carries none or exceeded the record limits.
func Attrs(ctx context.Context) []slog.Attr {
	if ctx == nil {
		return nil
	}
	value, _ := ctx.Value(contextKey{}).(stored)
	if len(value.attrs) == 0 {
		return nil
	}
	owned, _ := slogrecord.CloneRawAttrs(value.attrs)
	return owned
}

// Handler appends the attributes carried by the Handle context after the
// record's own attributes. Construct it with New; the zero value is unusable.
// It is immutable and safe for concurrent use when the downstream handler is.
// Appended attributes count against the same retained-plus-record limits as
// the record. When they would exceed them, the record is delivered without
// them, because slog discards Handle errors and the line, even an error log,
// would otherwise vanish; only a record over the limits on its own is
// rejected. Attributes with
// the same key as a record attribute are kept, not replaced. Groups opened
// with WithGroup after this Handler also qualify the appended attributes.
type Handler struct {
	next  slog.Handler
	usage slogrecord.Usage
	err   error
}

// New returns a Handler that writes to next. Only a nil interface is rejected;
// callers must avoid typed-nil handlers.
func New(next slog.Handler) (*Handler, error) {
	if next == nil {
		return nil, ErrNilHandler
	}
	return &Handler{next: next}, nil
}

// Enabled reports whether next handles level; a structurally failed derived
// handler is disabled.
func (handler *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return handler.err == nil && handler.next.Enabled(ctx, level)
}

// Handle appends the context attributes to a bounded copy of record and passes
// it to next with the same non-nil ctx. If the context attributes would push
// the retained and record attributes over the limits, it passes the record
// without them. It returns log.ErrRecordLimit only for a record over the
// limits on its own, and sink errors unchanged.
func (handler *Handler) Handle(ctx context.Context, record slog.Record) error {
	if handler.err != nil {
		return handler.err
	}
	value, _ := ctx.Value(contextKey{}).(stored)
	if len(value.attrs) > 0 {
		owned, err := handler.extend(record, value.attrs)
		if err == nil {
			return handler.next.Handle(ctx, owned)
		}
		if !errors.Is(err, slogrecord.ErrRecordLimit) {
			return err
		}
	}
	if _, _, err := handler.usage.Start(record.NumAttrs()); err != nil {
		return err
	}
	owned, err := slogrecord.CloneRawWithUsage(record, handler.usage)
	if err != nil {
		return err
	}
	return handler.next.Handle(ctx, owned)
}

// extend returns a bounded copy of record with attrs appended, or
// ErrRecordLimit when the combination exceeds the limits.
func (handler *Handler) extend(record slog.Record, attrs []slog.Attr) (slog.Record, error) {
	if _, _, err := handler.usage.Start(record.NumAttrs() + len(attrs)); err != nil {
		return slog.Record{}, err
	}
	extended := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		extended.AddAttrs(attr)
		return true
	})
	extended.AddAttrs(attrs...)
	return slogrecord.CloneRawWithUsage(extended, handler.usage)
}

// WithAttrs returns a Handler whose next handler has attrs bound. Exceeding
// the limits returns a disabled Handler whose Handle reports the error.
func (handler *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if handler.err != nil || len(attrs) == 0 {
		return handler
	}
	owned, usage, err := slogrecord.CloneRawAttrsWithUsage(attrs, handler.usage)
	if err != nil {
		return &Handler{next: handler.next, usage: handler.usage, err: err}
	}
	return &Handler{next: handler.next.WithAttrs(owned), usage: usage}
}

// WithGroup returns a Handler whose next handler opens name; empty names are
// no-ops. Exceeding the depth limit returns a disabled Handler.
func (handler *Handler) WithGroup(name string) slog.Handler {
	if handler.err != nil || name == "" {
		return handler
	}
	usage, err := handler.usage.WithGroup(name)
	if err != nil {
		return &Handler{next: handler.next, usage: handler.usage, err: err}
	}
	return &Handler{next: handler.next.WithGroup(name), usage: usage}
}
