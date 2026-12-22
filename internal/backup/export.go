package backup

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Meta says who made a backup, with which version, and when.
type Meta struct {
	CreatedBy  string
	AppVersion string
	Now        time.Time
}

// Export writes every table of db that a backup holds to w, as one JSON
// document. It reads inside one transaction, so the file is a snapshot of
// one moment while other connections keep writing, and it writes one table
// at a time, so the backup is never held in memory whole.
//
// The header comes before the tables, because a restore needs the schema
// versions before it can load rows. Each row is one line, an object keyed by
// column name.
func Export(ctx context.Context, db *sql.DB, w io.Writer, meta Meta) (Summary, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Summary{}, err
	}
	defer tx.Rollback()
	schema, err := readSchema(ctx, tx, "main")
	if err != nil {
		return Summary{}, err
	}
	names, err := tables(ctx, tx, "main")
	if err != nil {
		return Summary{}, err
	}
	rowCounts, err := counts(ctx, tx, "main")
	if err != nil {
		return Summary{}, err
	}
	summary := Summary{
		CreatedAt: meta.Now.UTC().Truncate(time.Second), CreatedBy: meta.CreatedBy, AppVersion: meta.AppVersion,
		Schema: schema, Counts: rowCounts,
	}

	out := bufio.NewWriterSize(w, 64<<10)
	field := func(name string, value any) error {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "  %q: %s,\n", name, encoded)
		return err
	}
	if _, err := out.WriteString("{\n"); err != nil {
		return Summary{}, err
	}
	for _, f := range []struct {
		name  string
		value any
	}{
		{"format", Format}, {"format_version", FormatVersion}, {"created_at", summary.CreatedAt},
		{"created_by", summary.CreatedBy}, {"app_version", summary.AppVersion}, {"schema", schema}, {"counts", rowCounts},
	} {
		if err := field(f.name, f.value); err != nil {
			return Summary{}, err
		}
	}
	if _, err := out.WriteString("  \"tables\": {"); err != nil {
		return Summary{}, err
	}
	for i, name := range names {
		if i > 0 {
			out.WriteString(",")
		}
		key, _ := json.Marshal(name)
		fmt.Fprintf(out, "\n    %s: [", key)
		if err := exportTable(ctx, tx, out, name); err != nil {
			return Summary{}, fmt.Errorf("back up table %s: %w", name, err)
		}
		out.WriteString("]")
	}
	if _, err := out.WriteString("\n  }\n}\n"); err != nil {
		return Summary{}, err
	}
	return summary, out.Flush()
}

func exportTable(ctx context.Context, tx *sql.Tx, out *bufio.Writer, table string) error {
	rows, err := tx.QueryContext(ctx, `SELECT * FROM main.`+quote(table)+` ORDER BY rowid`)
	if err != nil {
		// A table without a rowid has none to order by.
		rows, err = tx.QueryContext(ctx, `SELECT * FROM main.`+quote(table))
		if err != nil {
			return err
		}
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return err
	}
	keys := make([][]byte, len(names))
	for i, name := range names {
		keys[i], _ = json.Marshal(name)
	}
	values := make([]any, len(names))
	targets := make([]any, len(names))
	for i := range values {
		targets[i] = &values[i]
	}
	first := true
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return err
		}
		if first {
			out.WriteString("\n      {")
			first = false
		} else {
			out.WriteString(",\n      {")
		}
		for i, value := range values {
			switch value.(type) {
			case nil, int64, float64, string:
			default:
				return fmt.Errorf("column %s holds %T, which backups cannot hold yet", names[i], value)
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return fmt.Errorf("column %s: %w", names[i], err)
			}
			if i > 0 {
				out.WriteByte(',')
			}
			out.Write(keys[i])
			out.WriteByte(':')
			out.Write(encoded)
		}
		out.WriteByte('}')
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !first {
		out.WriteString("\n    ")
	}
	return nil
}
