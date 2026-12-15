// Package log provides small constructors for composing standard log/slog
// loggers and handlers without introducing a replacement logger interface.
// Start with New, JSON or Text for default omission; TrustedNew and trusted
// format constructors preserve application-classified data. Individual handler
// packages used through slog.New do not inherit the root omission policy.
//
// Options, handlers, writers and slog callbacks are borrowed and must satisfy
// their own concurrent-use and lifetime contracts. Construction owns no worker,
// close or provider lifecycle; standard slog owns encoding and discards Handle
// errors at logger call sites. Use direct handler calls or sink health reporting
// when errors matter. Structural limits do not bound opaque values or I/O time.
package log

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/faustbrian/go-log/v2/handler/contextattrs"
	"github.com/faustbrian/go-log/v2/handler/redact"
	"github.com/faustbrian/go-log/v2/internal/slogrecord"
)

const (
	// MaxRecordAttributes bounds cumulative derived and record structure cloned
	// or resolved by a package handler.
	MaxRecordAttributes = slogrecord.MaxRecordAttributes
	// MaxRecordDepth bounds cumulative nested slog groups retained, cloned, or
	// resolved by a package handler.
	MaxRecordDepth = slogrecord.MaxRecordDepth
)

var (
	// ErrNilHandler is returned when New is called without a handler.
	ErrNilHandler = errors.New("log: nil handler")
	// ErrRecordLimit reports that a record exceeded the fixed structural
	// attribute count or nesting-depth budget.
	ErrRecordLimit = slogrecord.ErrRecordLimit
)

// Option decorates a slog handler while constructing a logger.
//
// Options are applied in the order supplied to New. An option should return
// an immutable derived handler and leave its input unchanged. Custom options
// are trusted collaborators and must retain the incoming privacy boundary.
type Option func(slog.Handler) (slog.Handler, error)

// New constructs a standard slog.Logger with secure default data omission.
//
// New keeps *slog.Logger as the application-facing type. It returns the first
// option error and never constructs a logger around a nil handler. Only nil
// interfaces are rejected; callers must avoid typed-nil handlers and nil options.
// Options run synchronously and their panics propagate; failure does not close
// previously supplied or derived resources.
// Record messages are replaced and caller attributes and groups are omitted
// without resolving their values. Supplied handlers may already contain data;
// applications own prebound handlers, custom options, and downstream I/O.
func New(handler slog.Handler, options ...Option) (*slog.Logger, error) {
	return newLogger(handler, nil, options...)
}

// TrustedNew preserves explicitly trusted messages and attributes through the
// same bounded owner. Messages remain limited to redact.MaxTrustedMessageBytes.
// Callers own payload classification, private diagnostics, and downstream I/O.
func TrustedNew(handler slog.Handler, options ...Option) (*slog.Logger, error) {
	return newLogger(handler, &redact.Options{PreserveTrustedMessage: true, PreserveTrustedAttributes: true}, options...)
}

func newLogger(handler slog.Handler, privacy *redact.Options, options ...Option) (*slog.Logger, error) {
	if handler == nil {
		return nil, ErrNilHandler
	}
	// The handler was checked above and privacy is package-owned configuration;
	// the redaction constructor has no remaining failure condition.
	owned, _ := redact.New(handler, privacy)
	// Apply derivations inside the single owner so it accounts for bound and
	// record structure together before omitting private data.
	handler = owned

	var err error
	for _, option := range options {
		handler, err = option(handler)
		if err != nil {
			return nil, err
		}
		if handler == nil {
			return nil, ErrNilHandler
		}
	}

	return slog.New(handler), nil
}

// WithAttrs returns an option that binds attrs subject to the logger's privacy
// policy. It eagerly copies bounded group structure without resolving LogValuer
// values and supplies a fresh group copy per invocation. Opaque objects remain
// shared; callers own their lifetime and must not mutate inputs during copying.
// Excess structure is retained as an error returned when the option is applied.
func WithAttrs(attrs ...slog.Attr) Option {
	cloned, err := slogrecord.CloneRawAttrs(attrs)

	return func(handler slog.Handler) (slog.Handler, error) {
		if err != nil {
			return nil, err
		}
		// Initial admission detached every group into this private immutable
		// slice. Raw cloning does not resolve opaque values, and callbacks only
		// receive fresh copies, so the admitted shape cannot become invalid.
		owned, _ := slogrecord.CloneRawAttrs(cloned)
		return handler.WithAttrs(owned), nil
	}
}

// WithGroup returns an option that qualifies subsequent attributes with name
// in data-preserving handlers. Empty names are no-ops. Structural derivation
// failure stays on the handler and is reported by Handle, not this Option.
func WithGroup(name string) Option {
	return func(handler slog.Handler) (slog.Handler, error) {
		return handler.WithGroup(name), nil
	}
}

// WithContextAttrs returns a child of ctx carrying attrs, after any already
// carried, for loggers built with the ContextAttrs option. Pass the result to
// the logger's Context methods, such as InfoContext. ctx must be non-nil; see
// contextattrs.With for copying and limit behavior.
func WithContextAttrs(ctx context.Context, attrs ...slog.Attr) context.Context {
	return contextattrs.With(ctx, attrs...)
}

// ContextAttrs returns an option that appends the attributes carried by
// WithContextAttrs to every record. New and TrustedNew apply options outside
// their privacy owner, so the appended attributes pass through it like record
// attributes: New omits them and TrustedNew keeps them. Records handled with a
// context carrying no attributes are unchanged.
func ContextAttrs() Option {
	return func(handler slog.Handler) (slog.Handler, error) {
		return contextattrs.New(handler)
	}
}

// JSON constructs a secure-default slog JSON logger using New's privacy policy.
// Standard slog controls HandlerOptions, encoding and synchronous writer calls;
// writer must be usable; it and optional callbacks remain caller-owned.
// ReplaceAttr and source emission can introduce data outside the omission boundary.
func JSON(writer io.Writer, options *slog.HandlerOptions) *slog.Logger {
	// The standard constructor always returns a non-nil handler and no options
	// are applied, so New cannot fail here.
	logger, _ := New(slog.NewJSONHandler(writer, options))
	return logger
}

// Text constructs a secure-default slog text logger using New's privacy policy.
// Writer blocking, lifetime and HandlerOptions callbacks are caller-owned as
// with JSON; neither constructor installs a timeout or closes the writer.
func Text(writer io.Writer, options *slog.HandlerOptions) *slog.Logger {
	logger, _ := New(slog.NewTextHandler(writer, options))
	return logger
}

// TrustedJSON constructs a JSON logger for explicitly trusted, structurally
// bounded data. It uses TrustedNew's message limit and collaborator contract.
func TrustedJSON(writer io.Writer, options *slog.HandlerOptions) *slog.Logger {
	logger, _ := TrustedNew(slog.NewJSONHandler(writer, options))
	return logger
}

// TrustedText constructs a text logger for explicitly trusted, structurally
// bounded data. It uses TrustedNew's message limit and collaborator contract.
func TrustedText(writer io.Writer, options *slog.HandlerOptions) *slog.Logger {
	logger, _ := TrustedNew(slog.NewTextHandler(writer, options))
	return logger
}
