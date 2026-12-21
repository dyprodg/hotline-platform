package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunThenCheckRoundTrip(t *testing.T) {
	dir := t.TempDir()
	events := filepath.Join(dir, "events.ndjson")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var stderr bytes.Buffer
	err := run(context.Background(), []string{"run", "-scenario", "../../scenarios/outage.yaml", "-out", events, "-roster", filepath.Join(dir, "roster.json")}, io.Discard, &stderr, log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "total") || strings.Contains(stderr.String(), "first-contact resolution 0.0%") {
		t.Fatalf("report missing:\n%s", stderr.String())
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check", "-in", events}, &out, io.Discard, log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), " 0 invalid") {
		t.Fatalf("unexpected check output: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "roster.json")); err != nil {
		t.Fatal(err)
	}
}

func TestCheckFailsOnBrokenEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.ndjson")
	if err := os.WriteFile(path, []byte(`{"detail-type":"v2.users.x.unknown"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"check", "-in", path}, io.Discard, io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil {
		t.Fatal("broken event passed the check")
	}
}

func TestUnknownCommand(t *testing.T) {
	if err := run(context.Background(), []string{"fly"}, io.Discard, io.Discard, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("unknown command accepted")
	}
}
