package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/capture"
	"github.com/jlbyh2o/Flowalyzer/internal/replay"
)

// play sends the packets in a capture to a collector.
func play(args []string) error {
	fs := newFlagSet("play", "play [flags] FILE")
	to := fs.String("to", "127.0.0.1:2055", "collector `address` to send to")
	from := fs.String("from", "", "local `address` to send from, such as 127.0.0.2:0 to appear as a different exporter (default: chosen by the system)")
	speed := fs.Float64("speed", 1, "replay speed: 1 is real time, 10 is ten times faster, 0 is as fast as possible")
	loops := fs.Int("loop", 1, "number of times to replay the capture; 0 repeats until interrupted")
	retime := fs.Bool("retime", true, "shift timestamps so flows look like they happened as they're sent")
	exporter := fs.String("exporter", "", "replay only packets from this exporter `IP` (required if the capture has more than one)")
	port := fs.Int("port", 0, "replay only packets originally sent to this UDP `port`")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path, err := fileArg(fs)
	if err != nil {
		return err
	}

	packets, _, err := capture.ReadFile(path)
	if err != nil {
		return err
	}
	packets, err = selectPackets(packets, *exporter, *port)
	if err != nil {
		return err
	}

	raddr, err := net.ResolveUDPAddr("udp", *to)
	if err != nil {
		return err
	}
	var laddr *net.UDPAddr
	if *from != "" {
		if laddr, err = net.ResolveUDPAddr("udp", *from); err != nil {
			return err
		}
	}
	conn, err := net.DialUDP("udp", laddr, raddr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	span := packets[len(packets)-1].Time.Sub(packets[0].Time).Round(time.Second)
	fmt.Fprintf(os.Stderr, "Replaying %d packets (%s of traffic) from %s to %s.\n",
		len(packets), span, conn.LocalAddr(), conn.RemoteAddr())

	lastReport := time.Now()
	stats, err := replay.Play(ctx, conn, packets, replay.Options{
		Speed:  *speed,
		Loops:  *loops,
		Retime: *retime,
		OnSend: func(s replay.Stats) {
			if time.Since(lastReport) >= 10*time.Second {
				lastReport = time.Now()
				fmt.Fprintf(os.Stderr, "%d packets sent.\n", s.Packets)
			}
		},
	})
	fmt.Fprintf(os.Stderr, "Sent %d packets (%d bytes) in %d complete passes.\n", stats.Packets, stats.Bytes, stats.Loops)
	if stats.Refused > 0 {
		fmt.Fprintf(os.Stderr, "%d packets were dropped because nothing was listening on %s.\n", stats.Refused, conn.RemoteAddr())
	}
	if stats.NotRetimed > 0 {
		fmt.Fprintf(os.Stderr, "%d packets in unrecognized formats were sent without retiming.\n", stats.NotRetimed)
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// selectPackets keeps the packets matching the exporter and port filters. If
// no exporter is given, the capture must have only one.
func selectPackets(packets []capture.Packet, exporter string, port int) ([]capture.Packet, error) {
	var want netip.Addr
	if exporter != "" {
		var err error
		if want, err = netip.ParseAddr(exporter); err != nil {
			return nil, fmt.Errorf("-exporter: %w", err)
		}
		want = want.Unmap()
	}
	if port < 0 || port > 65535 {
		return nil, fmt.Errorf("-port %d is out of range", port)
	}

	var kept []capture.Packet
	exporters := make(map[netip.Addr]bool)
	for _, p := range packets {
		src := p.Src.Addr().Unmap()
		if want.IsValid() && src != want {
			continue
		}
		if port != 0 && int(p.Dst.Port()) != port {
			continue
		}
		exporters[src] = true
		kept = append(kept, p)
	}

	if len(kept) == 0 {
		return nil, errors.New("no packets match the -exporter and -port filters")
	}
	if len(exporters) > 1 {
		// Packets from several exporters, sent from one socket, would look
		// like one exporter with conflicting templates.
		list := make([]string, 0, len(exporters))
		for a := range exporters {
			list = append(list, a.String())
		}
		slices.Sort(list)
		return nil, fmt.Errorf("the capture has packets from %d exporters (%s); choose one with -exporter",
			len(exporters), strings.Join(list, ", "))
	}
	return kept, nil
}
