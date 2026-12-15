package contextattrs_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	log "github.com/faustbrian/go-log/v2"
	"github.com/faustbrian/go-log/v2/handler/capture"
	"github.com/faustbrian/go-log/v2/handler/contextattrs"
)

func newHandler(t *testing.T, next slog.Handler) *contextattrs.Handler {
	t.Helper()
	handler, err := contextattrs.New(next)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func attrKeys(record slog.Record) []string {
	var keys []string
	record.Attrs(func(attr slog.Attr) bool {
		keys = append(keys, attr.Key)
		return true
	})
	return keys
}

func lastRecord(t *testing.T, sink *capture.Handler) slog.Record {
	t.Helper()
	record, ok := sink.Last()
	if !ok {
		t.Fatal("no record captured")
	}
	return record
}

func TestNewRejectsNilHandler(t *testing.T) {
	t.Parallel()

	if handler, err := contextattrs.New(nil); !errors.Is(err, contextattrs.ErrNilHandler) || handler != nil {
		t.Fatalf("New(nil) = %v, %v", handler, err)
	}
}

func TestHandlerAppendsContextAttrsAfterRecordAttrs(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	logger := slog.New(newHandler(t, sink))
	ctx := contextattrs.With(context.Background(), slog.String("request_id", "r-1"))
	ctx = contextattrs.With(ctx, slog.String("tenant", "acme"))

	logger.InfoContext(ctx, "handled", slog.Int("status", 200))
	record := lastRecord(t, sink)
	if got := attrKeys(record); len(got) != 3 || got[0] != "status" || got[1] != "request_id" || got[2] != "tenant" {
		t.Fatalf("attrs = %q, want status, request_id, tenant", got)
	}
	capture.AssertAttr(t, sink, "request_id", "r-1")
	capture.AssertAttr(t, sink, "tenant", "acme")
	capture.AssertMessage(t, sink, "handled")
}

func TestWithDoesNotChangeParentContext(t *testing.T) {
	t.Parallel()

	parent := contextattrs.With(context.Background(), slog.String("request_id", "r-1"))
	child := contextattrs.With(parent, slog.String("step", "charge"))
	if got := contextattrs.Attrs(parent); len(got) != 1 || got[0].Key != "request_id" {
		t.Fatalf("parent attrs = %v", got)
	}
	if got := contextattrs.Attrs(child); len(got) != 2 || got[1].Key != "step" {
		t.Fatalf("child attrs = %v", got)
	}
	if same := contextattrs.With(parent); same != parent {
		t.Fatal("With without attrs returned a new context")
	}
}

func TestAttrsReturnsIndependentCopy(t *testing.T) {
	t.Parallel()

	ctx := contextattrs.With(context.Background(), slog.Group("request", slog.String("id", "r-1")))
	attrs := contextattrs.Attrs(ctx)
	if len(attrs) != 1 {
		t.Fatalf("Attrs() = %v, want one attr", attrs)
	}
	attrs[0].Key = "changed"
	if got := contextattrs.Attrs(ctx); len(got) != 1 || got[0].Key != "request" {
		t.Fatalf("Attrs aliased stored data: %v", got)
	}
	if contextattrs.Attrs(context.Background()) != nil {
		t.Fatal("empty context returned attrs")
	}
	var nilContext context.Context
	if contextattrs.Attrs(nilContext) != nil {
		t.Fatal("nil context returned attrs")
	}
}

func TestWithCopiesCallerGroupStructure(t *testing.T) {
	t.Parallel()

	group := []slog.Attr{slog.String("id", "r-1")}
	ctx := contextattrs.With(context.Background(), slog.Attr{Key: "request", Value: slog.GroupValue(group...)})
	group[0] = slog.String("id", "mutated")

	sink := capture.New()
	slog.New(newHandler(t, sink)).InfoContext(ctx, "handled")
	capture.AssertAttr(t, sink, "request.id", "r-1")
}

func TestHandlerWithoutContextAttrsPassesRecordThrough(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	slog.New(newHandler(t, sink)).InfoContext(context.Background(), "plain", slog.Bool("ok", true))
	if got := attrKeys(lastRecord(t, sink)); len(got) != 1 || got[0] != "ok" {
		t.Fatalf("attrs = %q", got)
	}
}

func TestHandlerKeepsBoundAttrsAndGroups(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	logger := slog.New(newHandler(t, sink)).With(slog.String("service", "orders")).WithGroup("http")
	ctx := contextattrs.With(context.Background(), slog.String("request_id", "r-1"))

	logger.InfoContext(ctx, "handled", slog.Int("status", 200))
	capture.AssertAttr(t, sink, "service", "orders")
	capture.AssertAttr(t, sink, "http.status", int64(200))
	capture.AssertAttr(t, sink, "http.request_id", "r-1")
}

func TestHandlerDeliversRecordWithoutContextAttrsOverCombinedLimit(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	handler := newHandler(t, sink)
	ctx := contextattrs.With(context.Background(), slog.String("request_id", "r-1"), slog.String("tenant", "acme"))

	if err := handler.Handle(ctx, recordWith(log.MaxRecordAttributes-2)); err != nil {
		t.Fatalf("record at the combined limit: %v", err)
	}
	if got := lastRecord(t, sink).NumAttrs(); got != log.MaxRecordAttributes {
		t.Fatalf("record at the limit has %d attrs, want %d with context attrs", got, log.MaxRecordAttributes)
	}
	if err := handler.Handle(ctx, recordWith(log.MaxRecordAttributes-1)); err != nil {
		t.Fatalf("record over the combined limit error = %v; want delivery without context attrs", err)
	}
	over := lastRecord(t, sink)
	if got := over.NumAttrs(); got != log.MaxRecordAttributes-1 {
		t.Fatalf("over-limit record has %d attrs, want only its own %d", got, log.MaxRecordAttributes-1)
	}
	if err := handler.Handle(ctx, recordWith(log.MaxRecordAttributes+1)); !errors.Is(err, log.ErrRecordLimit) {
		t.Fatalf("record over the limit on its own error = %v; want ErrRecordLimit", err)
	}
	capture.AssertCount(t, sink, 2)
}

func TestOversizedContextAttrsAreOmittedNotFatal(t *testing.T) {
	t.Parallel()

	attrs := make([]slog.Attr, log.MaxRecordAttributes+1)
	for index := range attrs {
		attrs[index] = slog.Int("field", index)
	}
	ctx := contextattrs.With(context.Background(), attrs...)
	if got := contextattrs.Attrs(ctx); got != nil {
		t.Fatalf("Attrs() = %d attrs, want nil for an over-limit context", len(got))
	}
	ctx = contextattrs.With(ctx, slog.String("later", "x"))

	sink := capture.New()
	if err := newHandler(t, sink).Handle(ctx, recordWith(1)); err != nil {
		t.Fatalf("Handle() error = %v; want delivery without context attrs", err)
	}
	if got := attrKeys(lastRecord(t, sink)); len(got) != 1 || got[0] != "field" {
		t.Fatalf("attrs = %q, want only the record's own", got)
	}
}

func TestDerivedHandlerLimitsDisableHandling(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	handler := slog.Handler(newHandler(t, sink))
	for range log.MaxRecordDepth + 1 {
		handler = handler.WithGroup("g")
	}
	if handler.Enabled(context.Background(), slog.LevelInfo) {
		t.Fatal("over-depth handler is enabled")
	}
	if err := handler.Handle(context.Background(), recordWith(1)); !errors.Is(err, log.ErrRecordLimit) {
		t.Fatalf("over-depth Handle() error = %v", err)
	}
	if same := handler.WithAttrs([]slog.Attr{slog.Int("a", 1)}); same != handler {
		t.Fatal("failed handler derived a new handler")
	}

	attrs := make([]slog.Attr, log.MaxRecordAttributes+1)
	for index := range attrs {
		attrs[index] = slog.Int("field", index)
	}
	bound := newHandler(t, sink).WithAttrs(attrs)
	if err := bound.Handle(context.Background(), recordWith(0)); !errors.Is(err, log.ErrRecordLimit) {
		t.Fatalf("over-limit WithAttrs Handle() error = %v", err)
	}
	capture.AssertCount(t, sink, 0)
}

func TestHandlerIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	logger := slog.New(newHandler(t, sink))
	var group sync.WaitGroup
	for index := range 16 {
		group.Go(func() {
			ctx := contextattrs.With(context.Background(), slog.Int("worker", index))
			logger.InfoContext(ctx, "work")
		})
	}
	group.Wait()
	capture.AssertCount(t, sink, 16)
}

func recordWith(count int) slog.Record {
	record := slog.NewRecord(time.Unix(1, 0), slog.LevelInfo, "fixed", 0)
	for index := range count {
		record.AddAttrs(slog.Int("field", index))
	}
	return record
}
