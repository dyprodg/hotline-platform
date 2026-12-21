package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nkeys"
)

func call(t *testing.T, in string, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	err := run(args, strings.NewReader(in), &out)
	return strings.TrimSpace(out.String()), err
}

func mustCall(t *testing.T, in string, args ...string) string {
	t.Helper()
	out, err := call(t, in, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGenerateAndConnect(t *testing.T) {
	known, stranger := mustCall(t, "", "generate"), mustCall(t, "", "generate")
	public := mustCall(t, known+"\n", "public")
	if !nkeys.IsValidPublicUserKey(public) {
		t.Fatalf("%q is not a public user key", public)
	}

	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true,
		Nkeys: []*server.NkeyUser{{Nkey: public}}})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	url := srv.ClientURL()
	for _, tt := range []struct{ name, seed, want string }{
		{"known", known, "accepted"},
		{"stranger", stranger, "rejected"},
		{"anonymous", "", "rejected"},
	} {
		if got := mustCall(t, tt.seed, "connect", url); got != tt.want {
			t.Errorf("%s credential: %s, want %s", tt.name, got, tt.want)
		}
	}

	// A server that is down is an error, not a rejection.
	srv.Shutdown()
	srv.WaitForShutdown()
	if out, err := call(t, known, "connect", url); err == nil {
		t.Errorf("server down: got %q, want an error", out)
	}
}

func TestRejects(t *testing.T) {
	const input = "not-a-seed"
	for _, args := range [][]string{nil, {"nope"}, {"public"}, {"public", "extra"}, {"connect", "nats://127.0.0.1:1"}} {
		_, err := call(t, input, args...)
		if err == nil {
			t.Errorf("%v: expected an error", args)
		} else if strings.Contains(err.Error(), input) {
			t.Errorf("%v: the error repeats the secret input: %v", args, err)
		}
	}
}
