package query_test

import (
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	"github.com/jlbyh2o/Flowalyzer/internal/query"
)

func compile(t *testing.T, eng *query.Engine, text string) *query.SQL {
	t.Helper()
	res := analyze(t, eng, text)
	sql, err := eng.Compile(context.Background(), res.Filter)
	if err != nil {
		t.Fatalf("Compile(%q): %v", text, err)
	}
	return sql
}

func group(t *testing.T, field string) string {
	t.Helper()
	e, ok := query.GroupExpr(field)
	if !ok {
		t.Fatalf("GroupExpr(%s) failed", field)
	}
	return e
}

func TestCompile(t *testing.T) {
	eng := testEngine()
	type params = map[string]string
	tests := []struct {
		in     string
		where  string
		params params
	}{
		{"", "1", params{}},
		{"src.port = 80", "(src_port = {p1:UInt16})", params{"p1": "80"}},
		{"src.port != 80", "NOT (src_port = {p1:UInt16})", params{"p1": "80"}},
		{"not src.port = 80", "NOT (src_port = {p1:UInt16})", params{"p1": "80"}},
		{"dst.port in (80, 443, 80)", "(dst_port IN {p1:Array(UInt16)})", params{"p1": "[80,443]"}},
		{"dst.port not in (https, sip)", "NOT (dst_port IN {p1:Array(UInt16)})", params{"p1": "[443,5060,5061]"}},
		{"dst.port >= 10000 and dst.port <= 20000", "((dst_port >= {p1:UInt16}) AND (dst_port <= {p2:UInt16}))", params{"p1": "10000", "p2": "20000"}},
		{"service = https", "(service_port = {p1:UInt16})", params{"p1": "443"}},
		{"src.port = 1 or dst.port = 2 and protocol = tcp",
			"((src_port = {p1:UInt16}) OR ((dst_port = {p2:UInt16}) AND (protocol = {p3:UInt8})))",
			params{"p1": "1", "p2": "2", "p3": "6"}},
		{"src.addr = 10.0.0.1", "(src_addr = {p1:IPv6})", params{"p1": "::ffff:10.0.0.1"}},
		{"src.addr in (10.0.0.1, 2001:db8::1)", "(src_addr IN {p1:Array(IPv6)})", params{"p1": "['::ffff:10.0.0.1','2001:db8::1']"}},
		{"src.addr within 10.0.0.0/8", "(src_addr BETWEEN {p1:IPv6} AND {p2:IPv6})", params{"p1": "::ffff:10.0.0.0", "p2": "::ffff:10.255.255.255"}},
		{"src.addr within 10.0.0.1", "(src_addr = {p1:IPv6})", params{"p1": "::ffff:10.0.0.1"}},
		{"src.addr not within Accounting",
			"NOT (src_addr BETWEEN {p1:IPv6} AND {p2:IPv6} OR src_addr BETWEEN {p3:IPv6} AND {p4:IPv6})",
			params{"p1": "::ffff:10.0.20.0", "p2": "::ffff:10.0.20.255", "p3": "2001:db8:20::", "p4": "2001:db8:20:ffff:ffff:ffff:ffff:ffff"}},
		{"nat.dst.addr = none", "(nat_dst_addr = {p1:IPv6})", params{"p1": "::"}},
		{"addr = 10.0.0.1",
			"((src_addr = {p1:IPv6}) OR (dst_addr = {p2:IPv6}) OR (nat_src_addr = {p3:IPv6}) OR (nat_dst_addr = {p4:IPv6}))",
			params{"p1": "::ffff:10.0.0.1", "p2": "::ffff:10.0.0.1", "p3": "::ffff:10.0.0.1", "p4": "::ffff:10.0.0.1"}},
		{"port != 22",
			"NOT ((src_port = {p1:UInt16}) OR (dst_port = {p2:UInt16}) OR (nat_src_port = {p3:UInt16}) OR (nat_dst_port = {p4:UInt16}))",
			params{"p1": "22", "p2": "22", "p3": "22", "p4": "22"}},
		{"src.as = google", "(src_as IN {p1:Array(UInt32)})", params{"p1": "[15169,36040,396982]"}},
		{"src.as = AS13335", "(src_as = {p1:UInt32})", params{"p1": "13335"}},
		{"src.country in (US, Germany, none)", "(toString(src_country) IN {p1:Array(String)})", params{"p1": "['US','DE','']"}},
		{"device = Branch", "(device_id = {p1:UInt32})", params{"p1": "2"}},
		{"device in (Branch, 192.0.2.1)", "(device_id IN {p1:Array(UInt32)})", params{"p1": "[2,1]"}},
		{"in.if = 7", "(in_if = {p1:UInt32})", params{"p1": "7"}},
		{"in.if = vlan20", "((device_id, in_if) IN {p1:Array(Tuple(UInt32, UInt32))})", params{"p1": "[(2,5)]"}},
		{"out.if in (ether1, router)",
			"(out_if = {p1:UInt32} OR (device_id, out_if) IN {p2:Array(Tuple(UInt32, UInt32))})",
			params{"p1": "0", "p2": "[(1,1),(2,1)]"}},
		{"tcp.flags = syn", "(tcp_flags = {p1:UInt8})", params{"p1": "2"}},
		{"tcp.flags not contains syn+ack", "NOT (bitAnd(tcp_flags, {p1:UInt8}) = {p1:UInt8})", params{"p1": "18"}},
		{"src.mac = 00:11:22:33:44:55", "(src_mac = {p1:UInt64})", params{"p1": "73588229205"}},
		{"bytes > 500M", "(bytes > {p1:UInt64})", params{"p1": "500000000"}},
		{"src.vlan = none", "(src_vlan = {p1:UInt16})", params{"p1": "0"}},
		{"protocol in (tcp, udp, 47)", "(protocol IN {p1:Array(UInt8)})", params{"p1": "[6,17,47]"}},
		{"direction in (outbound, inbound)", "(" + group(t, "direction") + " IN {p1:Array(String)})", params{"p1": "['outbound','inbound']"}},
		{"in.role = wan", "(" + group(t, "in.role") + " = {p1:String})", params{"p1": "wan"}},
		{"internal.host = 10.0.20.15", "(" + group(t, "internal.host") + " = {p1:IPv6})", params{"p1": "::ffff:10.0.20.15"}},
		{"remote.host = none", "(" + group(t, "remote.host") + " = {p1:IPv6})", params{"p1": "::"}},
		{"internal.subnet = Accounting", "(" + group(t, "internal.subnet") + " = {p1:UInt32})", params{"p1": "12"}},
		{"src.subnet in (Cameras, none)", "(" + group(t, "src.subnet") + " IN {p1:Array(UInt32)})", params{"p1": "[15,0]"}},
		{"remote.as = 13335", "(" + group(t, "remote.as") + " = {p1:UInt32})", params{"p1": "13335"}},
		{"remote.country = CN", "(" + group(t, "remote.country") + " = {p1:String})", params{"p1": "CN"}},
		{"ip.version = 4", "(" + group(t, "ip.version") + " = {p1:String})", params{"p1": "4"}},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			sql := compile(t, eng, tt.in)
			if sql.Where != tt.where {
				t.Errorf("Where = %s\nwant    %s", sql.Where, tt.where)
			}
			if !maps.Equal(sql.Params, tt.params) {
				t.Errorf("Params = %v, want %v", sql.Params, tt.params)
			}
		})
	}
}

