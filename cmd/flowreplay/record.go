package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jlbyh2o/Flowalyzer/internal/capture"
)

// record listens on a UDP port and writes every datagram to a pcap file.
func record(args []string) error {
	fs := newFlagSet("record", "record [flags] FILE")
	listen := fs.String("listen", ":2055", "UDP `address` to listen on")
	duration := fs.Duration("duration", 0, "stop after this long (default: until interrupted)")
	count := fs.Int("count", 0, "stop after this many packets (default: until interrupted)")
	force := fs.Bool("force", false, "overwrite FILE if it exists")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path, err := fileArg(fs)
	if err != nil {
		return err
	}

	addr, err := net.ResolveUDPAddr("udp", *listen)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	// A larger socket buffer rides out bursts while the file is written.
	_ = conn.SetReadBuffer(4 << 20)
	local := conn.LocalAddr().(*net.UDPAddr).AddrPort()

	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if *force {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600) //nolint:gosec // Writing the file the user named is the point.
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists; use -force to overwrite it", path)
		}
		return err
	}
	out := bufio.NewWriter(f)
	w, err := capture.NewWriter(out)
	if err != nil {
		_ = f.Close()
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *duration)
		defer cancel()
	}
	// Closing the socket unblocks the read loop when it's time to stop.
	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	fmt.Fprintf(os.Stderr, "Recording UDP packets sent to %s into %s. Press Ctrl+C to stop.\n", local, path)
	packets, exporters, recErr := receive(ctx, conn, w, local, *count)

	if err := out.Flush(); err != nil && recErr == nil {
		recErr = err
	}
	if err := f.Close(); err != nil && recErr == nil {
		recErr = err
	}
	fmt.Fprintf(os.Stderr, "Recorded %d packets from %d exporters.\n", packets, exporters)
	return recErr
}

// receive copies datagrams from conn to w until ctx is done or limit packets
// (if positive) have been written. It returns the number of packets and of
// distinct exporters.
func receive(ctx context.Context, conn *net.UDPConn, w *capture.Writer, local netip.AddrPort, limit int) (int, int, error) {
	buf := make([]byte, 65535)
	seen := make(map[netip.Addr]bool)
	packets := 0
	lastReport := time.Now()
	for limit <= 0 || packets < limit {
		n, src, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil {
				return packets, len(seen), nil
			}
			return packets, len(seen), err
		}
		err = w.Write(capture.Packet{
			Time:    time.Now(),
			Src:     src,
			Dst:     local,
			Payload: buf[:n],
		})
		if err != nil {
			return packets, len(seen), err
		}
		packets++
		if !seen[src.Addr()] {
			seen[src.Addr()] = true
			fmt.Fprintf(os.Stderr, "First packet from %s.\n", src.Addr().Unmap())
		}
		if time.Since(lastReport) >= 10*time.Second {
			lastReport = time.Now()
			fmt.Fprintf(os.Stderr, "%d packets so far.\n", packets)
		}
	}
	return packets, len(seen), nil
}
