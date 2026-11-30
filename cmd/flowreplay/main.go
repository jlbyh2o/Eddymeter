// Command flowreplay records flow export packets (NetFlow, IPFIX, and sFlow)
// from a live exporter to a pcap file and replays them to a collector, so
// Flowalyzer can be developed and tested without a router.
//
// Usage:
//
//	flowreplay record [flags] FILE   record packets sent to a UDP port
//	flowreplay play [flags] FILE     send recorded packets to a collector
//	flowreplay info FILE             summarize a capture
//
// Run a command with -h to see its flags. Captures from tcpdump work too, for
// example `tcpdump -i eth0 -w flows.pcap udp port 2055`.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

const usage = `flowreplay records and replays flow export packets.

Usage:
  flowreplay record [flags] FILE   record packets sent to a UDP port
  flowreplay play [flags] FILE     send recorded packets to a collector
  flowreplay info FILE             summarize a capture

Run "flowreplay COMMAND -h" for a command's flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	command, args := os.Args[1], os.Args[2:]
	var err error
	switch command {
	case "record":
		err = record(args)
	case "play":
		err = play(args)
	case "info":
		err = info(args)
	case "help", "-h", "-help", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "flowreplay: unknown command %q\n\n%s", command, usage)
		os.Exit(2)
	}

	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "flowreplay %s: %v\n", command, err)
		os.Exit(1)
	}
}

// newFlagSet returns a flag set whose usage message names the command.
func newFlagSet(name, synopsis string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: flowreplay %s\n\nFlags:\n", synopsis)
		fs.PrintDefaults()
	}
	return fs
}

// fileArg returns the single file argument left after parsing flags.
func fileArg(fs *flag.FlagSet) (string, error) {
	if fs.NArg() != 1 {
		fs.Usage()
		return "", errors.New("expected exactly one FILE argument, after any flags")
	}
	return fs.Arg(0), nil
}
