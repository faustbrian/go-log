package log_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	log "github.com/faustbrian/go-log/v2"
	"github.com/faustbrian/go-log/v2/handler/capture"
	"github.com/faustbrian/go-log/v2/handler/contextattrs"
	"github.com/faustbrian/go-log/v2/handler/redact"
)

func TestContextAttrsAppearWithTrustedConstructor(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	logger, err := log.TrustedNew(sink, log.ContextAttrs())
	if err != nil {
		t.Fatal(err)
	}
	ctx := log.WithContextAttrs(context.Background(), slog.String("request_id", "r-1"))

	logger.InfoContext(ctx, "request handled", slog.Int("status", 200))
	capture.AssertMessage(t, sink, "request handled")
	capture.AssertAttr(t, sink, "status", int64(200))
	capture.AssertAttr(t, sink, "request_id", "r-1")
}

func TestContextAttrsStayBehindDefaultRedaction(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	logger, err := log.New(slog.NewJSONHandler(&output, nil), log.ContextAttrs())
	if err != nil {
		t.Fatal(err)
	}
	ctx := log.WithContextAttrs(context.Background(), slog.String("session_token", "context-secret-fixture"))

	logger.InfoContext(ctx, "message-secret-fixture")
	line := output.String()
	if strings.Contains(line, "context-secret-fixture") || strings.Contains(line, "session_token") ||
		strings.Contains(line, "message-secret-fixture") || !strings.Contains(line, redact.DefaultReplacement) {
		t.Fatalf("default logger leaked context or message data: %s", line)
	}
}

func TestContextAttrsPassThroughRedactionRules(t *testing.T) {
	t.Parallel()

	sink := capture.New()
	redacted, err := redact.New(sink, &redact.Options{
		PreserveTrustedMessage:    true,
		PreserveTrustedAttributes: true,
		Rules:                     []redact.Rule{func(path string, _ slog.Attr) bool { return path == "token" }},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := contextattrs.New(redacted)
	if err != nil {
		t.Fatal(err)
	}
	ctx := log.WithContextAttrs(context.Background(), slog.String("token", "context-secret-fixture"), slog.String("request_id", "r-1"))

	slog.New(handler).InfoContext(ctx, "charged")
	capture.AssertAttr(t, sink, "token", redact.DefaultReplacement)
	capture.AssertAttr(t, sink, "request_id", "r-1")
}

func TestWithContextAttrsMatchesHandlerPackage(t *testing.T) {
	t.Parallel()

	ctx := log.WithContextAttrs(context.Background(), slog.String("request_id", "r-1"))
	if got := contextattrs.Attrs(ctx); len(got) != 1 || got[0].Key != "request_id" {
		t.Fatalf("Attrs() = %v", got)
	}
}
