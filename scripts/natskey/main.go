// Command natskey handles the key pairs NATS users authenticate with.
//
//	go run ./scripts/natskey generate | gh secret set NATS_SEED_SIMULATOR --env production
//	go run ./scripts/natskey public < seed           # prints the public key
//	go run ./scripts/natskey connect URL < seed      # prints accepted or rejected
//	go run ./scripts/natskey connect URL < /dev/null # the same without a credential
//
// The seed is the secret. The public key is what the NATS server is
// configured with; it may be published.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "natskey:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 2 && args[0] == "connect" {
		return connect(args[1], in, out)
	}
	if len(args) != 1 {
		return errors.New("usage: natskey generate | public | connect URL")
	}
	switch args[0] {
	case "generate":
		kp, err := nkeys.CreateUser()
		if err != nil {
			return err
		}
		seed, err := kp.Seed()
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s\n", seed)
		return err
	case "public":
		seed, err := io.ReadAll(io.LimitReader(in, 4096))
		if err != nil {
			return err
		}
		_, public, err := parse(seed)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, public)
		return err
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func parse(seed []byte) (kp nkeys.KeyPair, public string, err error) {
	kp, err = nkeys.ParseDecoratedNKey(seed)
	if err != nil {
		return nil, "", errors.New("not a valid seed") // never echo the input
	}
	public, err = kp.PublicKey()
	if err != nil {
		return nil, "", err
	}
	if !nkeys.IsValidPublicUserKey(public) {
		return nil, "", errors.New("not a user seed")
	}
	return kp, public, nil
}

// connect tries the seed on standard input against a server once. Without
// input it connects without a credential.
func connect(url string, in io.Reader, out io.Writer) error {
	seed, err := io.ReadAll(io.LimitReader(in, 4096))
	if err != nil {
		return err
	}
	opts := []nats.Option{nats.Name("natskey"), nats.Timeout(5 * time.Second)}
	if len(bytes.TrimSpace(seed)) > 0 {
		kp, public, err := parse(seed)
		if err != nil {
			return err
		}
		opts = append(opts, nats.Nkey(public, kp.Sign))
	}
	nc, err := nats.Connect(url, opts...)
	switch {
	case err == nil:
		nc.Close()
		_, err = fmt.Fprintln(out, "accepted")
		return err
	case errors.Is(err, nats.ErrAuthorization):
		_, err = fmt.Fprintln(out, "rejected")
		return err
	default:
		return err // not an answer to the question
	}
}
