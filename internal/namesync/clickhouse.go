package namesync

import (
	"context"
	"fmt"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"

	"github.com/jlbyh2o/Eddymeter/internal/query"
)

// dictionary describes a name dictionary and the table behind it. The
// table and its staging copy are created by a ClickHouse migration
// (internal/store/clickhouse/migrations); the columns here must match it.
type dictionary struct {
	name   string // the dictionary, as named in package query
	table  string // the table it reads
	cols   []column
	key    string // PRIMARY KEY clause
	layout string
}

type column struct {
	name, typ, def string
}

func (d *dictionary) staging() string { return d.table + "_staging" }

func (d *dictionary) columnNames() string {
	names := make([]string, len(d.cols))
	for i, c := range d.cols {
		names[i] = c.name
	}
	return strings.Join(names, ", ")
}

// The dictionaries, in the order Status lists them.
//
// Layouts: HASHED for the IDs (AS numbers are sparse 32-bit numbers, so FLAT
// doesn't fit), COMPLEX_KEY_HASHED for the (device, ifIndex) pairs, and
// IP_TRIE for longest-prefix matching of addresses against networks.
//
// LIFETIME(0) turns off periodic reloads: the Syncer reloads a dictionary
// right after replacing its table, and after a ClickHouse restart the
// dictionary loads the persisted table on first use.
var dictionaries = []*dictionary{
	{
		name: query.DictDevices, table: "names_devices", key: "device_id", layout: "HASHED()",
		cols: []column{
			{"device_id", "UInt64", ""}, {"name", "String", "''"},
			{"address", "IPv6", "'::'"}, {"direction_from", "String", "''"},
		},
	},
	{
		name: query.DictInterfaces, table: "names_interfaces", key: "device_id, if_index", layout: "COMPLEX_KEY_HASHED()",
		cols: []column{
			{"device_id", "UInt32", ""}, {"if_index", "UInt32", ""},
			{"name", "String", "''"}, {"description", "String", "''"}, {"role", "String", "''"},
		},
	},
	{
		name: query.DictSubnets, table: "names_subnets", key: "prefix", layout: "IP_TRIE()",
		cols: []column{{"prefix", "String", ""}, {"label_id", "UInt32", "0"}, {"scope", "UInt8", "0"}},
	},
	{
		name: query.DictLabels, table: "names_labels", key: "label_id", layout: "HASHED()",
		cols: []column{{"label_id", "UInt64", ""}, {"name", "String", "''"}},
	},
	{
		name: query.DictASNames, table: "names_as", key: "asn", layout: "HASHED()",
		cols: []column{{"asn", "UInt64", ""}, {"name", "String", "''"}},
	},
}

// quote returns s as a ClickHouse string literal.
func quote(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// createSQL returns the statement that creates or replaces a dictionary.
//
// A dictionary with a CLICKHOUSE source connects to the server as the user
// named in its source, even when the table is local; without one it uses
// the "default" user, which Eddymeter's ClickHouse doesn't have. So the
// source names Eddymeter's own user and password, and the statement is
// built at startup from the connection settings instead of being part of a
// migration. ClickHouse hides the password in SHOW CREATE and
// system.tables.
func (d *dictionary) createSQL(database, user, password string) string {
	cols := make([]string, len(d.cols))
	for i, c := range d.cols {
		cols[i] = c.name + " " + c.typ
		if c.def != "" {
			cols[i] += " DEFAULT " + c.def
		}
	}
	return fmt.Sprintf("CREATE OR REPLACE DICTIONARY %s (%s) PRIMARY KEY %s "+
		"SOURCE(CLICKHOUSE(DB %s TABLE %s USER %s PASSWORD %s)) LAYOUT(%s) LIFETIME(0)",
		d.name, strings.Join(cols, ", "), d.key,
		quote(database), quote(d.table), quote(user), quote(password), d.layout)
}

// writer creates dictionaries and replaces their contents.
type writer interface {
	create(ctx context.Context, d *dictionary) error
	replace(ctx context.Context, d *dictionary, columns []any, rows int) error
}

// chWriter is the writer for a ClickHouse server.
type chWriter struct {
	conn           driver.Conn
	user, password string
}

func (w *chWriter) create(ctx context.Context, d *dictionary) error {
	var db string
	if err := w.conn.QueryRow(ctx, "SELECT currentDatabase()").Scan(&db); err != nil {
		return fmt.Errorf("create %s: %w", d.name, err)
	}
	if err := w.conn.Exec(ctx, d.createSQL(db, w.user, w.password)); err != nil {
		return fmt.Errorf("create %s: %w", d.name, err)
	}
	return nil
}

// replace swaps in a dictionary's new contents: it fills the staging table,
// exchanges it with the dictionary's table (an atomic rename, so the
// dictionary never reads a half-written table), and reloads the
// dictionary. columns holds one slice per column, each rows long.
//
// The staging table is shared, so only one replace per dictionary may run
// at a time, from one Eddymeter process.
func (w *chWriter) replace(ctx context.Context, d *dictionary, columns []any, rows int) error {
	if err := w.conn.Exec(ctx, "TRUNCATE TABLE "+d.staging()); err != nil {
		return fmt.Errorf("sync %s: %w", d.name, err)
	}
	if rows > 0 {
		batch, err := w.conn.PrepareBatch(ctx, "INSERT INTO "+d.staging()+" ("+d.columnNames()+")")
		if err != nil {
			return fmt.Errorf("sync %s: %w", d.name, err)
		}
		for i, col := range columns {
			if err := batch.Column(i).Append(col); err != nil {
				_ = batch.Abort()
				return fmt.Errorf("sync %s: column %s: %w", d.name, d.cols[i].name, err)
			}
		}
		if err := batch.Send(); err != nil {
			return fmt.Errorf("sync %s: %w", d.name, err)
		}
	}
	if err := w.conn.Exec(ctx, "EXCHANGE TABLES "+d.table+" AND "+d.staging()); err != nil {
		return fmt.Errorf("sync %s: %w", d.name, err)
	}
	if err := w.conn.Exec(ctx, "SYSTEM RELOAD DICTIONARY "+d.name); err != nil {
		return fmt.Errorf("sync %s: reload: %w", d.name, err)
	}
	return nil
}
