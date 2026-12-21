// Package export writes the figures of a finished run as one Parquet table,
// so any SQL engine can compute the same key figures as package kpi.
//
// The table holds additive counters only, never ratios: summing any selection
// of rows and dividing afterwards gives exact results. Each row belongs to one
// 15-minute interval and has one of three grains, named in "record":
//
//   - "queue": contacts of one queue (queue_id is set)
//   - "agents": agent time of the whole hotline
//   - "outcomes": closed contacts of one intent (intent is set)
//
// Agents serve several queues and an outcome belongs to a customer rather than
// a queue, so occupancy, first-contact resolution and CSAT exist per interval
// but not per queue.
package export

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/zstd"

	"github.com/dyprodg/hotline-platform/internal/kpi"
	"github.com/dyprodg/hotline-platform/internal/scenario"
)

// SchemaVersion is stored in the file metadata. Raise it when a column
// changes its meaning.
const SchemaVersion = "1"

// The values of Row.Record.
const (
	RecordQueue    = "queue"
	RecordAgents   = "agents"
	RecordOutcomes = "outcomes"
)

// Row is one line of the table. Counters that do not belong to the grain of
// the row are zero.
type Row struct {
	Record        string `parquet:"record,dict"`
	IntervalStart int64  `parquet:"interval_start,timestamp(millisecond)"`
	// Local calendar day and minute of the day, so that readers need no time
	// zone database.
	Day    string `parquet:"day,dict"`
	Minute int32  `parquet:"minute"`

	QueueID     string  `parquet:"queue_id,dict"`
	SLTarget    float64 `parquet:"sl_target"`
	SLThreshold int64   `parquet:"sl_threshold_ms"`
	Intent      string  `parquet:"intent,dict"`

	Offered        int64 `parquet:"offered"`
	Answered       int64 `parquet:"answered"`
	AnsweredInSL   int64 `parquet:"answered_in_sl"`
	Abandoned      int64 `parquet:"abandoned"`
	ShortAbandoned int64 `parquet:"short_abandoned"`
	FlowOut        int64 `parquet:"flow_out"`
	Transfers      int64 `parquet:"transfers"`
	Handled        int64 `parquet:"handled"`
	AnswerWait     int64 `parquet:"answer_wait_ms"`
	AbandonWait    int64 `parquet:"abandon_wait_ms"`
	Talk           int64 `parquet:"talk_ms"`
	Hold           int64 `parquet:"hold_ms"`
	ACW            int64 `parquet:"acw_ms"`

	// Microseconds: agent states change between two milliseconds.
	Idle        int64 `parquet:"idle_us"`
	Interacting int64 `parquet:"interacting_us"`

	Contacts     int64 `parquet:"contacts"`
	Repeats      int64 `parquet:"repeats"`
	AgentHandled int64 `parquet:"agent_handled"`
	Resolved     int64 `parquet:"resolved"`
	Surveys      int64 `parquet:"surveys"`
	CSATSum      int64 `parquet:"csat_sum"`
}

// Rows turns a closed aggregator into table rows in a stable order.
func Rows(sc *scenario.Scenario, agg *kpi.Aggregator) []Row {
	queues := map[string]scenario.Queue{}
	for _, q := range sc.Queues {
		queues[q.ID] = q
	}
	row := func(record string, start time.Time) Row {
		local := start.In(sc.Location())
		return Row{
			Record: record, IntervalStart: start.UnixMilli(),
			Day:    local.Format(time.DateOnly),
			Minute: int32(local.Hour()*60 + local.Minute()), //nolint:gosec // below 1440
		}
	}

	out := make([]Row, 0, len(agg.Queues)+len(agg.Agents))
	for k, s := range agg.Queues {
		r := row(RecordQueue, k.Start)
		r.QueueID = k.Queue
		r.SLTarget = queues[k.Queue].ServiceLevel.Target
		r.SLThreshold = queues[k.Queue].ServiceLevel.Threshold.D().Milliseconds()
		r.Offered, r.Answered, r.AnsweredInSL = int64(s.Offered), int64(s.Answered), int64(s.AnsweredInSL)
		r.Abandoned, r.ShortAbandoned = int64(s.Abandoned), int64(s.ShortAbandoned)
		r.FlowOut, r.Transfers, r.Handled = int64(s.FlowOut), int64(s.Transfers), int64(s.Handled)
		r.AnswerWait, r.AbandonWait = s.AnswerWait.Milliseconds(), s.AbandonWait.Milliseconds()
		r.Talk, r.Hold, r.ACW = s.Talk.Milliseconds(), s.Hold.Milliseconds(), s.ACW.Milliseconds()
		out = append(out, r)
	}
	for t, s := range agg.Agents {
		r := row(RecordAgents, t)
		r.Idle, r.Interacting = s.Idle.Microseconds(), s.Interacting.Microseconds()
		out = append(out, r)
	}

	type key struct {
		start  int64
		intent string
	}
	outcomes := map[key]*Row{}
	for _, o := range agg.Outcomes {
		start := o.At.Truncate(kpi.Interval)
		k := key{start.UnixMilli(), o.Intent}
		r, ok := outcomes[k]
		if !ok {
			fresh := row(RecordOutcomes, start)
			fresh.Intent = o.Intent
			r = &fresh
			outcomes[k] = r
		}
		r.Contacts++
		if o.Repeat {
			r.Repeats++
		}
		if o.CSAT > 0 {
			r.Surveys++
			r.CSATSum += int64(o.CSAT)
		}
		if !o.Abandoned && !o.SelfService {
			r.AgentHandled++
			if o.Resolved {
				r.Resolved++
			}
		}
	}
	for _, r := range outcomes {
		out = append(out, *r)
	}

	slices.SortFunc(out, func(a, b Row) int {
		return cmp.Or(
			cmp.Compare(a.Record, b.Record),
			cmp.Compare(a.IntervalStart, b.IntervalStart),
			cmp.Compare(a.QueueID, b.QueueID),
			cmp.Compare(a.Intent, b.Intent),
		)
	})
	return out
}

// WriteParquet writes the table. The same run always gives the same bytes.
func WriteParquet(w io.Writer, sc *scenario.Scenario, agg *kpi.Aggregator) error {
	pw := parquet.NewGenericWriter[Row](w,
		parquet.Compression(&zstd.Codec{}),
		parquet.CreatedBy("hotline-sim", SchemaVersion, ""),
		parquet.KeyValueMetadata("hotline.schema", SchemaVersion),
		parquet.KeyValueMetadata("hotline.scenario", sc.Name),
		parquet.KeyValueMetadata("hotline.timezone", sc.Timezone),
	)
	if _, err := pw.Write(Rows(sc, agg)); err != nil {
		return fmt.Errorf("write parquet rows: %w", err)
	}
	if err := pw.Close(); err != nil {
		return fmt.Errorf("finish parquet file: %w", err)
	}
	return nil
}
