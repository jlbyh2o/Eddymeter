// Package replay sends recorded flow export packets to a collector, with
// their original timing or faster, optionally shifting their timestamps so
// the flows look current.
package replay

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/capture"
)

// Options control a replay.
type Options struct {
	// Speed scales the gaps between packets: 1 replays in real time, 2 twice
	// as fast. Zero or less sends packets as fast as possible.
	Speed float64
	// Loops is how many times to replay the packets. Zero or less repeats
	// until the context is canceled.
	Loops int
	// Retime shifts each packet's absolute timestamps so it looks like it was
	// exported at the moment it is sent.
	Retime bool
	// OnSend, if set, is called after each packet is sent.
	OnSend func(Stats)
}

// Stats summarize a replay.
type Stats struct {
	// Packets is the number of packets sent.
	Packets int
	// Bytes is the number of payload bytes sent.
	Bytes int
	// Loops is the number of complete passes over the packets.
	Loops int
	// Refused counts sends that failed because the collector's host reported
	// that nothing was listening on the port. Those packets were dropped.
	Refused int
	// NotRetimed counts packets sent unchanged because their format isn't
	// recognized. It is always zero when retiming is off.
	NotRetimed int
}

// Play sends packets over conn, in order, until it has made opts.Loops passes
// or ctx is canceled. conn must be connected to the collector, as from
// net.DialUDP. The packets aren't modified.
func Play(ctx context.Context, conn net.Conn, packets []capture.Packet, opts Options) (Stats, error) {
	var stats Stats
	if len(packets) == 0 {
		return stats, errors.New("no packets to replay")
	}

	var retimer *Retimer
	if opts.Retime {
		retimer = NewRetimer()
		for _, p := range packets {
			retimer.Learn(p.Src.Addr(), p.Payload)
		}
	}

	timer := time.NewTimer(0)
	timer.Stop()

	first := packets[0].Time
	buf := make([]byte, 0, 65535)
	for opts.Loops <= 0 || stats.Loops < opts.Loops {
		start := time.Now()
		for _, p := range packets {
			if opts.Speed > 0 {
				offset := time.Duration(float64(p.Time.Sub(first)) / opts.Speed)
				if wait := time.Until(start.Add(offset)); wait > 0 {
					timer.Reset(wait)
					select {
					case <-ctx.Done():
						return stats, ctx.Err()
					case <-timer.C:
					}
				}
			}
			if err := ctx.Err(); err != nil {
				return stats, err
			}

			payload := p.Payload
			if retimer != nil {
				buf = append(buf[:0], p.Payload...)
				if !retimer.Shift(p.Src.Addr(), buf, time.Since(p.Time)) {
					stats.NotRetimed++
				}
				payload = buf
			}
			if _, err := conn.Write(payload); err != nil {
				// A collector that isn't listening yet, or is restarting,
				// shouldn't end the replay.
				if !errors.Is(err, syscall.ECONNREFUSED) {
					return stats, err
				}
				stats.Refused++
				continue
			}
			stats.Packets++
			stats.Bytes += len(payload)
			if opts.OnSend != nil {
				opts.OnSend(stats)
			}
		}
		stats.Loops++
	}
	return stats, nil
}
