package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/capture"
	"github.com/jlbyh2o/Flowalyzer/internal/replay"
)

// info prints a summary of a capture.
func info(args []string) error {
	fs := newFlagSet("info", "info FILE")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path, err := fileArg(fs)
	if err != nil {
		return err
	}
	packets, skipped, err := capture.ReadFile(path)
	if err != nil {
		return err
	}
	return summarize(os.Stdout, packets, skipped)
}

type streamKey struct {
	exporter netip.Addr
	port     uint16
	protocol replay.Protocol
}

func summarize(w io.Writer, packets []capture.Packet, skipped capture.SkipCounts) error {
	fmt.Fprintf(w, "Packets:  %d UDP datagrams", len(packets))
	if n := skipped.Total(); n > 0 {
		fmt.Fprintf(w, " (%d other frames skipped: %d not UDP, %d fragments, %d truncated, %d malformed)",
			n, skipped.NotUDP, skipped.Fragments, skipped.Truncated, skipped.Malformed)
	}
	fmt.Fprintln(w)
	if len(packets) == 0 {
		return nil
	}

	first, last := packets[0].Time, packets[len(packets)-1].Time
	fmt.Fprintf(w, "Start:    %s\n", first.Format(time.RFC3339))
	fmt.Fprintf(w, "End:      %s\n", last.Format(time.RFC3339))
	fmt.Fprintf(w, "Duration: %s\n\n", last.Sub(first).Round(time.Second))

	counts := make(map[streamKey]int)
	bytes := make(map[streamKey]int)
	for _, p := range packets {
		k := streamKey{p.Src.Addr().Unmap(), p.Dst.Port(), replay.Detect(p.Payload)}
		counts[k]++
		bytes[k] += len(p.Payload)
	}
	keys := slices.SortedFunc(maps.Keys(counts), func(a, b streamKey) int {
		return cmp.Or(a.exporter.Compare(b.exporter), cmp.Compare(a.port, b.port), cmp.Compare(a.protocol, b.protocol))
	})

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "EXPORTER\tTO PORT\tFORMAT\tPACKETS\tBYTES")
	for _, k := range keys {
		fmt.Fprintf(tw, "%s\t%d\t%s\t%d\t%d\n", k.exporter, k.port, k.protocol, counts[k], bytes[k])
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	exporters := make(map[netip.Addr]bool)
	for _, k := range keys {
		exporters[k.exporter] = true
	}
	if len(exporters) > 1 {
		fmt.Fprintf(w, "\n%s\n", strings.TrimSpace(`
This capture has more than one exporter. Replay one at a time with
"flowreplay play -exporter IP", using -from to give each a different source.`))
	}
	return nil
}
