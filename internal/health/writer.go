package health

import (
	"encoding/json"
	"fmt"
	"io"
)

// WriteLine serializes record as JSON and writes it to w as exactly one
// physical line followed by a single trailing newline (Req 4.1).
//
// encoding/json escapes control characters (including CR "\r" and LF "\n")
// inside string values, so any embedded CR/LF in the record's string fields is
// JSON-escaped automatically. This guarantees the marshalled JSON never
// contains an unescaped interior newline, so the output is a single physical
// line terminated by exactly one "\n".
//
// It returns an error if marshalling or writing fails, which drives the
// Req 4.14 error path (the handler returns a non-nil error and suppresses the
// metric). The io.Writer is injectable so tests can substitute a buffer or a
// forced-failure writer.
func WriteLine(w io.Writer, record any) error {
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("marshal record: %w", err)
	}

	// Append the single trailing line terminator to the JSON bytes so the whole
	// line is emitted in one write and partial writes are detected.
	data = append(data, '\n')

	n, err := w.Write(data)
	if err != nil {
		return fmt.Errorf("write record: %w", err)
	}
	if n != len(data) {
		return fmt.Errorf("write record: wrote %d of %d bytes", n, len(data))
	}
	return nil
}