func TestCompileContains(t *testing.T) {
	eng := testEngine()
	sql := compile(t, eng, `src.as contains "O'B\\x"`)
	want := "(positionCaseInsensitiveUTF8(dictGetString('dict_as_names', 'name', toUInt64(src_as)), {p1:String}) > 0)"
	if sql.Where != want || sql.Params["p1"] != `O'B\\x` {
		t.Errorf("Where = %s %v", sql.Where, sql.Params)
	}
	sql = compile(t, eng, "if not contains uplink")
	if !strings.HasPrefix(sql.Where, "NOT ((") || strings.Count(sql.Where, "dict_interfaces") != 4 ||
		!strings.Contains(sql.Where, "'description', (device_id, out_if)") {
		t.Errorf("Where = %s", sql.Where)
	}
	for _, text := range []string{"device contains x", "src.subnet contains x", "remote.as contains x", "in.if contains x"} {
		sql := compile(t, eng, text)
		if !strings.Contains(sql.Where, "positionCaseInsensitiveUTF8(") || sql.Params["p1"] != "x" {
			t.Errorf("%s: Where = %s", text, sql.Where)
		}
	}
}

// Parameter values never appear in the SQL text.
func TestCompileNeverInlinesValues(t *testing.T) {
	eng := testEngine()
	sql := compile(t, eng, `remote.as contains "'); DROP TABLE flows; --" or device = "Main Router"`)
	if strings.Contains(sql.Where, "DROP") || strings.Contains(sql.Where, "Main Router") {
		t.Errorf("Where contains user text: %s", sql.Where)
	}
}

func TestCompileErrors(t *testing.T) {
	eng := testEngine()
	f, _ := query.Parse("src.port = 99999")
	_, err := eng.Compile(context.Background(), f)
	var pe *query.ProblemsError
	if !errors.As(err, &pe) || len(pe.Problems) != 1 || pe.Problems[0].Code != query.CodeOutOfRange {
		t.Fatalf("Compile error = %v", err)
	}
	if !strings.Contains(err.Error(), "Port must be between 0 and 65535.") {
		t.Errorf("error text = %s", err)
	}
}

func TestCompileNotices(t *testing.T) {
	sql := compile(t, testEngine(), "remote.as = google and dst.port = 1")
	if len(sql.Notices) != 1 || sql.Notices[0].Code != query.CodeNameMatchesMany || sql.Notices[0].Start != 0 {
		t.Errorf("Notices = %v", sql.Notices)
	}
	if !sql.NeedsRaw || strings.Join(sql.FieldsUsed, ",") != "remote.as,dst.port" {
		t.Errorf("FieldsUsed = %v, NeedsRaw = %v", sql.FieldsUsed, sql.NeedsRaw)
	}
}

func TestGroupExpr(t *testing.T) {
	if e, ok := query.GroupExpr("in.if"); !ok || e != "(device_id, in_if)" {
		t.Errorf("GroupExpr(in.if) = %s", e)
	}
	if e, ok := query.GroupExpr("src.port"); !ok || e != "src_port" {
		t.Errorf("GroupExpr(src.port) = %s", e)
	}
	for _, f := range []string{"addr", "bytes", "nope"} {
		if _, ok := query.GroupExpr(f); ok {
			t.Errorf("GroupExpr(%s) succeeded", f)
		}
	}
}
