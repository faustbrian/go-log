package log_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	log "github.com/faustbrian/go-log/v2"
	"github.com/faustbrian/go-log/v2/handler/async"
	"github.com/faustbrian/go-log/v2/handler/capture"
	"github.com/faustbrian/go-log/v2/handler/redact"
	"github.com/faustbrian/go-log/v2/handler/rotate"
	"github.com/faustbrian/go-log/v2/handler/stack"
	logotel "github.com/faustbrian/go-log/v2/otel"
	"go.opentelemetry.io/otel/trace"
)

func ExampleNew() {
	options := &slog.HandlerOptions{ReplaceAttr: removeTime}
	logger, err := log.New(
		slog.NewTextHandler(os.Stdout, options),
		log.WithAttrs(slog.String("service", "orders")),
	)
	if err != nil {
		panic(err)
	}
	logger.Info("ready")

	// Output:
	// level=INFO msg=[REDACTED]
}

func Example_stackRouting() {
	var application bytes.Buffer
	var failures bytes.Buffer
	options := &slog.HandlerOptions{ReplaceAttr: removeTime}
	handler, err := stack.New(
		stack.Route{
			Handler:  slog.NewTextHandler(&application, options),
			MinLevel: slog.LevelInfo,
		},
		stack.Route{
			Handler:  slog.NewTextHandler(&failures, options),
			MinLevel: slog.LevelError,
		},
	)
	if err != nil {
		panic(err)
	}
	logger := slog.New(handler)
	logger.Info("accepted")
	logger.Error("failed")

	fmt.Println(strings.TrimSpace(application.String()))
	fmt.Println(strings.TrimSpace(failures.String()))

	// Output:
	// level=INFO msg=accepted
	// level=ERROR msg=failed
	// level=ERROR msg=failed
}

func Example_structuralRedaction() {
	var output bytes.Buffer
	next := slog.NewJSONHandler(&output, &slog.HandlerOptions{ReplaceAttr: removeTime})
	handler, err := redact.New(next, &redact.Options{PreserveTrustedAttributes: true,
		Rules:                  []redact.Rule{redact.Keys("password", "authorization")},
		PreserveTrustedMessage: true,
	})
	if err != nil {
		panic(err)
	}
	slog.New(handler).Info("login",
		slog.String("user", "alice"),
		slog.String("password", "secret"),
	)

	fmt.Print(output.String())

	// Output:
	// {"level":"INFO","msg":"login","user":"alice","password":"[REDACTED]"}
}

func Example_boundedAsync() {
	sink := capture.New()
	handler, err := async.New(sink, async.Options{
		Capacity: 16,
		Overflow: async.Block, AdmissionTimeout: time.Second,
	})
	if err != nil {
		panic(err)
	}
	slog.New(handler).Info("queued")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := handler.Shutdown(ctx); err != nil {
		panic(err)
	}

	fmt.Println(sink.Len(), handler.Stats().Delivered)

	// Output:
	// 1 1
}

func Example_rotatingStandardJSON() {
	directory, err := os.MkdirTemp("", "log-example")
	if err != nil {
		panic(err)
	}
	defer func() {
		_ = os.RemoveAll(directory)
	}()
	writer, err := rotate.New(rotate.Options{
		Path:     directory + "/service.log",
		MaxBytes: 1 << 20,
		Backups:  2,
	})
	if err != nil {
		panic(err)
	}
	logger := slog.New(slog.NewJSONHandler(writer, &slog.HandlerOptions{ReplaceAttr: removeTime}))
	logger.Info("local")
	if err := writer.Close(); err != nil {
		panic(err)
	}
	contents, err := os.ReadFile(directory + "/service.log")
	if err != nil {
		panic(err)
	}
	fmt.Print(string(contents))

	// Output:
	// {"level":"INFO","msg":"local"}
}

func Example_traceCorrelation() {
	sink := capture.New()
	handler, err := logotel.New(sink, logotel.Options{})
	if err != nil {
		panic(err)
	}
	spanContext := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1},
		SpanID:  trace.SpanID{1, 0, 0, 0, 0, 0, 0, 1},
	})
	ctx := trace.ContextWithSpanContext(context.Background(), spanContext)
	slog.New(handler).InfoContext(ctx, "correlated")

	record, _ := sink.Last()
	record.Attrs(func(attr slog.Attr) bool {
		fmt.Printf("%s=%s\n", attr.Key, attr.Value.String())
		return true
	})

	// Output:
	// trace_id=01000000000000000000000000000001
	// span_id=0100000000000001
}

func removeTime(_ []string, attr slog.Attr) slog.Attr {
	if attr.Key == slog.TimeKey {
		return slog.Attr{}
	}

	return attr
}

func Example_contextAttributes() {
	logger, err := log.TrustedNew(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{ReplaceAttr: removeTime}),
		log.ContextAttrs(),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := log.WithContextAttrs(context.Background(), slog.String("request_id", "r-42"))

	logger.InfoContext(ctx, "request handled", slog.Int("status", 200))
	// Output: {"level":"INFO","msg":"request handled","status":200,"request_id":"r-42"}
}
