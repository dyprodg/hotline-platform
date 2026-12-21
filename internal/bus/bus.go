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
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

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
	// CredsFile is a NATS credentials file. Empty means no authentication,
	// which is only acceptable inside a test.
	CredsFile string
	// Name identifies the client in NATS monitoring.
	Name string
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
	}
	if o.CredsFile != "" {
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

// OptionsFromEnv reads NATS_URL and NATS_CREDS_FILE.
func OptionsFromEnv(c *platform.Config, name string) Options {
	return Options{
		URL:       c.String("NATS_URL", "nats://nats:4222"),
		CredsFile: c.String("NATS_CREDS_FILE", ""),
		Name:      name,
	}
}
