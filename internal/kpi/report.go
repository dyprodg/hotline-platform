package kpi

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"
)

// WriteReport prints a compact summary per queue and for the whole run.
func (a *Aggregator) WriteReport(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	// tabwriter buffers; write errors surface in Flush below.
	_, _ = fmt.Fprintln(tw, "queue\toffered\tanswered\tSL\tabandon\tASA\tAHT\ttransfers\toverflow\t")
	row := func(name string, s QueueStats) {
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%.1f%%\t%.1f%%\t%s\t%s\t%d\t%d\t\n",
			name, s.Offered, s.Answered, 100*s.ServiceLevel(), 100*s.AbandonRate(),
			s.ASA().Round(time.Second), s.AHT().Round(time.Second), s.Transfers, s.FlowOut)
	}
	for _, q := range a.QueueIDs() {
		q := q
		row(q, a.Totals(func(k Key) bool { return k.Queue == q }))
	}
	row("total", a.Totals(nil))
	if err := tw.Flush(); err != nil {
		return err
	}

	var handled, resolved, repeats, surveys, csat int
	for _, o := range a.Outcomes {
		if o.Repeat {
			repeats++
		}
		if o.CSAT > 0 {
			surveys++
			csat += o.CSAT
		}
		if !o.Abandoned && !o.SelfService {
			handled++
			if o.Resolved {
				resolved++
			}
		}
	}
	_, err := fmt.Fprintf(w, "\noccupancy %.1f%%  first-contact resolution %.1f%%  repeat contacts %.1f%%  CSAT %.2f (%d surveys)\n",
		100*a.AgentTotals(nil).Occupancy(), 100*ratio(float64(resolved), float64(handled)),
		100*ratio(float64(repeats), float64(len(a.Outcomes))), ratio(float64(csat), float64(surveys)), surveys)
	return err
}
