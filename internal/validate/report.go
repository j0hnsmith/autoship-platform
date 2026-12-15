// Package validate checks an app's autoship.yaml and fly.toml, and the
// namespaces registry.
package validate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Report is what a check found, one finding per line, each naming the file and
// the key.
type Report struct {
	Errors  []string // any of these makes the file invalid
	Notices []string // worth telling the human, but valid
	Blanks  []string // registry values still to be filled in
}

func (r *Report) errorf(format string, args ...any) {
	r.Errors = append(r.Errors, fmt.Sprintf(format, args...))
}

func (r *Report) noticef(format string, args ...any) {
	r.Notices = append(r.Notices, fmt.Sprintf(format, args...))
}

// show formats a value from a file for a message. Strings are quoted, so a
// value can never break a message over two lines.
func show(v any) string {
	switch v := v.(type) {
	case nil:
		return "empty"
	case string:
		return fmt.Sprintf("%q", v)
	case map[string]any:
		return "a table"
	case []any:
		return "a list"
	default:
		return fmt.Sprint(v)
	}
}

// readFile returns nil, after reporting why, when the file cannot be read.
func readFile(file string, r *Report) []byte {
	data, err := os.ReadFile(file)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err // the message already names the file
		}
		r.errorf("%s: cannot be read: %s", file, oneLine(err))
		return nil
	}
	if data == nil {
		data = []byte{}
	}
	return data
}
