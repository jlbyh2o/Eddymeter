# Capture fixtures

Public, redistributable packet captures of real flow exports, decoded by
`TestCaptureFixtures` in `../../capture_test.go`. Each one shows that
Eddymeter decodes what a device type actually sends.

Add a capture here only if its license allows redistribution under terms
compatible with Apache-2.0 (for example, a vendor's or a protocol project's
published sample captures), and list it below with its source and license.
Never add a capture of your own network: it holds real addresses. See
[Adding a device guide](../../../../docs/adding-a-device-guide.md).

Name each file `<guide id>-<protocol>.pcap`, such as `mikrotik-ipfix.pcap`.
Captures must be in pcap format; convert pcapng with
`editcap -F pcap in.pcapng out.pcap`.

| File | Device and version | Source | License |
|---|---|---|---|
