// Command hotline-sim runs a contact-center scenario and writes the
// resulting events as newline-delimited JSON in the Genesys Cloud
// EventBridge format.
//
//	hotline-sim run -scenario scenarios/normal-week.yaml -out events.ndjson
//	hotline-sim run -scenario scenarios/outage.yaml -out /dev/null -parquet report.parquet
//	hotline-sim check -in events.ndjson
//	hotline-sim validate -scenario scenarios/outage.yaml
//	hotline-sim schema > genesys-eventbridge.json
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // scenarios name IANA zones; containers may lack them

	"github.com/dyprodg/hotline-platform/internal/domain"
	"github.com/dyprodg/hotline-platform/internal/export"
	"github.com/dyprodg/hotline-platform/internal/genesys"
	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/scenario"
	"github.com/dyprodg/hotline-platform/internal/sim"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() { os.Exit(realMain()) }

func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, log); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 2
		}
		log.Error("failed", "err", err)
		return 1
	}
	return 0
}

const usage = `usage: hotline-sim <command> [flags]

commands:
  run       simulate a scenario and write events as NDJSON
  check     validate an NDJSON event stream against the contract
  validate  load and validate a scenario file
  schema    print the JSON Schema of the event contract
  version   print the version
`

func run(ctx context.Context, args []string, stdout, stderr io.Writer, log *slog.Logger) error {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return flag.ErrHelp
	}
	switch args[0] {
	case "run":
		return cmdRun(ctx, args[1:], stdout, stderr, log)
	case "check":
		return cmdCheck(args[1:], stdout, stderr)
	case "validate":
		return cmdValidate(args[1:], stdout, stderr)
	case "schema":
		_, err := stdout.Write(genesys.SchemaJSON())
		return err
	case "version":
		_, err := fmt.Fprintln(stdout, version)
		return err
	default:
		_, _ = fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func cmdRun(ctx context.Context, args []string, stdout, stderr io.Writer, log *slog.Logger) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("scenario", "scenarios/normal-week.yaml", "scenario file")
	out := fs.String("out", "-", "output file for NDJSON events, - for stdout")
	speed := fs.Float64("speed", 0, "real-time factor: 0 runs as fast as possible, 60 plays one hour per minute")
	report := fs.Bool("report", true, "print a KPI report to stderr at the end")
	roster := fs.String("roster", "", "optional file to write the agent roster as JSON")
	parquetOut := fs.String("parquet", "", "optional file for the interval figures as a Parquet table")
	summary := fs.String("kpis", "", "optional file for the key figures as JSON")
	account := fs.String("account", "000000000000", "AWS account id written into the envelopes")
	region := fs.String("region", "eu-central-2", "AWS region written into the envelopes")
	division := fs.String("division", "0b6d1f3a-2c4e-4a8b-9d7f-1e3c5a7b9d20", "Genesys division id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sc, err := scenario.Load(*path)
	if err != nil {
		return err
	}

	w, closeOut, err := openOut(*out, stdout)
	if err != nil {
		return err
	}
	defer closeOut()
	bw := bufio.NewWriterSize(w, 1<<16)
	enc := json.NewEncoder(bw)

	agg := kpi.NewAggregator(sc.Location(), kpi.ThresholdsFor(sc))
	ids := sim.NewRandom(sc.Seed ^ 0x5eed)
	mapper := genesys.Mapper{
		OrgID: sc.OrgID, Integration: "hotline-sim", Account: *account,
		Region: *region, DivisionID: *division, NewID: ids.UUID,
	}
	sink := domain.SinkFunc(func(e domain.Event) error {
		env, err := mapper.Map(e)
		if err != nil {
			return err
		}
		agg.Add(env)
		if err := enc.Encode(env); err != nil {
			return err
		}
		if *speed > 0 {
			return bw.Flush() // live mode: consumers should see events now
		}
		return nil
	})

	s := sim.New(sc, sink)
	if *roster != "" {
		if err := writeJSON(*roster, s.Roster()); err != nil {
			return err
		}
	}
	sim.Pace(ctx, s.Engine(), sc.StartTime(), time.Now(), *speed)
	go func() {
		<-ctx.Done()
		s.Engine().Stop()
	}()

	log.Info("simulating", "scenario", sc.Name, "start", sc.StartTime(), "duration", sc.Duration.D(), "speed", *speed)
	started := time.Now()
	sum, err := s.Run()
	if ferr := bw.Flush(); err == nil {
		err = ferr
	}
	if err != nil {
		return err
	}
	log.Info("done", "events", sum.Events, "contacts", sum.Contacts, "agents", sum.Agents, "took", time.Since(started).Round(time.Millisecond))
	if ctx.Err() != nil {
		log.Warn("stopped early by signal")
	}
	agg.Close()
	if *parquetOut != "" {
		if err := writeParquet(*parquetOut, sc, agg); err != nil {
			return err
		}
	}
	if *summary != "" {
		if err := writeJSON(*summary, agg.Summary()); err != nil {
			return err
		}
	}
	if *report {
		return agg.WriteReport(stderr)
	}
	return nil
}

func cmdCheck(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	in := fs.String("in", "-", "NDJSON file to check, - for stdin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	r := io.Reader(os.Stdin)
	if *in != "-" {
		f, err := os.Open(*in)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	v, err := genesys.NewValidator()
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n, bad := 0, 0
	for sc.Scan() {
		n++
		if err := v.Validate(sc.Bytes()); err != nil {
			bad++
			if bad <= 10 {
				_, _ = fmt.Fprintf(stderr, "line %d: %v\n", n, err)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(stdout, "%d events checked, %d invalid\n", n, bad); err != nil {
		return err
	}
	if bad > 0 {
		return fmt.Errorf("%d events violate the contract", bad)
	}
	return nil
}

func cmdValidate(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("scenario", "", "scenario file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		return errors.New("-scenario is required")
	}
	sc, err := scenario.Load(*path)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "%s: ok (%s, %s from %s)\n", *path, sc.Name, sc.Duration.D(), sc.StartTime().Format("2006-01-02 15:04 MST"))
	return err
}

func openOut(path string, stdout io.Writer) (io.Writer, func(), error) {
	if path == "-" {
		return stdout, func() {}, nil
	}
	f, err := os.Create(path) //nolint:gosec // operator-chosen output path
	if err != nil {
		return nil, nil, err
	}
	return f, func() { _ = f.Close() }, nil
}

func writeParquet(path string, sc *scenario.Scenario, agg *kpi.Aggregator) error {
	f, err := os.Create(path) //nolint:gosec // operator-chosen output path
	if err != nil {
		return err
	}
	return errors.Join(export.WriteParquet(f, sc, agg), f.Close())
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}
