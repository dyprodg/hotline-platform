// Package bus connects services to NATS JetStream and defines the streams
// and subjects they share.
//
// Two streams carry the events:
//
//	GENESYS   genesys.<definition>          raw events from the contact center
//	PLATFORM  platform.events.<definition>  events that passed the contract
//	          platform.deadletter.genesys   events that did not
//
// <definition> is the schema definition name, e.g. conversation.acd.end.
// Every message carries the envelope id as Nats-Msg-Id, so a publisher that
// retries after a timeout never produces a duplicate.
package bus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"

	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/platform"
)

// Stream and subject names.
const (
	StreamGenesys  = "GENESYS"
	StreamPlatform = "PLATFORM"

	GenesysPrefix   = "genesys."
	ValidatedPrefix = "platform.events."
	DeadLetter      = "platform.deadletter.genesys"
)

// Options configure the connection.
type Options struct {
	URL string
	// NkeySeedFile holds the private seed of the service's NATS user.
	NkeySeedFile string
	// NkeyPublic is the public key the seed must belong to. It catches a pod
	// that starts before its rotated Secret has arrived. Empty skips the check.
	NkeyPublic string
	// CredsFile is a NATS credentials (JWT) file, an alternative to a seed.
	// Without a seed or a credentials file there is no authentication, which
	// is only acceptable in tests and in local development.
	CredsFile string
	// Name identifies the client in NATS monitoring and names its inbox.
	Name string
	// Log receives failed connection attempts. Optional.
	Log *slog.Logger
}

// Connect opens a connection that keeps reconnecting forever. A broker that
// is not up yet is not an error: the connection retries in the background,
// and readiness probes report the state.
func Connect(o Options) (*nats.Conn, jetstream.JetStream, error) {
	opts := []nats.Option{
		nats.Name(o.Name),
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(time.Second),
		// During a rotation a client can be ahead of the server's
		// configuration. By default a second refusal would end the connection
		// for good.
		nats.IgnoreAuthErrorAbort(),
		// Replies go to a private inbox, so that permissions can keep
		// services from reading each other's.
		nats.CustomInboxPrefix(InboxPrefix(o.Name)),
	}
	if o.Log != nil {
		opts = append(opts, nats.ReconnectErrHandler(func(_ *nats.Conn, err error) {
			o.Log.Warn("nats connection failed, retrying", "err", err)
		}))
	}
	switch {
	case o.NkeySeedFile != "" && o.CredsFile != "":
		return nil, nil, errors.New("NATS_NKEY_SEED_FILE and NATS_CREDS_FILE are mutually exclusive")
	case o.NkeySeedFile != "":
		auth, err := nkeyAuth(o.NkeySeedFile, o.NkeyPublic)
		if err != nil {
			return nil, nil, err
		}
		opts = append(opts, auth)
	case o.CredsFile != "":
		opts = append(opts, nats.UserCredentials(o.CredsFile))
	}
	nc, err := nats.Connect(o.URL, opts...)
	if err != nil {
		return nil, nil, fmt.Errorf("connect %s: %w", o.URL, err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, err
	}
	return nc, js, nil
}

// InboxPrefix is the subject prefix for replies to the named client.
func InboxPrefix(name string) string { return "_INBOX_" + name }

// nkeyAuth reads the seed once and keeps the key in memory. The library's own
// option reads the file for every signature: after a rotation it would sign
// with the new seed for the old public key and lock a running client out.
func nkeyAuth(seedFile, wantPublic string) (nats.Option, error) {
	seed, err := os.ReadFile(seedFile) //nolint:gosec // operator-chosen path
	if err != nil {
		return nil, fmt.Errorf("nats seed: %w", err)
	}
	kp, err := nkeys.ParseDecoratedNKey(seed)
	if err != nil {
		return nil, fmt.Errorf("nats seed %s: %w", seedFile, err)
	}
	public, err := kp.PublicKey()
	if err != nil {
		return nil, fmt.Errorf("nats seed %s: %w", seedFile, err)
	}
	if !nkeys.IsValidPublicUserKey(public) {
		return nil, fmt.Errorf("nats seed %s is not a user seed", seedFile)
	}
	if wantPublic != "" && public != wantPublic {
		return nil, fmt.Errorf("nats seed %s belongs to %s, expected %s: the rotated secret has not arrived yet", seedFile, public, wantPublic)
	}
	return nats.Nkey(public, kp.Sign), nil
}

// StreamConfig returns the configuration for both streams.
func StreamConfig(retention time.Duration, replicas int) []jetstream.StreamConfig {
	return []jetstream.StreamConfig{
		{
			Name:        StreamGenesys,
			Description: "Raw contact-center events in the Genesys EventBridge format",
			Subjects:    []string{GenesysPrefix + ">"},
			Storage:     jetstream.FileStorage,
			Retention:   jetstream.LimitsPolicy,
			MaxAge:      retention,
			Duplicates:  10 * time.Minute,
			Replicas:    replicas,
		},
		{
			Name:        StreamPlatform,
			Description: "Validated events and dead letters",
			Subjects:    []string{ValidatedPrefix + ">", DeadLetter},
			Storage:     jetstream.FileStorage,
			Retention:   jetstream.LimitsPolicy,
			MaxAge:      retention,
			Duplicates:  10 * time.Minute,
			Replicas:    replicas,
		},
	}
}

// EnsureStreams creates or updates both streams. It waits for the broker
// until ctx ends.
func EnsureStreams(ctx context.Context, js jetstream.JetStream, retention time.Duration) error {
	for _, cfg := range StreamConfig(retention, 1) {
		for {
			_, err := js.CreateOrUpdateStream(ctx, cfg)
			if err == nil {
				break
			}
			if ctx.Err() != nil {
				return fmt.Errorf("stream %s: %w", cfg.Name, errors.Join(err, ctx.Err()))
			}
			select {
			case <-time.After(time.Second):
			case <-ctx.Done():
			}
		}
	}
	return nil
}

// Definition returns the schema definition name of an envelope, e.g.
// conversation.acd.end.
func Definition(env genesys.Envelope) (string, error) {
	pattern, ok := genesys.PatternOf(env.DetailType)
	if !ok {
		return "", fmt.Errorf("unknown topic %q", env.DetailType)
	}
	return genesys.DefName(pattern), nil
}

// DefinitionOfSubject strips a known prefix from a subject.
func DefinitionOfSubject(subject string) string {
	for _, p := range []string{GenesysPrefix, ValidatedPrefix} {
		if len(subject) > len(p) && subject[:len(p)] == p {
			return subject[len(p):]
		}
	}
	return subject
}

// OptionsFromEnv reads NATS_URL and the credentials: NATS_NKEY_SEED_FILE with
// NATS_NKEY_PUBLIC, or NATS_CREDS_FILE.
func OptionsFromEnv(c *platform.Config, name string, log *slog.Logger) Options {
	return Options{
		URL:          c.String("NATS_URL", "nats://nats:4222"),
		NkeySeedFile: c.String("NATS_NKEY_SEED_FILE", ""),
		NkeyPublic:   c.String("NATS_NKEY_PUBLIC", ""),
		CredsFile:    c.String("NATS_CREDS_FILE", ""),
		Name:         name,
		Log:          log,
	}
}
